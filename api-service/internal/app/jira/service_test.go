package jira

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/app/conflicts"
	"reqsentinel/api/internal/domain"
)

// ---------- fakes ----------

type fakeLinks struct {
	m        map[string]domain.JiraLink
	seen     map[string]bool
	reported map[string]time.Time
	snap     map[string]string // "<project>/<account>" → role id
	system   string            // user id của quản trị viên đã kết nối (tài khoản hệ thống)
}

func (f *fakeLinks) MemberSnapshot(_ context.Context, pid string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range f.snap {
		if a, ok := strings.CutPrefix(k, pid+"/"); ok {
			out[a] = v
		}
	}
	return out, nil
}

func (f *fakeLinks) SetMemberSnapshot(_ context.Context, pid, account, role string) error {
	if f.snap == nil {
		f.snap = map[string]string{}
	}
	if role == "" {
		delete(f.snap, pid+"/"+account)
	} else {
		f.snap[pid+"/"+account] = role
	}
	return nil
}

func (f *fakeLinks) All(context.Context) ([]domain.JiraLink, error) {
	out := []domain.JiraLink{}
	for _, l := range f.m {
		out = append(out, l)
	}
	return out, nil
}
func (f *fakeLinks) ClaimProject(_ context.Context, id string) (bool, error) {
	if f.seen[id] {
		return false, nil
	}
	f.seen[id] = true
	return true, nil
}
func (f *fakeLinks) UnclaimProject(_ context.Context, id string) error {
	delete(f.seen, id)
	return nil
}
func (f *fakeLinks) DueForReport(_ context.Context, before time.Time, limit int) ([]domain.JiraLink, error) {
	out := []domain.JiraLink{}
	for _, l := range f.m {
		if r, ok := f.reported[l.UserID]; (!ok || r.Before(before)) && len(out) < limit {
			out = append(out, l)
		}
	}
	return out, nil
}
func (f *fakeLinks) MarkReported(_ context.Context, ids []string, at time.Time) error {
	for _, id := range ids {
		f.reported[id] = at
	}
	return nil
}
func (f *fakeLinks) SetProfile(_ context.Context, id, name string, at time.Time) error {
	l := f.m[id]
	l.DisplayName, l.ProfileAt = name, at
	f.m[id] = l
	return nil
}
func (f *fakeLinks) SetProjectsBaselined(_ context.Context, id string) error {
	l := f.m[id]
	l.ProjectsBaselined = true
	f.m[id] = l
	return nil
}

func (f *fakeLinks) Get(_ context.Context, id string) (domain.JiraLink, error) {
	l, ok := f.m[id]
	if !ok {
		return l, domain.ErrNotFound
	}
	return l, nil
}
func (f *fakeLinks) Put(_ context.Context, l domain.JiraLink) error {
	l.ProjectsBaselined = f.m[l.UserID].ProjectsBaselined // như upsert: không đụng cột này
	f.m[l.UserID] = l
	return nil
}
func (f *fakeLinks) Delete(_ context.Context, id string) error { delete(f.m, id); return nil }
func (f *fakeLinks) GetByAccount(_ context.Context, account string) (domain.JiraLink, error) {
	for _, l := range f.m {
		if l.AccountID == account {
			return l, nil
		}
	}
	return domain.JiraLink{}, domain.ErrNotFound
}
func (f *fakeLinks) System(context.Context) (domain.JiraLink, error) {
	if l, ok := f.m[f.system]; ok && f.system != "" {
		return l, nil
	}
	return domain.JiraLink{}, domain.ErrNotFound
}
func (f *fakeLinks) ReaderForProject(context.Context, string) (string, error) {
	if _, ok := f.m["an"]; ok {
		return "an", nil
	}
	return "", domain.ErrNotFound
}
func (f *fakeLinks) SwapTokens(_ context.Context, l domain.JiraLink, old []byte) (bool, error) {
	cur := f.m[l.UserID]
	if !bytes.Equal(cur.RefreshToken, old) {
		return false, nil
	}
	f.m[l.UserID] = l
	return true, nil
}

