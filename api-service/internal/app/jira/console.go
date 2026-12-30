package jira

// Màn issue Jira trong ReqSentinel: xem danh sách issue của project Jira đã gắn, mở một issue để sửa như trên Jira
// (tiêu đề, mô tả có định dạng, độ ưu tiên, người nhận, ngày, ước lượng, trạng thái, bình luận), tạo task riêng.
// Mọi thao tác đi bằng tài khoản Jira của chính người làm. Issue gắn với conflict thì sau mỗi thao tác kéo về ngay
// (PullKey) để conflict đổi theo (trạng thái, người xử lý, bình luận); task riêng thì ReqSentinel tự gửi thông báo,
// vì email của Jira đã tắt.

import (
	"context"
	"slices"
	"strings"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// consoleProject: project đã gắn Jira mà actor có quyền perm.
func (s *Service) consoleProject(ctx context.Context, actor domain.Actor, projectID string, perm domain.Permission) (domain.Project, error) {
	if !s.Enabled() {
		return domain.Project{}, domain.ErrJiraNotConfigured
	}
	p, _, err := s.d.Auth.Require(ctx, actor, projectID, perm)
	if err != nil {
		return domain.Project{}, err
	}
	if p.JiraProjectKey == nil {
		return domain.Project{}, domain.ErrJiraProjectNotSet
	}
	return p, nil
}

// consoleIssue: như consoleProject, và key phải là issue của project Jira đã gắn (không mở issue của project khác).
func (s *Service) consoleIssue(ctx context.Context, actor domain.Actor, projectID, key string, perm domain.Permission) (domain.Project, string, error) {
	p, err := s.consoleProject(ctx, actor, projectID, perm)
	if err != nil {
		return p, "", err
	}
	key = strings.ToUpper(strings.TrimSpace(key))
	if !domain.ValidJiraIssueKey(key) || !strings.HasPrefix(key, *p.JiraProjectKey+"-") {
		return p, "", domain.ErrJiraIssueNotFound
	}
	return p, key, nil
}

// people: tra tài khoản Jira → người dùng ReqSentinel (đã kết nối Jira), nhớ trong một lần gọi.
type people struct {
	s     *Service
	cache map[string]*domain.JiraPerson
}

func (s *Service) newPeople() *people { return &people{s: s, cache: map[string]*domain.JiraPerson{}} }

func (pp *people) fill(ctx context.Context, p *domain.JiraPerson) *domain.JiraPerson {
	if p == nil || p.AccountID == "" {
		return p
	}
	if c, ok := pp.cache[p.AccountID]; ok {
		out := *p
		out.UserID, out.UserName = c.UserID, c.UserName
		out.AvatarURL, out.AvatarUpdatedAt = c.AvatarURL, c.AvatarUpdatedAt
		return &out
	}
	known := &domain.JiraPerson{}
	if l, err := pp.s.d.Links.GetByAccount(ctx, p.AccountID); err == nil {
		known.UserID = l.UserID
		if pp.s.d.Users != nil {
			if u, err := pp.s.d.Users.GetByID(ctx, l.UserID); err == nil {
				known.UserName = u.Actor().DisplayName()
				known.AvatarURL, known.AvatarUpdatedAt = u.AvatarURL, u.AvatarUpdatedAt
			}
		}
	}
	pp.cache[p.AccountID] = known
	return pp.fill(ctx, p)
}

// conflictOf: conflict của project gắn với issue key ("" nếu là task riêng).
func (s *Service) conflictOf(ctx context.Context, projectID, key string) (domain.Issue, bool) {
	issues, err := s.d.Issues.FindByJiraKey(ctx, key)
	if err != nil {
		return domain.Issue{}, false
	}
	for _, iss := range issues {
		if iss.ProjectID == projectID {
			return iss, true
		}
	}
	return domain.Issue{}, false
}

// ListIssues: issue của project Jira đã gắn, đánh dấu issue nào gắn với conflict.
func (s *Service) ListIssues(ctx context.Context, actor domain.Actor, projectID string) ([]domain.JiraIssueItem, error) {
	p, err := s.consoleProject(ctx, actor, projectID, domain.PermView)
	if err != nil {
		return nil, err
	}
	items, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraIssueItem, error) {
		return s.d.Client.ProjectIssues(ctx, a, *p.JiraProjectKey)
	})
	if err != nil {
		return nil, err
	}
	linked, err := s.d.Issues.ListJiraLinked(ctx)
	if err != nil {
		return nil, err
	}
	conflictByKey := map[string]string{}
	for _, iss := range linked {
		if iss.ProjectID == projectID && iss.JiraIssueKey != nil {
			conflictByKey[*iss.JiraIssueKey] = iss.ID
		}
	}
	pp := s.newPeople()
	for i := range items {
		items[i].URL = s.IssueURL(items[i].Key)
		items[i].ConflictID = conflictByKey[items[i].Key]
		items[i].Assignee = pp.fill(ctx, items[i].Assignee)
	}
	return items, nil
}

