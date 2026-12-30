// Package conflicts: quy trình xử lý conflict (trạng thái, giao người, bình luận).
package conflicts

import (
	"context"
	"slices"
	"strings"
	"time"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

type Deps struct {
	Issues  app.IssueRepository
	Members app.MemberRepository
	Users   app.UserRepository // email + ngôn ngữ người được giao
	Auth    app.Authorizer
	Events  app.EventPublisher
	Tx      app.TxManager
	Audit   app.AuditLog
	Clock   app.Clock
	NewID   app.IDGenerator
	WebURL  string     // link mở conflict trong email
	Jira    JiraSyncer // nil = không tích hợp Jira
}

// JiraSyncer làm lại thao tác trên Jira bằng tài khoản Jira của chính người thao tác (sau khi đã lưu ở ReqSentinel).
// Trả nil khi không có gì để đồng bộ.
type JiraSyncer interface {
	SyncUpdate(ctx context.Context, actor domain.Actor, iss domain.Issue, statusChanged, assigneeChanged bool) *domain.JiraSync
	SyncComment(ctx context.Context, actor domain.Actor, iss domain.Issue, act domain.IssueActivity) *domain.JiraSync
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d: d} }

func (s *Service) List(ctx context.Context, actor domain.Actor, f domain.IssueFilter) ([]domain.Issue, int, error) {
	if _, _, err := s.d.Auth.Require(ctx, actor, f.ProjectID, domain.PermView); err != nil {
		return nil, 0, err
	}
	if f.Status != "" && !domain.IssueStatus(f.Status).Valid() && f.Status != "active" {
		return nil, 0, domain.Validation("invalid_status_filter", "Invalid status filter")
	}
	return s.d.Issues.List(ctx, f)
}

type Detail struct {
	Issue      domain.Issue
	Activities []domain.IssueActivity
}

func (s *Service) Get(ctx context.Context, actor domain.Actor, projectID, issueID string) (Detail, error) {
	if _, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermView); err != nil {
		return Detail{}, err
	}
	iss, err := s.d.Issues.Get(ctx, projectID, issueID)
	if err != nil {
		return Detail{}, app.NotFoundAs(err, "conflict_not_found", "Conflict not found")
	}
	acts, err := s.d.Issues.Activities(ctx, issueID)
	return Detail{Issue: iss, Activities: acts}, err
}

type UpdateInput struct {
	Status      *domain.IssueStatus
	AssigneeSet bool    // có gửi field assignee_id
	AssigneeID  *string // nil = bỏ giao
}

