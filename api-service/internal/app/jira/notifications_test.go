package jira

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/app/conflicts"
	"reqsentinel/api/internal/domain"
)

// Project Jira tạo từ ReqSentinel được gán ngay scheme rỗng (Jira không gửi email); scheme chỉ tạo một lần.
func TestCreatedJiraProjectsGetSilentScheme(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	ctx := context.Background()
	for _, name := range []string{"Quản lý thư viện", "Hospital"} {
		if key, _ := e.s.CreateJiraProject(ctx, actor("an"), domain.Project{ID: "p1", Name: name}, app.RequestMeta{}); key == "" {
			t.Fatalf("create %q failed", name)
		}
	}
	if !slices.Equal(e.client.silenced, []string{"QLTV=10100 by jira-an", "HOSPITAL=10100 by jira-an"}) {
		t.Fatalf("silenced = %v", e.client.silenced)
	}
	if len(e.client.schemeIDs) != 1 {
		t.Fatalf("scheme must be created once: %v", e.client.schemeIDs)
	}
}

// Project gắn từ trước được tắt email ở lần đồng bộ thành viên; lỗi (không phải quản trị Jira) thì thử lại sau 1 giờ,
// đã gán xong thì không gọi lại.
func TestPullSilencesLinkedProjectsOnceAndRetriesLater(t *testing.T) {
	e := memberEnv(t, "an")
	e.client.schemeIDs = []string{"10200"}  // site đã có scheme từ lần chạy trước
	e.client.roleAdmins = map[string]bool{} // an chưa là quản trị Jira
	ctx := context.Background()
	pull := func() {
		t.Helper()
		if err := e.s.PullAll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	pull()
	if len(e.client.silenced) != 0 {
		t.Fatalf("must fail without admin: %v", e.client.silenced)
	}
	e.client.roleAdmins = nil // an được cấp quyền quản trị
	pull()
	if len(e.client.silenced) != 0 {
		t.Fatalf("must wait before retrying: %v", e.client.silenced)
	}
	e.now = e.now.Add(silenceRetry + time.Second)
	pull()
	pull()
	if !slices.Equal(e.client.silenced, []string{"RS=10200 by jira-an"}) {
		t.Fatalf("silenced = %v", e.client.silenced)
	}
	if len(e.client.schemeIDs) != 1 {
		t.Fatalf("existing scheme must be reused: %v", e.client.schemeIDs)
	}
}

// Hộp thoại "Đẩy lên Jira": loại issue, độ ưu tiên, người nhận (chỉ người xử lý được conflict và đã kết nối Jira).
func TestIssueFormAndPushWithFields(t *testing.T) {
	e := memberEnv(t, "an", "binh", "chi")
	e.mem.roles = map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectEditor,
		"chi": domain.ProjectViewer, "dung": domain.ProjectEditor} // dung chưa kết nối Jira
	ctx := context.Background()
	binh := "binh"
	e.issues.iss.AssigneeID = &binh
	f, err := e.s.IssueForm(ctx, actor("binh"), "p1", "i1")
	if err != nil {
		t.Fatal(err)
	}
	if f.ProjectKey != "RS" || f.IssueTypeID != "3" || f.AssigneeID != "binh" || len(f.Priorities) != 2 || f.Summary == "" {
		t.Fatalf("form = %+v", f)
	}
	names := []string{}
	for _, a := range f.Assignees {
		names = append(names, a.UserID)
	}
	if !slices.Equal(names, []string{"an", "binh"}) {
		t.Fatalf("assignees = %v", names)
	}
	if _, err := e.s.IssueForm(ctx, actor("chi"), "p1", "i1"); domain.KindOf(err) != domain.KindForbidden {
		t.Fatalf("viewer form: %v", err)
	}

	bad := []domain.JiraIssueInput{
		{IssueTypeID: "1"},      // subtask thiếu issue cha
		{IssueTypeID: "99"},     // loại không có trong project
		{AssigneeID: "chi"},     // viewer không nhận conflict
		{AssigneeID: "dung"},    // chưa kết nối Jira
		{DueDate: "2027-13-01"}, // ngày sai
		{StartDate: "2027-02-01", DueDate: "2027-01-01"},
		{Estimate: "hai giờ"},
	}
	for _, in := range bad {
		if _, err := e.s.Push(ctx, actor("binh"), "p1", "i1", "", &in, app.RequestMeta{}); domain.KindOf(err) != domain.KindValidation {
			t.Fatalf("%+v: err = %v", in, err)
		}
	}
	as := &fakeAssigner{}
	e.s.assigner = as
	in := domain.JiraIssueInput{IssueTypeID: "2", Summary: " Sửa quyền PM ", Description: "mô tả", PriorityID: "1",
		AssigneeID: "an", StartDate: "2027-01-02", DueDate: "2027-01-05", Estimate: "1D  4h"}
	if _, err := e.s.Push(ctx, actor("binh"), "p1", "i1", "", &in, app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	// Người nhận chọn trong hộp thoại (an) khác người đang xử lý (binh): conflict được giao luôn, đứng tên người bấm,
	// lúc conflict chưa gắn key (không làm lại trên Jira).
	if !slices.Equal(as.got, []string{"binh assigns an (linked=false)"}) {
		t.Fatalf("assign = %v", as.got)
	}
	got := e.client.lastIssue
	want := domain.JiraNewIssue{ProjectKey: "RS", IssueTypeID: "2", Summary: "Sửa quyền PM", Description: "mô tả",
		AssigneeID: "jira-an", Labels: []string{"reqsentinel"}, PriorityID: "1", DueDate: "2027-01-05",
		StartDate: "2027-01-02", StartDateField: "customfield_10015", Estimate: "1d 4h"}
	if got.Summary != want.Summary || got.IssueTypeID != want.IssueTypeID || got.AssigneeID != want.AssigneeID ||
		got.PriorityID != want.PriorityID || got.DueDate != want.DueDate || got.StartDate != want.StartDate ||
		got.StartDateField != want.StartDateField || got.Estimate != want.Estimate || got.Description != want.Description {
		t.Fatalf("created = %+v", got)
	}
}

// Subtask tạo dưới issue Jira của conflict; trường không có trên màn hình tạo subtask (ước lượng) bị bỏ qua.
func TestCreateSubtask(t *testing.T) {
	e := memberEnv(t, "an", "binh")
	e.mem.roles = map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectEditor}
	ctx := context.Background()
	in := domain.JiraIssueInput{Summary: "Cập nhật bảng phân quyền", Estimate: "2h", DueDate: "2027-01-05", AssigneeID: "binh"}
	if _, err := e.s.CreateSubtask(ctx, actor("an"), "p1", "i1", in, app.RequestMeta{}); err != domain.ErrJiraNotLinked {
		t.Fatalf("unlinked: %v", err)
	}
	key := "RS-7"
	e.issues.iss.JiraIssueKey = &key
	if _, err := e.s.CreateSubtask(ctx, actor("an"), "p1", "i1", domain.JiraIssueInput{}, app.RequestMeta{}); domain.KindOf(err) != domain.KindValidation {
		t.Fatalf("empty summary: %v", err)
	}
	ref, err := e.s.CreateSubtask(ctx, actor("an"), "p1", "i1", in, app.RequestMeta{})
	if err != nil {
		t.Fatal(err)
	}
	got := e.client.lastIssue
	if ref.Key != "RS-1" || got.ParentKey != "RS-7" || got.IssueTypeID != "1" || got.ProjectKey != "RS" ||
		got.Estimate != "" || got.DueDate != "2027-01-05" || got.AssigneeID != "jira-binh" {
		t.Fatalf("ref=%+v created=%+v", ref, got)
	}
}