// IssueDetail: một issue để xem / sửa. Người không có quyền xử lý (viewer) chỉ xem được.
func (s *Service) IssueDetail(ctx context.Context, actor domain.Actor, projectID, key string) (domain.JiraIssueDetail, error) {
	p, key, err := s.consoleIssue(ctx, actor, projectID, key, domain.PermView)
	if err != nil {
		return domain.JiraIssueDetail{}, err
	}
	d, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (domain.JiraIssueDetail, error) {
		return s.d.Client.IssueDetail(ctx, a, key)
	})
	if err != nil {
		return d, err
	}
	d.URL = s.IssueURL(d.Key)
	if d.Parent != nil {
		d.Parent.URL = s.IssueURL(d.Parent.Key)
	}
	for i := range d.Subtasks {
		d.Subtasks[i].URL = s.IssueURL(d.Subtasks[i].Key)
	}
	pp := s.newPeople()
	d.Assignee, d.Reporter = pp.fill(ctx, d.Assignee), pp.fill(ctx, d.Reporter)
	if len(d.Subtasks) > 0 {
		children, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraIssueItem, error) {
			return s.d.Client.ChildIssues(ctx, a, d.Key)
		})
		if err == nil { // không đọc được thì vẫn còn danh sách subtask rút gọn
			for i := range children {
				children[i].URL = s.IssueURL(children[i].Key)
				children[i].Assignee = pp.fill(ctx, children[i].Assignee)
			}
			d.Children = children
		}
	}
	if iss, ok := s.conflictOf(ctx, p.ID, d.Key); ok {
		d.ConflictID = iss.ID
	}
	if _, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermTriage); err != nil {
		d.Editable = domain.JiraEditable{}
	}
	return d, nil
}