// fakeClient: access token "acc-<user>-<n>" là của tài khoản Jira "jira-<user>"; ghi lại ai làm gì.
type fakeClient struct {
	calls     []string
	email     *string // khác nil: email /myself trả về (giả tài khoản Atlassian khác)
	invites   []string
	status    map[string]domain.JiraStatus
	extraTs   []domain.JiraTransition // thêm vào workflow giả (vd Pending, Cancel)
	screens   []string
	workflows []string                // "<key> (<số trạng thái>) by <người gọi>"
	refreshN  int
	// đồng bộ ngược
	assignee string
	updated  time.Time
	changes  []domain.JiraChange
	comments []domain.JiraComment
	// project
	projects   []domain.JiraProject
	rejectKeys map[string]bool // key bị Jira từ chối khi tạo
	// báo cáo dữ liệu cá nhân
	reports []string // "<người gọi>: acc1,acc2"
	report  domain.JiraReportResult
	// vai trò project
	roles      []domain.JiraRole
	roleAdmins map[string]bool // tài khoản Jira quản trị được project (nil = ai cũng được)
	// notification scheme (tắt email Jira); ghi riêng để không lẫn vào calls
	schemeIDs []string
	silenced  []string // "<key>=<scheme> by <người gọi>"
	lastIssue domain.JiraNewIssue
	// màn issue
	details map[string]domain.JiraIssueDetail
	edits   []string
}

func (c *fakeClient) FindNotificationScheme(_ context.Context, a domain.JiraAuth, name string) (string, error) {
	if err := c.roleAdmin(a); err != nil {
		return "", err
	}
	if len(c.schemeIDs) > 0 {
		return c.schemeIDs[0], nil
	}
	return "", nil
}
func (c *fakeClient) CreateNotificationScheme(_ context.Context, a domain.JiraAuth, _, _ string) (string, error) {
	c.schemeIDs = append(c.schemeIDs, "10100")
	return "10100", nil
}
func (c *fakeClient) SetProjectNotificationScheme(_ context.Context, a domain.JiraAuth, key, id string) error {
	if err := c.roleAdmin(a); err != nil {
		return err
	}
	c.silenced = append(c.silenced, key+"="+id+" by "+who(a))
	return nil
}

func (c *fakeClient) roleAdmin(a domain.JiraAuth) error {
	if c.roleAdmins != nil && !c.roleAdmins[who(a)] {
		return domain.JiraRejected("You cannot edit the configuration of this project.")
	}
	return nil
}

func (c *fakeClient) ProjectRoles(_ context.Context, a domain.JiraAuth, _ string) ([]domain.JiraRole, error) {
	if err := c.roleAdmin(a); err != nil {
		return nil, err
	}
	out := []domain.JiraRole{}
	for _, r := range c.roles {
		r.Accounts = slices.Clone(r.Accounts)
		out = append(out, r)
	}
	return out, nil
}

func (c *fakeClient) AddRoleActor(_ context.Context, a domain.JiraAuth, _, roleID, account string) error {
	if err := c.roleAdmin(a); err != nil {
		return err
	}
	c.calls = append(c.calls, "add "+account+" to "+roleID+" by "+who(a))
	for i := range c.roles {
		if c.roles[i].ID == roleID {
			c.roles[i].Accounts = append(c.roles[i].Accounts, account)
		}
	}
	return nil
}

func (c *fakeClient) RemoveRoleActor(_ context.Context, a domain.JiraAuth, _, roleID, account string) error {
	if err := c.roleAdmin(a); err != nil {
		return err
	}
	c.calls = append(c.calls, "remove "+account+" from "+roleID+" by "+who(a))
	for i := range c.roles {
		if c.roles[i].ID == roleID {
			c.roles[i].Accounts = slices.DeleteFunc(c.roles[i].Accounts, func(x string) bool { return x == account })
		}
	}
	return nil
}

func (c *fakeClient) ReportAccounts(_ context.Context, token string, acc []domain.JiraAccountReport) (domain.JiraReportResult, error) {
	ids := []string{}
	for _, a := range acc {
		ids = append(ids, a.AccountID)
	}
	slices.Sort(ids)
	c.reports = append(c.reports, who(domain.JiraAuth{AccessToken: token})+": "+strings.Join(ids, ","))
	return c.report, nil
}

