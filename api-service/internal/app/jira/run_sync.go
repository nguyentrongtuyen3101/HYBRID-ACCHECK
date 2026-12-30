package jira

import (
	"context"
	"errors"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// ---------- Jira theo kết quả phân tích và theo vòng đời user story ----------
//
// Các việc này không do người dùng bấm trên một xung đột cụ thể (chạy phân tích lại, xoá user story), nên được làm
// bằng tài khoản Jira của người đã gây ra (người chạy phân tích / người xoá); người đó chưa kết nối thì dùng tài
// khoản của người tạo project rồi đến owner khác đã kết nối.

// IsConnected: người dùng đã kết nối tài khoản Jira.
func (s *Service) IsConnected(ctx context.Context, userID string) (bool, error) {
	if !s.Enabled() {
		return false, nil
	}
	_, err := s.d.Links.Get(ctx, userID)
	if domain.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// SetAutoPush bật / tắt tự đẩy xung đột mới phát hiện lên Jira cho project.
func (s *Service) SetAutoPush(ctx context.Context, actor domain.Actor, projectID string, on bool, meta app.RequestMeta) error {
	if !s.Enabled() {
		return domain.ErrJiraNotConfigured
	}
	p, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermManageProject)
	if err != nil {
		return err
	}
	if on && p.JiraProjectKey == nil {
		return domain.ErrJiraProjectNotSet
	}
	if err := s.d.Projects.SetJiraAutoPush(ctx, projectID, on); err != nil {
		return err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.jira_auto_push", "project", projectID,
		map[string]any{"enabled": on}))
	return nil
}

// writer: người có tài khoản Jira dùng để ghi lên Jira thay cho hệ thống ("" = không ai).
func (s *Service) writer(ctx context.Context, p domain.Project, preferred string) string {
	candidates := []string{preferred}
	if p.OwnerID != nil {
		candidates = append(candidates, *p.OwnerID)
	}
	if s.d.Members != nil {
		if members, err := s.d.Members.List(ctx, p.ID); err == nil {
			for _, m := range members {
				if m.Role == domain.ProjectOwner && m.JiraConnected {
					candidates = append(candidates, m.UserID)
				}
			}
		}
	}
	candidates = append(candidates, s.systemUser(ctx)) // cuối cùng: tài khoản hệ thống
	for _, uid := range candidates {
		if uid == "" {
			continue
		}
		if _, err := s.d.Links.Get(ctx, uid); err == nil {
			return uid
		}
	}
	return ""
}

// actorOf: người dùng ReqSentinel userID dưới dạng Actor (để ghi hoạt động / audit đúng tên).
func (s *Service) actorOf(ctx context.Context, userID string) domain.Actor {
	if s.d.Users != nil {
		if u, err := s.d.Users.GetByID(ctx, userID); err == nil {
			return u.Actor()
		}
	}
	return domain.Actor{ID: userID}
}

// Bình luận ReqSentinel ghi lên issue Jira khi trạng thái đổi do phân tích hoặc user story bị xoá.
const (
	commentAutoResolved = "ReqSentinel: lần chạy phân tích mới không còn phát hiện xung đột này, nên đã tự chuyển sang Đã xử lý."
	commentReopened     = "ReqSentinel: lần chạy phân tích mới phát hiện lại xung đột này, nên đã mở lại."
	commentStoryDeleted = "ReqSentinel: user story của xung đột này đã bị xoá, nên issue được đóng lại."
)