// EditIssue sửa các trường đã đổi. Người nhận chỉ chọn trong thành viên xử lý được conflict và đã kết nối Jira.
func (s *Service) EditIssue(ctx context.Context, actor domain.Actor, projectID, key string, e domain.JiraIssueEdit,
	meta app.RequestMeta) (domain.JiraIssueDetail, error) {
	p, key, err := s.consoleIssue(ctx, actor, projectID, key, domain.PermTriage)
	if err != nil {
		return domain.JiraIssueDetail{}, err
	}
	if e, err = e.Normalize(); err != nil {
		return domain.JiraIssueDetail{}, err
	}
	if e.Empty() {
		return s.IssueDetail(ctx, actor, projectID, key)
	}
	cur, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (domain.JiraIssueDetail, error) {
		return s.d.Client.IssueDetail(ctx, a, key)
	})
	if err != nil {
		return domain.JiraIssueDetail{}, err
	}
	fields := map[string]any{}
	if e.Summary != nil {
		fields["summary"] = *e.Summary
	}
	if e.Description != nil {
		fields["description"] = rawJSON(e.Description)
	}
	if e.PriorityID != nil && *e.PriorityID != "" {
		fields["priority"] = map[string]string{"id": *e.PriorityID}
	}
	if e.DueDate != nil {
		fields["duedate"] = nullIfEmpty(*e.DueDate)
	}
	if e.StartDate != nil {
		if cur.StartDateField == "" {
			return domain.JiraIssueDetail{}, domain.Validation("jira_field_not_editable", "This field cannot be edited in Jira")
		}
		fields[cur.StartDateField] = nullIfEmpty(*e.StartDate)
	}
	if e.Estimate != nil {
		if *e.Estimate == "" {
			return domain.JiraIssueDetail{}, domain.Validation("jira_estimate_clear", "Jira does not allow clearing the estimate here")
		}
		fields["timetracking"] = map[string]string{"originalEstimate": *e.Estimate}
	}
	if len(fields) > 0 {
		if err := do(ctx, s, actor.ID, func(a domain.JiraAuth) error { return s.d.Client.EditIssue(ctx, a, key, fields) }); err != nil {
			return domain.JiraIssueDetail{}, err
		}
	}
	var assignedTo string
	if e.AssigneeID != nil && !s.sameAccount(ctx, cur.Assignee, *e.AssigneeID) {
		account := ""
		if *e.AssigneeID != "" {
			if account, err = s.assigneeAccount(ctx, projectID, *e.AssigneeID); err != nil {
				return domain.JiraIssueDetail{}, err
			}
		}
		if err := do(ctx, s, actor.ID, func(a domain.JiraAuth) error { return s.d.Client.Assign(ctx, a, key, account) }); err != nil {
			return domain.JiraIssueDetail{}, err
		}
		assignedTo = *e.AssigneeID
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "jira.issue_edit", "jira_issue", key, map[string]any{"project_id": p.ID}))
	iss, linked := s.conflictOf(ctx, p.ID, key)
	if linked {
		s.pullNow(ctx, key)
	}
	// Issue gắn xung đột: đồng bộ ngược tự báo khi người được giao ở ReqSentinel đổi. Nếu ReqSentinel đã ghi sẵn
	// người này (Jira và ReqSentinel lệch nhau từ trước) thì đồng bộ không thấy gì đổi → tự báo ở đây.
	alreadyThere := linked && iss.AssigneeID != nil && *iss.AssigneeID == assignedTo
	if assignedTo != "" && assignedTo != actor.ID && (!linked || alreadyThere) {
		s.taskEvent(ctx, domain.EventJiraTaskAssigned, actor, p, key, cur.Summary, []string{assignedTo}, nil)
	}
	d, err := s.IssueDetail(ctx, actor, projectID, key)
	if err == nil {
		// Như Jira: mọi thay đổi đều báo người nhận (cũ và mới) và người tạo; người vừa được giao đã có thông báo riêng.
		pp := s.newPeople()
		cur.Assignee, cur.Reporter = pp.fill(ctx, cur.Assignee), pp.fill(ctx, cur.Reporter)
		s.notifyUpdate(ctx, actor, p, key, d.Summary, issueChanges(cur, d, e.Description != nil),
			[]*domain.JiraPerson{cur.Assignee, d.Assignee, cur.Reporter}, assignedTo)
	}
	return d, err
}

// sameAccount: người dùng userID chính là tài khoản Jira cur ("" = không ai).
func (s *Service) sameAccount(ctx context.Context, cur *domain.JiraPerson, userID string) bool {
	if cur == nil {
		return userID == ""
	}
	if userID == "" {
		return false
	}
	l, err := s.d.Links.Get(ctx, userID)
	return err == nil && l.AccountID == cur.AccountID
}

func nullIfEmpty(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// pullNow: issue gắn conflict vừa được sửa trên Jira từ ReqSentinel → cập nhật conflict ngay (không chờ chu kỳ).
func (s *Service) pullNow(ctx context.Context, key string) {
	if err := s.PullKey(ctx, key); err != nil {
		s.d.Log.WarnContext(ctx, "jira pull after edit failed", "jira_key", key, "err", err)
	}
}

// Transitions: các bước chuyển trạng thái được phép của issue.
func (s *Service) IssueTransitions(ctx context.Context, actor domain.Actor, projectID, key string) ([]domain.JiraTransition, error) {
	_, key, err := s.consoleIssue(ctx, actor, projectID, key, domain.PermTriage)
	if err != nil {
		return nil, err
	}
	return call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraTransition, error) {
		return s.d.Client.Transitions(ctx, a, key)
	})
}

