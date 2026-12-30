package jira

import (
	"context"
	"slices"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// Bình luận trên màn issue như Jira: @nhắc người (báo cho người được nhắc), thả cảm xúc, sửa, xóa.

var errCommentNotFound = domain.NotFound("jira_comment_not_found", "Comment not found")

// canView: người dùng xem được project (thành viên, hoặc quản trị viên hệ thống như admin) và còn hoạt động —
// người được nhắc / nhận thông báo bình luận phải qua kiểm tra này.
func (s *Service) canView(ctx context.Context, projectID, userID string) bool {
	if userID == "" {
		return false
	}
	var u *domain.User
	if s.d.Users != nil {
		x, err := s.d.Users.GetByID(ctx, userID)
		if err != nil || !x.IsActive() {
			return false
		}
		u = &x
	}
	if m, err := s.d.Members.Get(ctx, projectID, userID); err == nil && m != nil {
		return true
	}
	return u != nil && u.Actor().IsAdmin()
}

// commentWatchers: như người theo dõi trên Jira — người được giao, người tạo và người từng bình luận trên issue
// (gồm người viết bình luận được trả lời); chỉ người xem được project, trừ người viết và người đã được @nhắc.
func (s *Service) commentWatchers(ctx context.Context, projectID string, d domain.JiraIssueDetail,
	comments []domain.JiraComment, actorID string, mentioned []string) []string {
	pp := s.newPeople()
	persons := []*domain.JiraPerson{d.Assignee, d.Reporter}
	for _, c := range comments { // gồm cả người viết bình luận parentID
		persons = append(persons, &domain.JiraPerson{AccountID: c.AuthorAccountID, Name: c.AuthorName})
	}
	out := []string{}
	for _, person := range persons {
		f := pp.fill(ctx, person)
		if f == nil || f.UserID == "" || f.UserID == actorID || slices.Contains(mentioned, f.UserID) ||
			slices.Contains(out, f.UserID) || !s.canView(ctx, projectID, f.UserID) {
			continue
		}
		out = append(out, f.UserID)
	}
	return out
}

// mentionedMembers: thành viên ReqSentinel của project được @nhắc trong ADF (qua tài khoản Jira), trừ người viết.
func (s *Service) mentionedMembers(ctx context.Context, projectID, actorID string, body []byte) []string {
	out := []string{}
	for _, acc := range domain.ADFMentions(body) {
		l, err := s.d.Links.GetByAccount(ctx, acc)
		if err != nil || l.UserID == actorID || slices.Contains(out, l.UserID) {
			continue
		}
		if !s.canView(ctx, projectID, l.UserID) {
			continue
		}
		out = append(out, l.UserID)
	}
	return out
}

func (s *Service) notifyMentions(ctx context.Context, actor domain.Actor, p domain.Project, key, summary string,
	users []string, body []byte) {
	if len(users) == 0 {
		return
	}
	s.taskEvent(ctx, domain.EventJiraTaskMentioned, actor, p, key, summary, users,
		map[string]any{"comment": truncate(adfPlain(body), 200)})
}

// summaryOf: tiêu đề issue (cho thông báo); đọc lỗi thì rỗng.
func (s *Service) summaryOf(ctx context.Context, actorID, key string) string {
	d, err := call(ctx, s, actorID, func(a domain.JiraAuth) (domain.JiraIssueDetail, error) {
		return s.d.Client.IssueDetail(ctx, a, key)
	})
	if err != nil {
		return ""
	}
	return d.Summary
}

// groupReactions: cảm xúc theo từng bình luận, loại thả trước đứng trước.
func groupReactions(rows []domain.JiraCommentReaction) map[string][]domain.JiraReaction {
	out := map[string][]domain.JiraReaction{}
	for _, r := range rows {
		list := out[r.CommentID]
		i := slices.IndexFunc(list, func(x domain.JiraReaction) bool { return x.Emoji == r.Emoji })
		if i < 0 {
			list = append(list, domain.JiraReaction{Emoji: r.Emoji})
			i = len(list) - 1
		}
		list[i].Users = append(list[i].Users, domain.JiraReactor{UserID: r.UserID, Name: r.UserName})
		out[r.CommentID] = list
	}
	return out
}

func (s *Service) reactionsOf(ctx context.Context, projectID, key string) map[string][]domain.JiraReaction {
	if s.d.Reactions == nil {
		return map[string][]domain.JiraReaction{}
	}
	rows, err := s.d.Reactions.List(ctx, projectID, key)
	if err != nil {
		s.d.Log.WarnContext(ctx, "jira reactions read failed", "jira_key", key, "err", err)
		return map[string][]domain.JiraReaction{}
	}
	return groupReactions(rows)
}

func (s *Service) parentsOf(ctx context.Context, projectID, key string) map[string]string {
	if s.d.Reactions == nil {
		return map[string]string{}
	}
	out, err := s.d.Reactions.Parents(ctx, projectID, key)
	if err != nil {
		s.d.Log.WarnContext(ctx, "jira comment threads read failed", "jira_key", key, "err", err)
		return map[string]string{}
	}
	return out
}

// threadRoot: bình luận gốc để gắn câu trả lời vào (bình luận phải còn trên issue).
func (s *Service) threadRoot(ctx context.Context, actorID, projectID, key, parentID string) (string, error) {
	if s.d.Reactions == nil {
		return "", nil
	}
	if !domain.ValidJiraCommentID(parentID) {
		return "", errCommentNotFound
	}
	if _, err := s.findComment(ctx, actorID, key, parentID); err != nil {
		return "", err
	}
	if root := s.parentsOf(ctx, projectID, key)[parentID]; root != "" {
		return root, nil
	}
	return parentID, nil
}

// findComment: bình luận id trên issue (đọc bằng tài khoản của người gọi).
func (s *Service) findComment(ctx context.Context, actorID, key, id string) (domain.JiraComment, error) {
	comments, err := call(ctx, s, actorID, func(a domain.JiraAuth) ([]domain.JiraComment, error) {
		return s.d.Client.Comments(ctx, a, key)
	})
	if err != nil {
		return domain.JiraComment{}, err
	}
	for _, c := range comments {
		if c.ID == id {
			return c, nil
		}
	}
	return domain.JiraComment{}, errCommentNotFound
}

// EditIssueComment sửa bình luận bằng tài khoản Jira của người sửa (Jira chỉ cho người viết sửa); người mới được
// @nhắc thì được báo như Jira.
func (s *Service) EditIssueComment(ctx context.Context, actor domain.Actor, projectID, key, id string, body []byte,
	meta app.RequestMeta) error {
	p, key, err := s.consoleIssue(ctx, actor, projectID, key, domain.PermComment)
	if err != nil {
		return err
	}
	if !domain.ValidJiraCommentID(id) {
		return errCommentNotFound
	}
	if err := domain.ValidateADF(body); err != nil {
		return err
	}
	if domain.ADFEmpty(body) {
		return domain.Validation("comment_empty", "Comment must not be empty")
	}
	old, err := s.findComment(ctx, actor.ID, key, id)
	if err != nil {
		return err
	}
	if _, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (struct{}, error) {
		return struct{}{}, s.d.Client.UpdateCommentADF(ctx, a, key, id, body)
	}); err != nil {
		return err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "jira.issue_comment_edit", "jira_issue", key,
		map[string]any{"project_id": p.ID, "comment_id": id}))
	if iss, linked := s.conflictOf(ctx, p.ID, key); linked {
		if err := s.d.Issues.UpdateJiraComment(ctx, iss.ID, id, adfPlain(body)); err != nil {
			s.d.Log.WarnContext(ctx, "conflict comment copy update failed", "jira_key", key, "err", err)
		}
	}
	before := s.mentionedMembers(ctx, p.ID, actor.ID, old.BodyADF)
	fresh := []string{}
	for _, u := range s.mentionedMembers(ctx, p.ID, actor.ID, body) {
		if !slices.Contains(before, u) {
			fresh = append(fresh, u)
		}
	}
	if len(fresh) > 0 {
		s.notifyMentions(ctx, actor, p, key, s.summaryOf(ctx, actor.ID, key), fresh, body)
	}
	return nil
}