// SyncRun cập nhật Jira sau một lần chạy phân tích: conflict đã gắn Jira bị tự đóng / mở lại thì chuyển trạng
// thái issue kèm bình luận giải thích; project bật tự đẩy thì đẩy các conflict mới phát hiện lên Jira.
// Lỗi chỉ ghi log: kết quả phân tích đã lưu, Jira lệch thì người dùng vẫn đẩy / đổi tay được.
func (s *Service) SyncRun(ctx context.Context, actorID, projectID string, changes []domain.RunIssueChange, created []domain.Issue) {
	if !s.Enabled() || (len(changes) == 0 && len(created) == 0) {
		return
	}
	p, err := s.d.Projects.Get(ctx, projectID)
	if err != nil || p.JiraProjectKey == nil {
		return
	}
	by := s.writer(ctx, p, actorID)
	if by == "" {
		s.d.Log.WarnContext(ctx, "jira run sync skipped: nobody connected", "project_id", projectID)
		return
	}
	for _, c := range changes {
		if c.Issue.JiraIssueKey == nil {
			continue
		}
		text := commentReopened
		if c.Kind == domain.ActivityAutoResolved {
			text = commentAutoResolved
		}
		s.moveAndComment(ctx, by, *c.Issue.JiraIssueKey, c.Issue.Status, text, c.ActivityID)
	}
	if !p.JiraAutoPush || len(created) == 0 {
		return
	}
	actor := s.actorOf(ctx, by)
	for _, n := range created {
		s.autoPush(ctx, actor, p, n.ID)
	}
}

// autoPush tạo issue Jira cho conflict mới phát hiện rồi gắn vào conflict.
func (s *Service) autoPush(ctx context.Context, actor domain.Actor, p domain.Project, issueID string) {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	iss, err := s.d.Issues.Get(ctx, p.ID, issueID) // đọc lại để có nội dung user story cho phần mô tả
	if err != nil || iss.JiraIssueKey != nil {
		return
	}
	key, err := s.create(ctx, actor, *p.JiraProjectKey, iss, nil)
	if err == nil {
		err = s.link(ctx, actor, p.ID, issueID, key, true, "", map[string]any{"auto": true})
	}
	if err != nil {
		s.d.Log.WarnContext(ctx, "jira auto push failed", "issue_id", issueID, "err", err)
	}
}

// CloseForDeletedStory đóng các issue Jira của conflict thuộc user story vừa bị xoá (kèm bình luận giải thích).
func (s *Service) CloseForDeletedStory(ctx context.Context, actorID, projectID string, issues []domain.Issue) {
	if !s.Enabled() {
		return
	}
	linked := []domain.Issue{}
	for _, iss := range issues {
		if iss.JiraIssueKey != nil {
			linked = append(linked, iss)
		}
	}
	if len(linked) == 0 {
		return
	}
	p, err := s.d.Projects.Get(ctx, projectID)
	if err != nil {
		return
	}
	by := s.writer(ctx, p, actorID)
	if by == "" {
		s.d.Log.WarnContext(ctx, "jira close skipped: nobody connected", "project_id", projectID)
		return
	}
	for _, iss := range linked {
		s.moveAndComment(ctx, by, *iss.JiraIssueKey, domain.IssueDone, commentStoryDeleted, "")
	}
}

// moveAndComment bình luận lên issue rồi chuyển sang trạng thái status. activityID khác rỗng: ghi id bình
// luận Jira vào hoạt động đó, để đồng bộ ngược không kéo chính bình luận này về thành bình luận mới.
func (s *Service) moveAndComment(ctx context.Context, by, key string, status domain.IssueStatus, text, activityID string) {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	id, err := call(ctx, s, by, func(a domain.JiraAuth) (string, error) {
		return s.d.Client.AddComment(ctx, a, key, text)
	})
	if err != nil {
		s.d.Log.WarnContext(ctx, "jira comment failed", "jira_key", key, "err", err)
	} else if activityID != "" && id != "" {
		if err := s.d.Issues.SetActivityJiraComment(ctx, activityID, id); err != nil {
			s.d.Log.WarnContext(ctx, "store jira comment id failed", "activity_id", activityID, "err", err)
		}
	}
	if err := s.moveTo(ctx, by, key, status); err != nil && !errors.Is(err, domain.ErrJiraIssueNotFound) {
		s.d.Log.WarnContext(ctx, "jira transition failed", "jira_key", key, "err", err)
	}
}