// TransitionIssue chuyển trạng thái issue theo một bước chuyển của workflow Jira.
func (s *Service) TransitionIssue(ctx context.Context, actor domain.Actor, projectID, key, transitionID string,
	meta app.RequestMeta) (domain.JiraIssueDetail, error) {
	p, key, err := s.consoleIssue(ctx, actor, projectID, key, domain.PermTriage)
	if err != nil {
		return domain.JiraIssueDetail{}, err
	}
	transitionID = strings.TrimSpace(transitionID)
	if !jiraNumericID(transitionID) {
		return domain.JiraIssueDetail{}, domain.Validation("invalid_jira_field", "Invalid transition")
	}
	before, _ := call(ctx, s, actor.ID, func(a domain.JiraAuth) (domain.JiraIssueDetail, error) {
		return s.d.Client.IssueDetail(ctx, a, key)
	})
	if err := do(ctx, s, actor.ID, func(a domain.JiraAuth) error { return s.d.Client.Transition(ctx, a, key, transitionID) }); err != nil {
		return domain.JiraIssueDetail{}, err
	}
	_, linked := s.conflictOf(ctx, p.ID, key)
	if linked {
		s.pullNow(ctx, key)
	}
	d, err := s.IssueDetail(ctx, actor, projectID, key)
	// Issue gắn xung đột: đồng bộ ngược đã báo đổi trạng thái của xung đột; task riêng thì báo ở đây.
	if err == nil && !linked && before.Status.Name != d.Status.Name {
		s.notifyUpdate(ctx, actor, p, key, d.Summary, []map[string]string{{"field": "status", "from": before.Status.Name, "to": d.Status.Name}},
			[]*domain.JiraPerson{d.Assignee, d.Reporter}, "")
	}
	detail := map[string]any{"project_id": p.ID, "transition": transitionID}
	if err == nil && d.Status.Name != "" {
		detail["to"] = d.Status.Name // nhật ký dự án hiện tên trạng thái đích thay vì mã bước chuyển
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "jira.issue_transition", "jira_issue", key, detail))
	return d, err
}

func jiraNumericID(v string) bool {
	if v == "" || len(v) > 18 {
		return false
	}
	for _, r := range v {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// IssueComments: bình luận trên Jira (100 mới nhất, cũ trước) kèm định dạng và người ReqSentinel tương ứng.
func (s *Service) IssueComments(ctx context.Context, actor domain.Actor, projectID, key string) ([]domain.JiraComment, error) {
	p, key, err := s.consoleIssue(ctx, actor, projectID, key, domain.PermView)
	if err != nil {
		return nil, err
	}
	comments, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraComment, error) {
		return s.d.Client.Comments(ctx, a, key)
	})
	if err != nil {
		return nil, err
	}
	pp := s.newPeople()
	reactions := s.reactionsOf(ctx, p.ID, key)
	parents := s.parentsOf(ctx, p.ID, key)
	ids := map[string]bool{}
	for _, c := range comments {
		ids[c.ID] = true
	}
	for i := range comments {
		c := &comments[i]
		c.Author = pp.fill(ctx, &domain.JiraPerson{AccountID: c.AuthorAccountID, Name: c.AuthorName})
		c.Reactions = reactions[c.ID]
		if parent := parents[c.ID]; ids[parent] && parent != c.ID {
			c.ParentID = parent // gốc đã bị xóa trên Jira thì trả lời hiện như bình luận gốc
		}
	}
	return comments, nil
}

// AddIssueComment viết bình luận có định dạng lên Jira bằng tài khoản người viết.
func (s *Service) AddIssueComment(ctx context.Context, actor domain.Actor, projectID, key string, body []byte,
	meta app.RequestMeta) error {
	return s.ReplyIssueComment(ctx, actor, projectID, key, "", body, meta)
}