type fakeAssigner struct {
	e   *env
	got []string
}

func (f *fakeAssigner) Update(_ context.Context, a domain.Actor, _, _ string, in conflicts.UpdateInput,
	_ app.RequestMeta) (domain.Issue, *domain.JiraSync, error) {
	to := "nobody"
	if in.AssigneeID != nil {
		to = *in.AssigneeID
	}
	f.got = append(f.got, fmt.Sprintf("%s assigns %s (linked=%v)", a.ID, to, f.e != nil && f.e.issues.iss.JiraIssueKey != nil))
	return domain.Issue{}, nil, nil
}

// Chọn "Chưa giao" trong hộp thoại: issue Jira không gán ai và conflict cũng bỏ giao (không giữ người cũ).
func TestPushDialogUnassigned(t *testing.T) {
	e := memberEnv(t, "an", "binh")
	e.mem.roles = map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectEditor}
	binh := "binh"
	e.issues.iss.AssigneeID = &binh
	as := &fakeAssigner{e: e}
	e.s.assigner = as
	in := domain.JiraIssueInput{Summary: "x"}
	if _, err := e.s.Push(context.Background(), actor("an"), "p1", "i1", "", &in, app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if e.client.lastIssue.AssigneeID != "" || !slices.Equal(as.got, []string{"an assigns nobody (linked=false)"}) {
		t.Fatalf("jira assignee=%q assign=%v", e.client.lastIssue.AssigneeID, as.got)
	}
	// Không có hộp thoại (tự đẩy / nút cũ): giữ người đang xử lý, không giao lại.
	e.issues.iss.JiraIssueKey = nil
	as.got = nil
	if _, err := e.s.Push(context.Background(), actor("an"), "p1", "i1", "", nil, app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if e.client.lastIssue.AssigneeID != "jira-binh" || len(as.got) != 0 {
		t.Fatalf("jira assignee=%q assign=%v", e.client.lastIssue.AssigneeID, as.got)
	}
}
