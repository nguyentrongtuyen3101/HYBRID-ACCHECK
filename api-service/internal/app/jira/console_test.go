package jira

import (
	"context"
	"slices"
	"strings"
	"testing"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

type consoleUsers struct{ app.UserRepository }

func (consoleUsers) GetByID(_ context.Context, id string) (domain.User, error) {
	u := domain.User{ID: id, Email: id + "@x.io", Status: domain.UserActive, Profile: domain.Profile{FullName: "RS " + id}}
	switch id {
	case "adm": // quản trị viên hệ thống, không là thành viên project
		u.Role = domain.SystemRoleAdmin
	case "off": // tài khoản đã khoá
		u.Status = domain.UserDisabled
	}
	return u, nil
}

type fakeEvents struct{ got []domain.Event }

func (f *fakeEvents) Publish(_ context.Context, ev ...domain.Event) error {
	f.got = append(f.got, ev...)
	return nil
}

// consoleEnv: project p1 gắn Jira "RS"; an owner, binh editor, chi viewer (đều đã kết nối Jira).
// Jira có RS-7 (gắn conflict i1) và RS-8 (task riêng, do binh tạo, giao cho binh).
func consoleEnv(t *testing.T) (*env, *fakeEvents) {
	e := memberEnv(t, "an", "binh", "chi")
	e.mem.roles = map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectEditor, "chi": domain.ProjectViewer}
	ev := &fakeEvents{}
	e.s.d.Users, e.s.d.Events = consoleUsers{}, ev
	k7 := "RS-7"
	e.issues.iss.JiraIssueKey = &k7
	e.client.status["RS-7"] = domain.JiraStatus{Name: "To Do", Category: "new"}
	e.client.details = map[string]domain.JiraIssueDetail{
		"RS-7": {Key: "RS-7", Summary: "Xung đột", Assignee: &domain.JiraPerson{AccountID: "jira-an", Name: "Req Sentinel"}},
		"RS-8": {Key: "RS-8", Summary: "Viết tài liệu", StartDateField: "customfield_10015",
			Assignee: &domain.JiraPerson{AccountID: "jira-binh", Name: "B on Jira"},
			Reporter: &domain.JiraPerson{AccountID: "jira-binh", Name: "B on Jira"},
			Editable: domain.JiraEditable{Summary: true, Assignee: true, StartDate: true}},
	}
	e.s.SetApplier(&fakeApplier{})
	return e, ev
}

func TestConsoleListAndDetailShowReqSentinelNames(t *testing.T) {
	e, _ := consoleEnv(t)
	ctx := context.Background()
	items, err := e.s.ListIssues(ctx, actor("chi"), "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ConflictID != "i1" || items[1].ConflictID != "" || items[0].URL == "" {
		t.Fatalf("items = %+v", items)
	}
	// Tài khoản Jira tên "Req Sentinel" là của an: hiện kèm tên trên ReqSentinel để khỏi nhầm.
	if a := items[0].Assignee; a == nil || a.UserID != "an" || a.UserName != "RS an" || a.Name != "Req Sentinel" {
		t.Fatalf("assignee = %+v", a)
	}
	d, err := e.s.IssueDetail(ctx, actor("chi"), "p1", "rs-8")
	if err != nil {
		t.Fatal(err)
	}
	if d.Editable.Summary || d.Editable.Assignee {
		t.Fatal("viewer must only view")
	}
	if d, _ = e.s.IssueDetail(ctx, actor("binh"), "p1", "RS-8"); !d.Editable.Summary || d.Reporter.UserName != "RS binh" {
		t.Fatalf("editor detail = %+v", d)
	}
	if _, err := e.s.IssueDetail(ctx, actor("binh"), "p1", "HR-1"); err != domain.ErrJiraIssueNotFound {
		t.Fatalf("other project's issue: %v", err)
	}
}