// DeleteIssueComment xóa bình luận trên Jira (Jira kiểm quyền: người viết, hoặc người được xóa mọi bình luận),
// kèm cảm xúc và bản sao trên conflict.
func (s *Service) DeleteIssueComment(ctx context.Context, actor domain.Actor, projectID, key, id string,
	meta app.RequestMeta) error {
	p, key, err := s.consoleIssue(ctx, actor, projectID, key, domain.PermComment)
	if err != nil {
		return err
	}
	if !domain.ValidJiraCommentID(id) {
		return errCommentNotFound
	}
	if _, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (struct{}, error) {
		return struct{}{}, s.d.Client.DeleteComment(ctx, a, key, id)
	}); err != nil {
		if err == domain.ErrJiraIssueNotFound {
			return errCommentNotFound
		}
		return err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "jira.issue_comment_delete", "jira_issue", key,
		map[string]any{"project_id": p.ID, "comment_id": id}))
	if s.d.Reactions != nil {
		if err := s.d.Reactions.DeleteComment(ctx, p.ID, id); err != nil {
			s.d.Log.WarnContext(ctx, "jira reactions delete failed", "jira_key", key, "err", err)
		}
	}
	if iss, linked := s.conflictOf(ctx, p.ID, key); linked {
		if err := s.d.Issues.DeleteJiraComment(ctx, iss.ID, id); err != nil {
			s.d.Log.WarnContext(ctx, "conflict comment copy delete failed", "jira_key", key, "err", err)
		}
	}
	return nil
}