func (c *fakeClient) SiteURL() string { return "https://rs.atlassian.net" }
func (c *fakeClient) AuthorizeURL(state string) string {
	return "https://auth.example/authorize?state=" + url.QueryEscape(state)
}
func (c *fakeClient) Exchange(_ context.Context, code string) (domain.JiraTokens, error) {
	return domain.JiraTokens{Access: "acc-" + code + "-0", Refresh: "ref-" + code, ExpiresAt: time.Unix(2000, 0)}, nil
}
func (c *fakeClient) Refresh(_ context.Context, rt string) (domain.JiraTokens, error) {
	c.refreshN++
	u := strings.TrimPrefix(rt, "ref-")
	return domain.JiraTokens{Access: "acc-" + u + "-1", Refresh: rt, ExpiresAt: time.Unix(9000, 0)}, nil
}
func (c *fakeClient) CloudID(context.Context, string) (string, error) { return "cloud-1", nil }
func who(a domain.JiraAuth) string {
	parts := strings.Split(a.AccessToken, "-")
	return "jira-" + parts[1]
}
func (c *fakeClient) Myself(_ context.Context, a domain.JiraAuth) (domain.JiraUser, error) {
	if c.email != nil {
		return domain.JiraUser{AccountID: who(a), DisplayName: "Name " + who(a), Email: *c.email}, nil
	}
	return domain.JiraUser{AccountID: who(a), DisplayName: "Name " + who(a),
		Email: strings.TrimPrefix(who(a), "jira-") + "@x.io"}, nil
}
func (c *fakeClient) InviteUser(_ context.Context, a domain.JiraAuth, email string) error {
	c.invites = append(c.invites, email+" by "+who(a))
	return nil
}
func (c *fakeClient) Projects(context.Context, domain.JiraAuth) ([]domain.JiraProject, error) {
	if c.projects == nil {
		return []domain.JiraProject{{ID: "100", Key: "RS", Name: "ReqSentinel", LeadAccountID: "jira-an"}}, nil
	}
	return c.projects, nil
}
func (c *fakeClient) CreateProject(_ context.Context, a domain.JiraAuth, in domain.JiraNewProject) (domain.JiraProject, error) {
	if c.rejectKeys[in.Key] {
		return domain.JiraProject{}, domain.JiraRejected("projectKey: A project with that project key already exists.")
	}
	c.calls = append(c.calls, "create project "+in.Key+" "+in.Name+" lead="+in.LeadAccountID+" by "+who(a))
	p := domain.JiraProject{ID: "9" + in.Key, Key: in.Key, Name: in.Name, LeadAccountID: in.LeadAccountID}
	c.projects = append(c.projects, p)
	return p, nil
}
func (c *fakeClient) IssueTypes(context.Context, domain.JiraAuth, string) ([]domain.JiraIssueType, error) {
	return []domain.JiraIssueType{{ID: "1", Name: "Sub-task", Subtask: true}, {ID: "2", Name: "Task"}, {ID: "3", Name: "Bug"}}, nil
}
func (c *fakeClient) IssueDetail(_ context.Context, a domain.JiraAuth, key string) (domain.JiraIssueDetail, error) {
	if d, ok := c.details[key]; ok {
		return d, nil
	}
	return domain.JiraIssueDetail{}, domain.ErrJiraIssueNotFound
}
func (c *fakeClient) EditIssue(_ context.Context, a domain.JiraAuth, key string, fields map[string]any) error {
	raw, _ := json.Marshal(fields)
	c.edits = append(c.edits, key+" "+string(raw)+" by "+who(a))
	if d, ok := c.details[key]; ok { // Jira đổi theo để đọc lại thấy giá trị mới
		if v, ok := fields["summary"].(string); ok {
			d.Summary = v
		}
		c.details[key] = d
	}
	return nil
}
func (c *fakeClient) AddCommentADF(_ context.Context, a domain.JiraAuth, key string, body []byte) (string, error) {
	c.calls = append(c.calls, "comment-adf "+key+" by "+who(a))
	return "c9", nil
}
func (c *fakeClient) UpdateCommentADF(_ context.Context, a domain.JiraAuth, key, id string, body []byte) error {
	c.calls = append(c.calls, "comment-edit "+key+"/"+id+" by "+who(a))
	return nil
}
func (c *fakeClient) DeleteComment(_ context.Context, a domain.JiraAuth, key, id string) error {
	if id == "404" {
		return domain.ErrJiraIssueNotFound
	}
	c.calls = append(c.calls, "comment-delete "+key+"/"+id+" by "+who(a))
	return nil
}
func (c *fakeClient) ProjectIssues(_ context.Context, a domain.JiraAuth, projectKey string) ([]domain.JiraIssueItem, error) {
	out := []domain.JiraIssueItem{}
	for _, k := range slices.Sorted(maps.Keys(c.details)) {
		d := c.details[k]
		out = append(out, domain.JiraIssueItem{Key: k, Summary: d.Summary, Assignee: d.Assignee})
	}
	return out, nil
}
func (c *fakeClient) ChildIssues(_ context.Context, a domain.JiraAuth, parentKey string) ([]domain.JiraIssueItem, error) {
	out := []domain.JiraIssueItem{}
	for _, k := range slices.Sorted(maps.Keys(c.details)) {
		if d := c.details[k]; d.Parent != nil && d.Parent.Key == parentKey {
			out = append(out, domain.JiraIssueItem{Key: k, Summary: d.Summary, Status: d.Status, Assignee: d.Assignee, ParentKey: parentKey})
		}
	}
	return out, nil
}
func (c *fakeClient) Priorities(context.Context, domain.JiraAuth) ([]domain.JiraPriority, error) {
	return []domain.JiraPriority{{ID: "1", Name: "Highest"}, {ID: "3", Name: "Medium"}}, nil
}
func (c *fakeClient) CreateFields(_ context.Context, _ domain.JiraAuth, _, typeID string) (domain.JiraCreateFields, error) {
	if typeID == "1" { // Sub-task: không có ước lượng / ngày bắt đầu
		return domain.JiraCreateFields{Priority: true, DueDate: true}, nil
	}
	return domain.JiraCreateFields{Priority: true, DueDate: true, TimeTracking: true, StartDateField: "customfield_10015"}, nil
}
func (c *fakeClient) CreateIssue(_ context.Context, a domain.JiraAuth, in domain.JiraNewIssue) (string, error) {
	c.lastIssue = in
	c.calls = append(c.calls, "create "+in.ProjectKey+" type="+in.IssueTypeID+" assignee="+in.AssigneeID+" by "+who(a))
	c.status["RS-1"] = domain.JiraStatus{Name: "To Do", Category: "new"}
	return "RS-1", nil
}
func (c *fakeClient) Issue(_ context.Context, _ domain.JiraAuth, key string) (domain.JiraIssue, error) {
	st, ok := c.status[key]
	if !ok {
		return domain.JiraIssue{}, domain.ErrJiraIssueNotFound
	}
	return domain.JiraIssue{Key: key, Status: st}, nil
}
func (c *fakeClient) AddComment(_ context.Context, a domain.JiraAuth, key, text string) (string, error) {
	c.calls = append(c.calls, "comment "+key+" "+text+" by "+who(a))
	return "c-" + text, nil
}
func (c *fakeClient) SearchIssues(_ context.Context, a domain.JiraAuth, keys []string) ([]domain.JiraIssue, error) {
	c.calls = append(c.calls, "search by "+who(a))
	out := []domain.JiraIssue{}
	for _, k := range keys {
		if st, ok := c.status[k]; ok {
			out = append(out, domain.JiraIssue{Key: k, Status: st, AssigneeAccountID: c.assignee, Updated: c.updated})
		}
	}
	return out, nil
}
func (c *fakeClient) Changelog(context.Context, domain.JiraAuth, string) ([]domain.JiraChange, error) {
	return c.changes, nil
}
func (c *fakeClient) Comments(context.Context, domain.JiraAuth, string) ([]domain.JiraComment, error) {
	return c.comments, nil
}
func (c *fakeClient) EnsureWorkflow(_ context.Context, a domain.JiraAuth, key string, spec []domain.JiraStatusSpec) (bool, error) {
	c.workflows = append(c.workflows, key+" ("+strconv.Itoa(len(spec))+") by "+who(a))
	return true, nil
}
func (c *fakeClient) EnsureScreenField(_ context.Context, a domain.JiraAuth, key, field string) (bool, error) {
	c.screens = append(c.screens, key+" "+field+" by "+who(a))
	return true, nil
}
func (c *fakeClient) Transitions(context.Context, domain.JiraAuth, string) ([]domain.JiraTransition, error) {
	return append([]domain.JiraTransition{
		{ID: "11", To: domain.JiraStatus{Name: "To Do", Category: "new"}},
		{ID: "21", To: domain.JiraStatus{Name: "In Progress", Category: "indeterminate"}},
		{ID: "31", To: domain.JiraStatus{Name: "Done", Category: "done"}},
	}, c.extraTs...), nil
}
func (c *fakeClient) Transition(_ context.Context, a domain.JiraAuth, key, id string) error {
	c.calls = append(c.calls, "transition "+key+" "+id+" by "+who(a))
	if d, ok := c.details[key]; ok {
		ts, _ := c.Transitions(context.Background(), a, key)
		for _, t := range ts {
			if t.ID == id {
				d.Status = t.To
			}
		}
		c.details[key] = d
	}
	return nil
}
func (c *fakeClient) Assign(_ context.Context, a domain.JiraAuth, key, account string) error {
	c.calls = append(c.calls, "assign "+key+" to="+account+" by "+who(a))
	return nil
}