// Update đổi trạng thái / người được giao. JiraSync khác nil khi conflict đã gắn Jira (kết quả đồng bộ).
func (s *Service) Update(ctx context.Context, actor domain.Actor, projectID, issueID string, in UpdateInput, meta app.RequestMeta) (domain.Issue, *domain.JiraSync, error) {
	p, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermTriage)
	if err != nil {
		return domain.Issue{}, nil, err
	}
	var iss domain.Issue
	var statusChanged, assigneeChanged bool
	err = s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		iss, err = s.d.Issues.Get(ctx, projectID, issueID)
		if err != nil {
			return app.NotFoundAs(err, "conflict_not_found", "Conflict not found")
		}
		now := s.d.Clock()
		var acts []domain.IssueActivity
		var events []domain.Event
		actorID := actor.ID

		if in.Status != nil && *in.Status != iss.Status {
			if !iss.Status.CanTransitionTo(*in.Status) {
				return domain.Validation("invalid_transition", "Cannot change status from "+string(iss.Status)+" to "+string(*in.Status)).
					With(map[string]any{"from": iss.Status, "to": *in.Status})
			}
			from, to := string(iss.Status), string(*in.Status)
			iss.Status = *in.Status
			statusChanged = true
			if iss.Status == domain.IssueDone {
				iss.ResolvedBy, iss.ResolvedAt = &actorID, &now
			} else {
				iss.ResolvedBy, iss.ResolvedAt = nil, nil
			}
			acts = append(acts, s.activity(iss.ID, actor, domain.ActivityStatusChanged, nil, &from, &to, now))
			watchers, err := s.d.Issues.Participants(ctx, iss.ID)
			if err != nil {
				return err
			}
			to_ := recipients(actor.ID, iss.AssigneeID, watchers)
			events = append(events, s.event(domain.EventIssueStatusChanged, actor, p.Name, iss,
				to_, s.withMail(ctx, iss, to_, map[string]any{"from": from, "to": to})))
		}

		if in.AssigneeSet && !sameID(in.AssigneeID, iss.AssigneeID) {
			if in.AssigneeID != nil {
				m, err := s.d.Members.Get(ctx, projectID, *in.AssigneeID)
				if err != nil {
					return err
				}
				if m == nil || !m.Role.Can(domain.PermTriage) {
					return domain.Validation("invalid_assignee", "Assignee must be an owner or editor of this project")
				}
			}
			iss.AssigneeID = in.AssigneeID
			assigneeChanged = true
			acts = append(acts, s.activity(iss.ID, actor, domain.ActivityAssigned, nil, nil, in.AssigneeID, now))
			if in.AssigneeID != nil {
				extra := map[string]any{}
				if *in.AssigneeID != actor.ID { // tự giao cho mình thì không cần email
					u, err := s.d.Users.GetByID(ctx, *in.AssigneeID)
					if err != nil {
						return err
					}
					extra = app.WithRecipient(map[string]any{
						"conflict_url": s.conflictURL(iss),
					}, u)
				}
				events = append(events, s.event(domain.EventIssueAssigned, actor, p.Name, iss,
					domain.Recipients(actor.ID, in.AssigneeID), extra))
			}
		}

		if len(acts) == 0 {
			return nil
		}
		iss.UpdatedAt = now
		if err := s.d.Issues.Update(ctx, []domain.Issue{iss}); err != nil {
			return err
		}
		if err := s.d.Issues.AddActivities(ctx, acts); err != nil {
			return err
		}
		return s.d.Events.Publish(ctx, events...)
	})
	if err != nil {
		return iss, nil, err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "conflict.update", "conflict", iss.ID,
		map[string]any{"status": iss.Status, "assignee_id": iss.AssigneeID}))
	var sync *domain.JiraSync
	if s.d.Jira != nil {
		sync = s.d.Jira.SyncUpdate(ctx, actor, iss, statusChanged, assigneeChanged)
	}
	iss, err = s.d.Issues.Get(ctx, projectID, issueID)
	return iss, sync, err
}

func (s *Service) Comment(ctx context.Context, actor domain.Actor, projectID, issueID, body string) (domain.IssueActivity, *domain.JiraSync, error) {
	p, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermComment)
	if err != nil {
		return domain.IssueActivity{}, nil, err
	}
	body, err = domain.ValidateComment(body)
	if err != nil {
		return domain.IssueActivity{}, nil, err
	}
	var act domain.IssueActivity
	var iss domain.Issue
	err = s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		var err error
		iss, err = s.d.Issues.Get(ctx, projectID, issueID)
		if err != nil {
			return app.NotFoundAs(err, "conflict_not_found", "Conflict not found")
		}
		watchers, err := s.d.Issues.Participants(ctx, iss.ID)
		if err != nil {
			return err
		}
		act = s.activity(iss.ID, actor, domain.ActivityComment, &body, nil, nil, s.d.Clock())
		if err := s.d.Issues.AddActivities(ctx, []domain.IssueActivity{act}); err != nil {
			return err
		}
		to := recipients(actor.ID, iss.AssigneeID, watchers)
		return s.d.Events.Publish(ctx, s.event(domain.EventIssueCommented, actor, p.Name, iss,
			to, s.withMail(ctx, iss, to, map[string]any{"comment": truncate(body, 200)})))
	})
	if err != nil || s.d.Jira == nil {
		return act, nil, err
	}
	return act, s.d.Jira.SyncComment(ctx, actor, iss, act), nil
}

// ---------- Thay đổi đến từ Jira (đồng bộ ngược) ----------

// ExternalAuthor: người làm trên Jira. UserID khác nil khi người đó đã kết nối Jira với ReqSentinel.
type ExternalAuthor struct {
	UserID *string
	Name   string // tên trên Jira
}

type ExternalComment struct {
	Author        ExternalAuthor
	Body          string
	JiraCommentID string
	At            time.Time
	Mentioned     []string // user được @nhắc: đã có thông báo "nhắc tên" riêng, không báo thêm "bình luận mới"
}

// ExternalChange: những gì đã đổi trên Jira so với ReqSentinel.
type ExternalChange struct {
	Status      *domain.IssueStatus
	StatusBy    ExternalAuthor
	AssigneeSet bool
	AssigneeID  *string // nil = bỏ giao
	AssigneeBy  ExternalAuthor
	Comments    []ExternalComment
	// JiraUpdatedAt: "updated" của issue Jira đã xử lý; lần sau chỉ xử lý khi Jira có thay đổi mới hơn.
	JiraUpdatedAt time.Time
}