// ToggleReaction thả / bỏ một cảm xúc trên bình luận; trả cảm xúc mới của bình luận đó.
func (s *Service) ToggleReaction(ctx context.Context, actor domain.Actor, projectID, key, id, emoji string) ([]domain.JiraReaction, error) {
	p, key, err := s.consoleIssue(ctx, actor, projectID, key, domain.PermView)
	if err != nil {
		return nil, err
	}
	if !domain.ValidJiraCommentID(id) {
		return nil, errCommentNotFound
	}
	if !domain.ValidJiraReaction(emoji) {
		return nil, domain.Validation("invalid_reaction", "Unsupported reaction")
	}
	if s.d.Reactions == nil {
		return nil, domain.ErrJiraNotConfigured
	}
	if _, err := s.d.Reactions.Toggle(ctx, p.ID, key, id, actor.ID, emoji); err != nil {
		return nil, err
	}
	out := s.reactionsOf(ctx, p.ID, key)[id]
	if out == nil {
		out = []domain.JiraReaction{}
	}
	return out, nil
}

// Mentionable: thành viên project đã kết nối Jira (nhắc được bằng @ trong bình luận).
func (s *Service) Mentionable(ctx context.Context, actor domain.Actor, projectID string) ([]domain.JiraMentionable, error) {
	p, err := s.consoleProject(ctx, actor, projectID, domain.PermView)
	if err != nil {
		return nil, err
	}
	members, err := s.d.Members.List(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := []domain.JiraMentionable{}
	for _, m := range members {
		if !m.JiraConnected {
			continue
		}
		l, err := s.d.Links.Get(ctx, m.UserID)
		if err != nil || l.AccountID == "" {
			continue
		}
		name := m.FullName
		if name == "" {
			name = m.Email
		}
		out = append(out, domain.JiraMentionable{UserID: m.UserID, AccountID: l.AccountID, Name: name,
			AvatarURL: m.AvatarURL, AvatarUpdatedAt: m.AvatarUpdatedAt})
	}
	// Quản trị viên hệ thống xem / xử lý được mọi project nên cũng nhắc được (dù không là thành viên).
	if l, err := s.d.Links.System(ctx); err == nil && l.AccountID != "" && s.d.Users != nil &&
		!slices.ContainsFunc(out, func(m domain.JiraMentionable) bool { return m.UserID == l.UserID }) {
		if u, err := s.d.Users.GetByID(ctx, l.UserID); err == nil && u.IsActive() && u.Actor().IsAdmin() {
			out = append(out, domain.JiraMentionable{UserID: u.ID, AccountID: l.AccountID, Name: u.Actor().DisplayName(),
				AvatarURL: u.AvatarURL, AvatarUpdatedAt: u.AvatarUpdatedAt})
		}
	}
	return out, nil
}