type fakeProjects struct {
	app.ProjectRepository
	p           domain.Project
	extraLinked map[string]bool // key project Jira đã gắn với project khác
}

func (f *fakeProjects) LinkedJiraProjects(context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	for k := range f.extraLinked {
		out[k] = true
	}
	if f.p.JiraProjectKey != nil {
		out[*f.p.JiraProjectKey] = true
	}
	return out, nil
}

func (f *fakeProjects) Get(context.Context, string) (domain.Project, error) { return f.p, nil }
func (f *fakeProjects) SetJiraAutoPush(_ context.Context, _ string, on bool) error {
	f.p.JiraAutoPush = on
	return nil
}
func (f *fakeProjects) ListJiraLinked(context.Context) ([]domain.Project, error) {
	if f.p.JiraProjectKey == nil {
		return nil, nil
	}
	return []domain.Project{f.p}, nil
}
func (f *fakeProjects) SetJiraProject(_ context.Context, _ string, key *string) error {
	f.p.JiraProjectKey = key
	return nil
}

type fakeMembers struct{ app.MemberRepository }

func (fakeMembers) Get(_ context.Context, pid, uid string) (*domain.Member, error) {
	role := map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectEditor, "chi": domain.ProjectViewer}[uid]
	if role == "" {
		return nil, nil
	}
	return &domain.Member{ProjectID: pid, UserID: uid, Role: role}, nil
}