// ReplyIssueComment viết bình luận; parentID khác rỗng thì là trả lời bình luận đó (hiện dạng cây một cấp như Jira:
// trả lời một câu trả lời thì gắn vào bình luận gốc của nó).
func (s *Service) ReplyIssueComment(ctx context.Context, actor domain.Actor, projectID, key, parentID string, body []byte,
	meta app.RequestMeta) error {
	p, key, err := s.consoleIssue(ctx, actor, projectID, key, domain.PermComment)
	if err != nil {
		return err
	}
	if err := domain.ValidateADF(body); err != nil {
		return err
	}
	if domain.ADFEmpty(body) {
		return domain.Validation("comment_empty", "Comment must not be empty")
	}
	if parentID != "" {
		if parentID, err = s.threadRoot(ctx, actor.ID, p.ID, key, parentID); err != nil {
			return err
		}
	}
	id, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (string, error) {
		return s.d.Client.AddCommentADF(ctx, a, key, body)
	})
	if err != nil {
		return err
	}
	audit := map[string]any{"project_id": p.ID}
	if parentID != "" && id != "" {
		audit["parent_id"] = parentID
		if err := s.d.Reactions.SetParent(ctx, p.ID, key, id, parentID); err != nil {
			s.d.Log.WarnContext(ctx, "jira comment thread save failed", "jira_key", key, "err", err)
		}
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "jira.issue_comment", "jira_issue", key, audit))
	mentioned := s.mentionedMembers(ctx, p.ID, actor.ID, body) // người được @nhắc: báo riêng như Jira
	if _, linked := s.conflictOf(ctx, p.ID, key); linked {
		s.pullNow(ctx, key) // bình luận về conflict, đứng tên người viết, gửi thông báo như bình luận thường
		if len(mentioned) > 0 {
			s.notifyMentions(ctx, actor, p, key, s.summaryOf(ctx, actor.ID, key), mentioned, body)
		}
		return nil
	}
	// Task riêng: báo người theo dõi như Jira (người được giao, người tạo, người từng bình luận), trừ người viết.
	d, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (domain.JiraIssueDetail, error) {
		return s.d.Client.IssueDetail(ctx, a, key)
	})
	if err != nil {
		s.notifyMentions(ctx, actor, p, key, "", mentioned, body)
		return nil
	}
	s.notifyMentions(ctx, actor, p, key, d.Summary, mentioned, body)
	comments, _ := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraComment, error) {
		return s.d.Client.Comments(ctx, a, key)
	})
	to := s.commentWatchers(ctx, p.ID, d, comments, actor.ID, mentioned)
	s.taskEvent(ctx, domain.EventJiraTaskCommented, actor, p, key, d.Summary, to,
		map[string]any{"comment": truncate(adfPlain(body), 200)})
	return nil
}

// ProjectForm: dữ liệu cho hộp thoại tạo task riêng (không gắn conflict).
func (s *Service) ProjectForm(ctx context.Context, actor domain.Actor, projectID string) (domain.JiraIssueForm, error) {
	p, err := s.consoleProject(ctx, actor, projectID, domain.PermTriage)
	if err != nil {
		return domain.JiraIssueForm{}, err
	}
	return s.form(ctx, actor, p, nil)
}

// CreateTask tạo task riêng trong project Jira đã gắn (không gắn với conflict nào).
func (s *Service) CreateTask(ctx context.Context, actor domain.Actor, projectID string, form domain.JiraIssueInput,
	meta app.RequestMeta) (domain.JiraIssueRef, error) {
	p, err := s.consoleProject(ctx, actor, projectID, domain.PermTriage)
	if err != nil {
		return domain.JiraIssueRef{}, err
	}
	if strings.TrimSpace(form.Summary) == "" {
		return domain.JiraIssueRef{}, domain.Validation("jira_summary_required", "Summary is required")
	}
	types, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraIssueType, error) {
		return s.d.Client.IssueTypes(ctx, a, *p.JiraProjectKey)
	})
	if err != nil {
		return domain.JiraIssueRef{}, err
	}
	in := domain.JiraNewIssue{ProjectKey: *p.JiraProjectKey, IssueTypeID: pickIssueType(types), Labels: []string{"reqsentinel"}}
	if err := s.applyForm(ctx, actor, projectID, types, form, &in); err != nil {
		return domain.JiraIssueRef{}, err
	}
	if in.ParentKey != "" && !strings.HasPrefix(in.ParentKey, *p.JiraProjectKey+"-") {
		return domain.JiraIssueRef{}, domain.Validation("invalid_jira_issue_key", "The parent issue must be in this Jira project")
	}
	key, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (string, error) { return s.d.Client.CreateIssue(ctx, a, in) })
	if err != nil {
		return domain.JiraIssueRef{}, err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "jira.task_create", "jira_issue", key, map[string]any{"project_id": p.ID}))
	if form.AssigneeID != "" && form.AssigneeID != actor.ID {
		s.taskEvent(ctx, domain.EventJiraTaskAssigned, actor, p, key, in.Summary, []string{form.AssigneeID}, nil)
	}
	return domain.JiraIssueRef{Key: key, Summary: in.Summary, URL: s.IssueURL(key)}, nil
}

// TaskURL: link mở task trên ReqSentinel (email dẫn về webapp, không dẫn sang Jira).
func (s *Service) TaskURL(projectID, key string) string {
	return strings.TrimRight(s.d.WebURL, "/") + "/projects/" + projectID + "?tab=conflicts&view=tasks&task=" + key
}