// ApplyExternal ghi lại trên ReqSentinel các thao tác đã làm trực tiếp trên Jira (không đẩy ngược lên Jira nữa).
// Hoạt động mang nhãn "qua Jira" và đứng tên người đã làm trên Jira.
func (s *Service) ApplyExternal(ctx context.Context, projectID, issueID string, ch ExternalChange) error {
	return s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		iss, err := s.d.Issues.Get(ctx, projectID, issueID)
		if err != nil {
			return err
		}
		p, err := s.d.Auth.Projects.Get(ctx, projectID)
		if err != nil {
			return err
		}
		watchers, err := s.d.Issues.Participants(ctx, iss.ID)
		if err != nil {
			return err
		}
		now := s.d.Clock()
		var acts []domain.IssueActivity
		var events []domain.Event
		changed := false

		if ch.Status != nil && *ch.Status != iss.Status && ch.Status.Valid() {
			from, to := string(iss.Status), string(*ch.Status)
			iss.Status = *ch.Status
			if iss.Status == domain.IssueDone {
				iss.ResolvedBy, iss.ResolvedAt = ch.StatusBy.UserID, &now
			} else {
				iss.ResolvedBy, iss.ResolvedAt = nil, nil
			}
			if iss.Status == domain.IssueDone && iss.ResolvedBy == nil {
				// Người đóng trên Jira chưa kết nối: vẫn tính là người đóng (không phải hệ thống tự đóng).
				iss.ResolvedBy = s.firstOwner(ctx, projectID)
			}
			acts = append(acts, s.external(iss.ID, ch.StatusBy, domain.ActivityStatusChanged, nil, &from, &to, now))
			to_ := recipients(ptrVal(ch.StatusBy.UserID), iss.AssigneeID, watchers)
			events = append(events, s.event(domain.EventIssueStatusChanged, s.extActor(ctx, ch.StatusBy), p.Name, iss,
				to_, s.withMail(ctx, iss, to_, map[string]any{"from": from, "to": to, "via": "jira"})))
			changed = true
		}

		if ch.AssigneeSet && !sameID(ch.AssigneeID, iss.AssigneeID) {
			if ch.AssigneeID != nil {
				m, err := s.d.Members.Get(ctx, projectID, *ch.AssigneeID)
				if err != nil {
					return err
				}
				if m == nil || !m.Role.Can(domain.PermTriage) {
					ch.AssigneeSet = false // người được gán trên Jira không xử lý được conflict ở ReqSentinel
				}
			}
			if ch.AssigneeSet {
				iss.AssigneeID = ch.AssigneeID
				acts = append(acts, s.external(iss.ID, ch.AssigneeBy, domain.ActivityAssigned, nil, nil, ch.AssigneeID, now))
				if ch.AssigneeID != nil && *ch.AssigneeID != ptrVal(ch.AssigneeBy.UserID) {
					u, err := s.d.Users.GetByID(ctx, *ch.AssigneeID)
					if err != nil {
						return err
					}
					extra := app.WithRecipient(map[string]any{"via": "jira",
						"conflict_url": s.conflictURL(iss)}, u)
					events = append(events, s.event(domain.EventIssueAssigned, s.extActor(ctx, ch.AssigneeBy), p.Name, iss,
						domain.Recipients(ptrVal(ch.AssigneeBy.UserID), ch.AssigneeID), extra))
				}
				changed = true
			}
		}

		for _, c := range ch.Comments {
			body, err := domain.ValidateComment(truncate(c.Body, 4990))
			if err != nil {
				continue // bình luận rỗng (vd chỉ có ảnh)
			}
			a := s.external(iss.ID, c.Author, domain.ActivityComment, &body, nil, nil, c.At)
			id := c.JiraCommentID
			a.JiraCommentID = &id
			acts = append(acts, a)
			to := slices.DeleteFunc(recipients(ptrVal(c.Author.UserID), iss.AssigneeID, watchers),
				func(id string) bool { return slices.Contains(c.Mentioned, id) })
			events = append(events, s.event(domain.EventIssueCommented, s.extActor(ctx, c.Author), p.Name, iss,
				to, s.withMail(ctx, iss, to, map[string]any{"comment": truncate(body, 200), "via": "jira"})))
		}

		if changed {
			iss.UpdatedAt = now
			if err := s.d.Issues.Update(ctx, []domain.Issue{iss}); err != nil {
				return err
			}
		}
		if err := s.d.Issues.AddActivities(ctx, acts); err != nil {
			return err
		}
		if err := s.d.Events.Publish(ctx, events...); err != nil {
			return err
		}
		return s.d.Issues.SetJiraUpdated(ctx, iss.ID, ch.JiraUpdatedAt)
	})
}