type fakeIssues struct {
	app.IssueRepository
	iss        domain.Issue
	acts       []domain.IssueActivity
	commentIDs []string
}

func (f *fakeIssues) Get(context.Context, string, string) (domain.Issue, error) { return f.iss, nil }
func (f *fakeIssues) SetJiraKey(_ context.Context, _, _ string, key *string) error {
	f.iss.JiraIssueKey = key
	return nil
}
func (f *fakeIssues) FindByJiraKey(_ context.Context, key string) ([]domain.Issue, error) {
	if f.iss.JiraIssueKey != nil && *f.iss.JiraIssueKey == key {
		return []domain.Issue{f.iss}, nil
	}
	return nil, nil
}
func (f *fakeIssues) ListJiraLinked(context.Context) ([]domain.Issue, error) {
	return []domain.Issue{f.iss}, nil
}
func (f *fakeIssues) SetActivityJiraComment(_ context.Context, id, cid string) error {
	f.commentIDs = append(f.commentIDs, id+"="+cid)
	return nil
}
func (f *fakeIssues) JiraCommentIDs(context.Context, string) (map[string]bool, error) {
	return map[string]bool{"c-old": true}, nil
}
func (f *fakeIssues) UpdateJiraComment(_ context.Context, issueID, cid, body string) error {
	f.commentIDs = append(f.commentIDs, "edit "+issueID+"/"+cid+"="+body)
	return nil
}
func (f *fakeIssues) DeleteJiraComment(_ context.Context, issueID, cid string) error {
	f.commentIDs = append(f.commentIDs, "delete "+issueID+"/"+cid)
	return nil
}
func (f *fakeIssues) AddActivities(_ context.Context, a []domain.IssueActivity) error {
	f.acts = append(f.acts, a...)
	return nil
}

type noTx struct{}