func TestConsoleEdit(t *testing.T) {
	e, ev := consoleEnv(t)
	ctx := context.Background()
	sum, start, est, empty := "Viết tài liệu v2", "2027-02-01", "", ""
	if _, err := e.s.EditIssue(ctx, actor("chi"), "p1", "RS-8", domain.JiraIssueEdit{Summary: &sum}, app.RequestMeta{}); domain.KindOf(err) != domain.KindForbidden {
		t.Fatalf("viewer edit: %v", err)
	}
	if _, err := e.s.EditIssue(ctx, actor("binh"), "p1", "RS-8", domain.JiraIssueEdit{Estimate: &est}, app.RequestMeta{}); domain.KindOf(err) != domain.KindValidation {
		t.Fatalf("clear estimate: %v", err)
	}
	if _, err := e.s.EditIssue(ctx, actor("binh"), "p1", "RS-8", domain.JiraIssueEdit{Summary: &empty}, app.RequestMeta{}); domain.KindOf(err) != domain.KindValidation {
		t.Fatalf("empty summary: %v", err)
	}
	an := "an"
	if _, err := e.s.EditIssue(ctx, actor("binh"), "p1", "RS-8", domain.JiraIssueEdit{Summary: &sum, StartDate: &start,
		AssigneeID: &an, Description: []byte(`{"type":"doc","version":1,"content":[]}`)}, app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(e.client.edits) != 1 || !strings.Contains(e.client.edits[0], `"customfield_10015":"2027-02-01"`) ||
		!strings.Contains(e.client.edits[0], `"summary":"Viết tài liệu v2"`) || !strings.Contains(e.client.edits[0], `"description":{"type":"doc"`) {
		t.Fatalf("edits = %v", e.client.edits)
	}
	if !slices.Contains(e.client.calls, "assign RS-8 to=jira-an by jira-binh") {
		t.Fatalf("calls = %v", e.client.calls)
	}
	// Task riêng được giao qua ReqSentinel: an nhận thông báo + email, link về webapp.
	if len(ev.got) != 1 || ev.got[0].Type != domain.EventJiraTaskAssigned || !slices.Equal(ev.got[0].Recipients, []string{"an"}) ||
		ev.got[0].Data["task_url"] != "http://web/projects/p1?tab=conflicts&view=tasks&task=RS-8" || ev.got[0].Actor.Name != "RS binh" {
		t.Fatalf("events = %+v", ev.got)
	}
	// Issue gắn conflict: không tự gửi thông báo task, mà kéo về ngay để conflict đổi theo.
	ev.got = nil
	e.client.calls = nil
	binh := "binh"
	if _, err := e.s.EditIssue(ctx, actor("an"), "p1", "RS-7", domain.JiraIssueEdit{AssigneeID: &binh}, app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(ev.got) != 0 || !slices.Contains(e.client.calls, "search by jira-an") {
		t.Fatalf("linked: events=%v calls=%v", ev.got, e.client.calls)
	}
	// Jira và ReqSentinel lệch nhau từ trước (ReqSentinel đã ghi binh, Jira vẫn ghi an): gán lại binh trên Jira thì
	// đồng bộ không thấy gì đổi, nên vẫn phải báo cho binh.
	ev.got = nil
	e.issues.iss.AssigneeID = &binh
	if _, err := e.s.EditIssue(ctx, actor("an"), "p1", "RS-7", domain.JiraIssueEdit{AssigneeID: &binh}, app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(ev.got) != 1 || ev.got[0].Type != domain.EventJiraTaskAssigned || !slices.Equal(ev.got[0].Recipients, []string{"binh"}) {
		t.Fatalf("already assigned in ReqSentinel: events = %+v", ev.got)
	}
}

func TestConsoleCommentsAndTask(t *testing.T) {
	e, ev := consoleEnv(t)
	ctx := context.Background()
	body := []byte(`{"type":"doc","version":1,"content":[{"type":"paragraph","content":[{"type":"text","text":"Xong ","marks":[{"type":"strong"}]},{"type":"text","text":"rồi"}]}]}`)
	if err := e.s.AddIssueComment(ctx, actor("chi"), "p1", "RS-8", []byte(`{"type":"doc","version":1,"content":[{"type":"paragraph","content":[]}]}`), app.RequestMeta{}); domain.KindOf(err) != domain.KindValidation {
		t.Fatalf("empty comment: %v", err)
	}
	if err := e.s.AddIssueComment(ctx, actor("chi"), "p1", "RS-8", []byte(`{"type":"para"}`), app.RequestMeta{}); domain.KindOf(err) != domain.KindValidation {
		t.Fatalf("bad adf: %v", err)
	}
	if err := e.s.AddIssueComment(ctx, actor("chi"), "p1", "RS-8", body, app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(ev.got) != 1 || ev.got[0].Type != domain.EventJiraTaskCommented || !slices.Equal(ev.got[0].Recipients, []string{"binh"}) ||
		ev.got[0].Data["comment"] != "Xong rồi" {
		t.Fatalf("events = %+v", ev.got)
	}
	ev.got = nil
	if _, err := e.s.CreateTask(ctx, actor("an"), "p1", domain.JiraIssueInput{Summary: "Task", IssueTypeID: "1", ParentKey: "HR-2"}, app.RequestMeta{}); domain.KindOf(err) != domain.KindValidation {
		t.Fatalf("parent in other project: %v", err)
	}
	ref, err := e.s.CreateTask(ctx, actor("an"), "p1", domain.JiraIssueInput{Summary: "Task mới", AssigneeID: "binh",
		DescriptionADF: body}, app.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	if ref.Key == "" || string(e.client.lastIssue.DescriptionADF) != string(body) || e.client.lastIssue.AssigneeID != "jira-binh" ||
		len(ev.got) != 1 || ev.got[0].Type != domain.EventJiraTaskAssigned {
		t.Fatalf("ref=%+v issue=%+v events=%v", ref, e.client.lastIssue, ev.got)
	}
}

// Như Jira: sửa hay chuyển trạng thái task thì người liên quan (người nhận, người tạo) được báo, trừ người làm.
func TestConsoleUpdateNotifiesInvolved(t *testing.T) {
	e, ev := consoleEnv(t)
	ctx := context.Background()
	sum := "Viết tài liệu (bản cuối)"
	if _, err := e.s.EditIssue(ctx, actor("an"), "p1", "RS-8", domain.JiraIssueEdit{Summary: &sum}, app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(ev.got) != 1 || ev.got[0].Type != domain.EventJiraTaskUpdated || !slices.Equal(ev.got[0].Recipients, []string{"binh"}) {
		t.Fatalf("edit events = %+v", ev.got)
	}
	changes, _ := ev.got[0].Data["changes"].([]any)
	if len(changes) != 1 || changes[0].(map[string]any)["field"] != "summary" || changes[0].(map[string]any)["to"] != sum {
		t.Fatalf("changes = %+v", changes)
	}
	// Chuyển trạng thái task riêng
	ev.got = nil
	if _, err := e.s.TransitionIssue(ctx, actor("an"), "p1", "RS-8", "31", app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(ev.got) != 1 || ev.got[0].Type != domain.EventJiraTaskUpdated || !slices.Equal(ev.got[0].Recipients, []string{"binh"}) {
		t.Fatalf("transition events = %+v", ev.got)
	}
	c := ev.got[0].Data["changes"].([]any)[0].(map[string]any)
	if c["field"] != "status" || c["to"] != "Done" {
		t.Fatalf("status change = %+v", c)
	}
	// Người làm chính là người liên quan duy nhất: không báo ai
	ev.got = nil
	sum2 := "Viết tài liệu v3"
	if _, err := e.s.EditIssue(ctx, actor("binh"), "p1", "RS-8", domain.JiraIssueEdit{Summary: &sum2}, app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(ev.got) != 0 {
		t.Fatalf("self edit events = %+v", ev.got)
	}
}

// Task cha trả kèm subtask đủ người nhận để sửa ngay trên dòng như danh sách.
func TestConsoleDetailIncludesSubtaskItems(t *testing.T) {
	e, _ := consoleEnv(t)
	ctx := context.Background()
	parent := e.client.details["RS-8"]
	parent.Subtasks = []domain.JiraIssueRef{{Key: "RS-9", Summary: "Viết mục lục"}}
	e.client.details["RS-8"] = parent
	e.client.details["RS-9"] = domain.JiraIssueDetail{Key: "RS-9", Summary: "Viết mục lục", Subtask: true,
		Parent: &domain.JiraIssueRef{Key: "RS-8"}, Status: domain.JiraStatus{Name: "To Do", Category: "new"},
		Assignee: &domain.JiraPerson{AccountID: "jira-binh", Name: "B on Jira"}}
	d, err := e.s.IssueDetail(ctx, actor("an"), "p1", "RS-8")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Children) != 1 || d.Children[0].Key != "RS-9" || d.Children[0].Assignee == nil ||
		d.Children[0].Assignee.UserName != "RS binh" || d.Children[0].URL == "" {
		t.Fatalf("children = %+v", d.Children)
	}
}