func (s *Service) external(issueID string, by ExternalAuthor, kind domain.ActivityKind, body, from, to *string, at time.Time) domain.IssueActivity {
	a := domain.IssueActivity{ID: s.d.NewID(), IssueID: issueID, ActorID: by.UserID, Kind: kind, Body: body,
		FromValue: from, ToValue: to, CreatedAt: at, ViaJira: true}
	if by.UserID == nil {
		label := jiraLabel(by.Name)
		a.ActorLabel = &label
	}
	return a
}

// jiraLabel: tên người làm trên Jira chưa kết nối với ReqSentinel; Jira không cho biết ai thì ghi "Jira".
func jiraLabel(name string) string {
	if strings.TrimSpace(name) == "" {
		return "Jira"
	}
	return name + " (Jira)"
}

// extActor: người làm dưới dạng Actor cho sự kiện. Người đã kết nối Jira thì dùng tên trên ReqSentinel (tên tài khoản
// Atlassian có thể khác hẳn, vd "Req Sentinel"), chưa kết nối thì tên trên Jira kèm "(Jira)".
func (s *Service) extActor(ctx context.Context, by ExternalAuthor) domain.Actor {
	if by.UserID == nil {
		return domain.Actor{Name: jiraLabel(by.Name)}
	}
	if u, err := s.d.Users.GetByID(ctx, *by.UserID); err == nil {
		return u.Actor()
	}
	return domain.Actor{ID: *by.UserID, Name: by.Name}
}

func (s *Service) firstOwner(ctx context.Context, projectID string) *string {
	members, err := s.d.Members.List(ctx, projectID)
	if err != nil {
		return nil
	}
	for _, m := range members {
		if m.Role == domain.ProjectOwner {
			id := m.UserID
			return &id
		}
	}
	return nil
}

func ptrVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s *Service) activity(issueID string, actor domain.Actor, kind domain.ActivityKind, body, from, to *string, at time.Time) domain.IssueActivity {
	id, name := actor.ID, actor.DisplayName()
	return domain.IssueActivity{ID: s.d.NewID(), IssueID: issueID, ActorID: &id, ActorName: &name, Kind: kind,
		Body: body, FromValue: from, ToValue: to, CreatedAt: at}
}

func (s *Service) event(typ string, actor domain.Actor, projectName string, iss domain.Issue, to []string, extra map[string]any) domain.Event {
	data := map[string]any{
		"project_id": iss.ProjectID, "project_name": projectName, "issue_id": iss.ID,
		"conflict_type": iss.Type, "status": iss.Status, "explanation": truncate(iss.Explanation, 200),
	}
	for k, v := range extra {
		data[k] = v
	}
	return app.NewEvent(s.d.NewID, s.d.Clock, typ, &actor, to, data)
}

// conflictURL: link mở conflict trên ReqSentinel (email luôn dẫn về webapp, không dẫn sang Jira).
func (s *Service) conflictURL(iss domain.Issue) string {
	return s.d.WebURL + "/projects/" + iss.ProjectID + "?tab=conflicts&issue=" + iss.ID
}

// withMail gắn danh sách người nhận email (email, tên, ngôn ngữ) và link conflict vào dữ liệu sự kiện.
// Email chỉ là kênh phụ: không đọc được người nhận thì bỏ qua người đó, không chặn thao tác.
func (s *Service) withMail(ctx context.Context, iss domain.Issue, ids []string, data map[string]any) map[string]any {
	list := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		u, err := s.d.Users.GetByID(ctx, id)
		if err != nil || !u.IsActive() || u.Email == "" {
			continue
		}
		r := domain.RecipientData(u.Email, u.FullName, u.PreferredLocale())
		r["user_id"] = id
		list = append(list, r)
	}
	data["recipients_email"] = list
	data["conflict_url"] = s.conflictURL(iss)
	return data
}

func recipients(actorID string, assignee *string, watchers []string) []string {
	ids := []*string{assignee}
	for i := range watchers {
		ids = append(ids, &watchers[i])
	}
	return domain.Recipients(actorID, ids...)
}

func sameID(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