func (noTx) WithinTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

type noAudit struct{}

func (noAudit) Record(context.Context, domain.AuditEntry) {}

type env struct {
	s      *Service
	links  *fakeLinks
	client *fakeClient
	issues *fakeIssues
	proj   *fakeProjects
	mem    *memberStore
	now    time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{links: &fakeLinks{m: map[string]domain.JiraLink{}, seen: map[string]bool{}, reported: map[string]time.Time{}}, client: &fakeClient{status: map[string]domain.JiraStatus{}},
		issues: &fakeIssues{iss: domain.Issue{ID: "i1", ProjectID: "p1", Type: domain.ConflictType("Action Conflict"),
			Explanation: "x", Status: domain.IssueTodo}},
		proj: &fakeProjects{p: domain.Project{ID: "p1", Name: "Demo"}}, now: time.Unix(1000, 0)}
	e.mem = &memberStore{links: e.links, roles: map[string]domain.ProjectRole{}}
	key, _ := base64.StdEncoding.DecodeString("MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=")
	n := 0
	s, err := New(Deps{Links: e.links, Client: e.client, TokenKey: key, Projects: e.proj, Members: e.mem, Issues: e.issues,
		Auth: app.Authorizer{Projects: e.proj, Members: fakeMembers{}}, Tx: noTx{}, Audit: noAudit{},
		Clock: func() time.Time { return e.now }, NewID: func() string { n++; return "id" }, WebURL: "http://web",
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	e.s = s
	return e
}

func actor(id string) domain.Actor { return domain.Actor{ID: id, Name: id, Email: id + "@x.io"} }

// connect: người dùng id đi hết luồng OAuth (code = id để fake client biết là ai).
func (e *env) connect(t *testing.T, id string) {
	t.Helper()
	u, state, err := e.s.Start(context.Background(), actor(id))
	if err != nil || !strings.Contains(u, url.QueryEscape(state)) {
		t.Fatalf("start: %v %q", err, u)
	}
	if _, err := e.s.Complete(context.Background(), actor(id), id, state, app.RequestMeta{}); err != nil {
		t.Fatalf("complete %s: %v", id, err)
	}
}

// ---------- tests ----------

func TestConnectStoresEncryptedTokensPerUser(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	l := e.links.m["an"]
	if l.AccountID != "jira-an" || l.CloudID != "cloud-1" {
		t.Fatalf("link = %+v", l)
	}
	if bytes.Contains(l.AccessToken, []byte("acc-an")) || bytes.Contains(l.RefreshToken, []byte("ref-an")) {
		t.Fatal("tokens must be stored encrypted")
	}
	c, _ := e.s.Status(context.Background(), actor("an"))
	if !c.Connected || c.DisplayName != "Name jira-an" {
		t.Fatalf("status = %+v", c)
	}
	if c, _ := e.s.Status(context.Background(), actor("binh")); c.Connected || !c.Configured {
		t.Fatalf("binh status = %+v", c)
	}
}

func TestStateIsBoundToUserAndExpires(t *testing.T) {
	e := newEnv(t)
	_, state, _ := e.s.Start(context.Background(), actor("an"))
	if _, err := e.s.Complete(context.Background(), actor("binh"), "binh", state, app.RequestMeta{}); err != domain.ErrJiraConnectInvalid {
		t.Fatalf("other user's state: err = %v", err)
	}
	e.now = e.now.Add(stateTTL + time.Second)
	if _, err := e.s.Complete(context.Background(), actor("an"), "an", state, app.RequestMeta{}); err != domain.ErrJiraConnectInvalid {
		t.Fatalf("expired state: err = %v", err)
	}
}

func TestSyncUsesEachActorsOwnAccount(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	e.connect(t, "binh")
	key := "RS-7"
	e.client.status[key] = domain.JiraStatus{Name: "To Do", Category: "new"}
	iss := e.issues.iss
	iss.JiraIssueKey = &key

	if r := e.s.SyncComment(context.Background(), actor("an"), iss, act("a1", "hello")); r.Status != domain.JiraSynced {
		t.Fatalf("an comment: %+v", r)
	}
	if r := e.s.SyncComment(context.Background(), actor("binh"), iss, act("a2", "hi")); r.Status != domain.JiraSynced {
		t.Fatalf("binh comment: %+v", r)
	}
	iss.Status = domain.IssueDone
	if r := e.s.SyncUpdate(context.Background(), actor("binh"), iss, true, false); r.Status != domain.JiraSynced {
		t.Fatalf("binh resolve: %+v", r)
	}
	want := []string{"comment RS-7 hello by jira-an", "comment RS-7 hi by jira-binh", "transition RS-7 31 by jira-binh"}
	if strings.Join(e.client.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %q", e.client.calls)
	}
}

func TestSyncSkipsWhenActorOrAssigneeNotConnected(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	key := "RS-7"
	iss := e.issues.iss
	iss.JiraIssueKey = &key

	r := e.s.SyncComment(context.Background(), actor("chi"), iss, act("a3", "x"))
	if r.Status != domain.JiraSkipped || r.Reason != "jira_not_connected" {
		t.Fatalf("not connected: %+v", r)
	}
	binh := "binh"
	iss.AssigneeID = &binh
	r = e.s.SyncUpdate(context.Background(), actor("an"), iss, false, true)
	if r.Status != domain.JiraSkipped || r.Reason != "jira_assignee_not_connected" {
		t.Fatalf("assignee not connected: %+v", r)
	}
	if len(e.client.calls) != 0 {
		t.Fatalf("no Jira call expected, got %q", e.client.calls)
	}
	// Chưa gắn Jira: không có gì để đồng bộ.
	iss.JiraIssueKey = nil
	if r := e.s.SyncComment(context.Background(), actor("an"), iss, act("a4", "x")); r != nil {
		t.Fatalf("unlinked issue: %+v", r)
	}
}

func TestExpiredTokenIsRefreshed(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	e.now = time.Unix(5000, 0) // sau ExpiresAt (2000)
	key := "RS-7"
	iss := e.issues.iss
	iss.JiraIssueKey = &key
	if r := e.s.SyncComment(context.Background(), actor("an"), iss, act("a4", "x")); r.Status != domain.JiraSynced {
		t.Fatalf("sync: %+v", r)
	}
	if e.client.refreshN != 1 || !e.links.m["an"].ExpiresAt.Equal(time.Unix(9000, 0)) {
		t.Fatalf("refresh not stored: n=%d link=%+v", e.client.refreshN, e.links.m["an"])
	}
}

func TestPushCreatesIssueAsActorAndAssignsConnectedAssignee(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	e.connect(t, "binh")
	ctx := context.Background()
	if _, err := e.s.Push(ctx, actor("binh"), "p1", "i1", "", nil, app.RequestMeta{}); err != domain.ErrJiraProjectNotSet {
		t.Fatalf("no project: err = %v", err)
	}
	if err := e.s.LinkProject(ctx, actor("binh"), "p1", "RS", app.RequestMeta{}); domain.KindOf(err) != domain.KindForbidden {
		t.Fatalf("editor must not link project: %v", err)
	}
	if err := e.s.LinkProject(ctx, actor("an"), "p1", "rs", app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	an := "an"
	e.issues.iss.AssigneeID = &an
	iss, err := e.s.Push(ctx, actor("binh"), "p1", "i1", "", nil, app.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	if iss.JiraIssueKey == nil || *iss.JiraIssueKey != "RS-1" {
		t.Fatalf("key = %v", iss.JiraIssueKey)
	}
	if got := e.client.calls[0]; got != "create RS type=3 assignee=jira-an by jira-binh" {
		t.Fatalf("create call = %q", got)
	}
	if len(e.issues.acts) != 1 || e.issues.acts[0].Kind != domain.ActivityJiraLinked {
		t.Fatalf("activity = %+v", e.issues.acts)
	}
	if _, err := e.s.Push(ctx, actor("binh"), "p1", "i1", "", nil, app.RequestMeta{}); err != domain.ErrJiraAlreadyLinked {
		t.Fatalf("second push: err = %v", err)
	}
	if _, err := e.s.Push(ctx, actor("chi"), "p1", "i1", "", nil, app.RequestMeta{}); domain.KindOf(err) != domain.KindForbidden {
		t.Fatalf("viewer push: err = %v", err)
	}
}

func TestDisabledWhenNotConfigured(t *testing.T) {
	s, err := New(Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Status(context.Background(), actor("an")); c.Configured {
		t.Fatal("should be unconfigured")
	}
	if _, _, err := s.Start(context.Background(), actor("an")); err != domain.ErrJiraNotConfigured {
		t.Fatalf("err = %v", err)
	}
	if r := s.SyncComment(context.Background(), actor("an"), domain.Issue{}, act("a5", "x")); r != nil {
		t.Fatal("no sync when disabled")
	}
}

func TestSummary(t *testing.T) {
	r, a := "Manager", "approve"
	got := Summary(domain.Issue{Type: "Action Conflict", Role: &r, Action: &a})
	if got != "[ReqSentinel] Action Conflict: Manager / approve" {
		t.Fatalf("summary = %q", got)
	}
}

func act(id, body string) domain.IssueActivity { return domain.IssueActivity{ID: id, Body: &body} }

type fakeApplier struct{ got []conflicts.ExternalChange }

func (f *fakeApplier) ApplyExternal(_ context.Context, _, _ string, ch conflicts.ExternalChange) error {
	f.got = append(f.got, ch)
	return nil
}

func TestCommentStoresJiraCommentID(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	key := "RS-7"
	iss := e.issues.iss
	iss.JiraIssueKey = &key
	e.s.SyncComment(context.Background(), actor("an"), iss, act("a1", "hello"))
	if len(e.issues.commentIDs) != 1 || e.issues.commentIDs[0] != "a1=c-hello" {
		t.Fatalf("comment ids = %v", e.issues.commentIDs)
	}
}

func TestPullMapsJiraChangesToAuthors(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	e.connect(t, "binh")
	ap := &fakeApplier{}
	e.s.SetApplier(ap)
	key := "RS-7"
	linked := time.Unix(1000, 0)
	e.issues.iss.JiraIssueKey, e.issues.iss.JiraLinkedAt = &key, &linked
	e.client.status[key] = domain.JiraStatus{Name: "Done", Category: "done"}
	e.client.assignee = "jira-binh"
	e.client.updated = time.Unix(3000, 0)
	e.client.changes = []domain.JiraChange{
		{AuthorAccountID: "jira-an", AuthorName: "An J", Field: "status"},
		{AuthorAccountID: "jira-binh", AuthorName: "Binh J", Field: "status"}, // mới nhất thắng
		{AuthorAccountID: "jira-stranger", AuthorName: "Stranger", Field: "assignee"},
	}
	e.client.comments = []domain.JiraComment{
		{ID: "c-old", Body: "đã có", Created: time.Unix(2000, 0)},           // đã có ở ReqSentinel
		{ID: "c-before", Body: "trước lúc gắn", Created: time.Unix(500, 0)}, // trước lúc gắn
		{ID: "c-new", AuthorAccountID: "jira-stranger", AuthorName: "Stranger", Body: "từ Jira", Created: time.Unix(2500, 0)},
	}
	if err := e.s.PullAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(ap.got) != 1 {
		t.Fatalf("applied = %d", len(ap.got))
	}
	ch := ap.got[0]
	if ch.Status == nil || *ch.Status != domain.IssueDone || ch.StatusBy.UserID == nil || *ch.StatusBy.UserID != "binh" {
		t.Fatalf("status change = %+v by %+v", ch.Status, ch.StatusBy)
	}
	if !ch.AssigneeSet || ch.AssigneeID == nil || *ch.AssigneeID != "binh" || ch.AssigneeBy.UserID != nil || ch.AssigneeBy.Name != "Stranger" {
		t.Fatalf("assignee change = %+v", ch)
	}
	if len(ch.Comments) != 1 || ch.Comments[0].JiraCommentID != "c-new" || ch.Comments[0].Author.UserID != nil {
		t.Fatalf("comments = %+v", ch.Comments)
	}
	if !ch.JiraUpdatedAt.Equal(time.Unix(3000, 0)) {
		t.Fatalf("updated = %v", ch.JiraUpdatedAt)
	}
	// Jira không có gì mới hơn lần trước: bỏ qua
	up := time.Unix(3000, 0)
	e.issues.iss.JiraUpdatedAt = &up
	ap.got = nil
	_ = e.s.PullAll(context.Background())
	if len(ap.got) != 0 {
		t.Fatalf("should skip unchanged issue, got %+v", ap.got)
	}
}