// taskEvent: thông báo (trong app + email) về task Jira riêng cho người nhận to, trừ người làm.
func (s *Service) taskEvent(ctx context.Context, typ string, actor domain.Actor, p domain.Project, key, summary string,
	to []string, extra map[string]any) {
	if s.d.Events == nil || s.d.Users == nil {
		return
	}
	ids := make([]*string, 0, len(to))
	for i := range to {
		ids = append(ids, &to[i])
	}
	recipients := domain.Recipients(actor.ID, ids...)
	if len(recipients) == 0 {
		return
	}
	mails := []map[string]any{}
	for _, id := range recipients {
		if u, err := s.d.Users.GetByID(ctx, id); err == nil && u.IsActive() && u.Email != "" {
			r := domain.RecipientData(u.Email, u.FullName, u.PreferredLocale())
			r["user_id"] = id
			mails = append(mails, r)
		}
	}
	data := map[string]any{"project_id": p.ID, "project_name": p.Name, "jira_key": key, "summary": truncate(summary, 200),
		"task_url": s.TaskURL(p.ID, key), "recipients_email": mails}
	for k, v := range extra {
		data[k] = v
	}
	if u, err := s.d.Users.GetByID(ctx, actor.ID); err == nil {
		actor = u.Actor()
	}
	if err := s.d.Events.Publish(ctx, app.NewEvent(s.d.NewID, s.d.Clock, typ, &actor, recipients, data)); err != nil {
		s.d.Log.WarnContext(ctx, "jira task event failed", "jira_key", key, "err", err)
	}
}

// issueChanges: các trường đã đổi giữa trước và sau khi sửa (để liệt kê trong thông báo / email).
func issueChanges(before, after domain.JiraIssueDetail, descEdited bool) []map[string]string {
	out := []map[string]string{}
	add := func(field, from, to string) {
		if from != to {
			out = append(out, map[string]string{"field": field, "from": from, "to": to})
		}
	}
	name := func(p *domain.JiraPerson) string {
		if p == nil {
			return ""
		}
		if p.UserName != "" {
			return p.UserName
		}
		return p.Name
	}
	prio := func(p *domain.JiraPriority) string {
		if p == nil {
			return ""
		}
		return p.Name
	}
	add("summary", before.Summary, after.Summary)
	account := func(p *domain.JiraPerson) string {
		if p == nil {
			return ""
		}
		return p.AccountID
	}
	if account(before.Assignee) != account(after.Assignee) { // so theo tài khoản: tên trên Jira và ReqSentinel có thể khác
		out = append(out, map[string]string{"field": "assignee", "from": name(before.Assignee), "to": name(after.Assignee)})
	}
	add("priority", prio(before.Priority), prio(after.Priority))
	add("start_date", before.StartDate, after.StartDate)
	add("due_date", before.DueDate, after.DueDate)
	add("estimate", before.OriginalEstimate, after.OriginalEstimate)
	if descEdited && string(before.Description) != string(after.Description) {
		out = append(out, map[string]string{"field": "description", "from": "", "to": ""})
	}
	return out
}

// notifyUpdate: báo (trong app + email) cho người liên quan tới issue — người nhận, người tạo — trừ người sửa và
// người skip (đã có thông báo riêng, vd vừa được giao).
func (s *Service) notifyUpdate(ctx context.Context, actor domain.Actor, p domain.Project, key, summary string,
	changes []map[string]string, people []*domain.JiraPerson, skip string) {
	if len(changes) == 0 {
		return
	}
	to := []string{}
	for _, person := range people {
		if person == nil || person.AccountID == "" {
			continue
		}
		l, err := s.d.Links.GetByAccount(ctx, person.AccountID)
		if err != nil || l.UserID == skip || slices.Contains(to, l.UserID) {
			continue
		}
		to = append(to, l.UserID)
	}
	items := make([]any, 0, len(changes))
	for _, c := range changes {
		items = append(items, map[string]any{"field": c["field"], "from": truncate(c["from"], 200), "to": truncate(c["to"], 200)})
	}
	s.taskEvent(ctx, domain.EventJiraTaskUpdated, actor, p, key, summary, to, map[string]any{"changes": items})
}
