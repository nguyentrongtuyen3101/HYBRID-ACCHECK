package jira

import (
	"context"
	"slices"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// Bình luận trên màn issue như Jira: @nhắc người (báo cho người được nhắc), thả cảm xúc, sửa, xóa.

var errCommentNotFound = domain.NotFound("jira_comment_not_found", "Comment not found")

// mentionedMembers: thành viên ReqSentinel của project được @nhắc trong ADF (qua tài khoản Jira), trừ người viết.
func (s *Service) mentionedMembers(ctx context.Context, projectID, actorID string, body []byte) []string {
	out := []string{}
	for _, acc := range domain.ADFMentions(body) {
		l, err := s.d.Links.GetByAccount(ctx, acc)
		if err != nil || l.UserID == actorID || slices.Contains(out, l.UserID) {
			continue
		}
		if m, err := s.d.Members.Get(ctx, projectID, l.UserID); err != nil || m == nil {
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
	return out, nil
}
