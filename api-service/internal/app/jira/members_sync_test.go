package jira

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// memberStore: thành viên project p1 (user id → vai trò); người tạo project là "an".
type memberStore struct {
	app.MemberRepository
	links *fakeLinks
	roles map[string]domain.ProjectRole
}

func (m *memberStore) List(context.Context, string) ([]domain.Member, error) {
	out := []domain.Member{}
	for _, uid := range slices.Sorted(maps.Keys(m.roles)) {
		_, connected := m.links.m[uid]
		out = append(out, domain.Member{ProjectID: "p1", UserID: uid, FullName: "Name " + uid, Role: m.roles[uid],
			JiraConnected: connected})
	}
	return out, nil
}

func (m *memberStore) Get(_ context.Context, _, uid string) (*domain.Member, error) {
	r, ok := m.roles[uid]
	if !ok {
		return nil, nil
	}
	_, connected := m.links.m[uid]
	return &domain.Member{ProjectID: "p1", UserID: uid, FullName: "Name " + uid, Role: r, JiraConnected: connected}, nil
}

// ApplyJiraMembership: như projects.Service, rút gọn: người tạo "an" luôn là owner.
func (m *memberStore) ApplyJiraMembership(_ context.Context, _, uid string, role *domain.ProjectRole) error {
	if uid == "an" && (role == nil || *role != domain.ProjectOwner) {
		return domain.ErrProjectCreatorProtected
	}
	if role == nil {
		delete(m.roles, uid)
	} else {
		m.roles[uid] = *role
	}
	return nil
}

func ptr[T any](v T) *T { return &v }

// memberEnv: project p1 gắn Jira "RS", người tạo "an"; Jira có Administrators / Member / Viewer.
func memberEnv(t *testing.T, users ...string) *env {
	t.Helper()
	e := newEnv(t)
	e.proj.p.OwnerID, e.proj.p.JiraProjectKey = ptr("an"), ptr("RS")
	e.client.roles = []domain.JiraRole{
		{ID: "10002", Name: "Administrators", Accounts: []string{"jira-an"}},
		{ID: "10000", Name: "Member"},
		{ID: "10001", Name: "Viewer"},
		{ID: "10003", Name: "atlassian-addons-project-access", Accounts: []string{"addon-bot"}},
	}
	e.client.projects = []domain.JiraProject{} // không có project mới để nhập
	for _, u := range users {
		e.connect(t, u)
	}
	e.s.SetMemberApplier(e.mem)
	return e
}

func (e *env) roleOf(account string) string {
	for _, r := range newRoleMap(e.client.roles).roles {
		if slices.Contains(r.Accounts, account) {
			return r.Name
		}
	}
	return ""
}

func (e *env) takeCalls() string {
	out := strings.Join(e.client.calls, "; ")
	e.client.calls = nil
	return out
}

func TestSyncMemberUsesActorAccountAndKeepsSnapshot(t *testing.T) {
	e := memberEnv(t, "an", "binh")
	ctx := context.Background()

	res := e.s.SyncMember(ctx, "an", e.proj.p, "binh", ptr(domain.ProjectEditor))
	if res.Status != domain.JiraSynced || e.takeCalls() != "add jira-binh to 10000 by jira-an" {
		t.Fatalf("editor: %+v %v", res, e.client.calls)
	}
	if e.links.snap["p1/jira-binh"] != "10000" {
		t.Fatalf("snapshot %v", e.links.snap)
	}
	e.s.SyncMember(ctx, "an", e.proj.p, "binh", ptr(domain.ProjectViewer))
	if got := e.takeCalls(); got != "add jira-binh to 10001 by jira-an; remove jira-binh from 10000 by jira-an" {
		t.Fatalf("viewer: %s", got)
	}
	e.s.SyncMember(ctx, "an", e.proj.p, "binh", nil)
	if got := e.takeCalls(); got != "remove jira-binh from 10001 by jira-an" || len(e.links.snap) != 0 {
		t.Fatalf("remove: %s %v", got, e.links.snap)
	}

	if res := e.s.SyncMember(ctx, "an", e.proj.p, "chi", ptr(domain.ProjectViewer)); res.Status != domain.JiraSkipped ||
		res.Reason != "jira_member_not_connected" {
		t.Fatalf("not connected: %+v", res)
	}
	// Người thao tác không có quyền quản trị project Jira: báo lỗi, không đổi snapshot.
	e.client.roleAdmins = map[string]bool{"jira-an": true}
	if res := e.s.SyncMember(ctx, "binh", e.proj.p, "binh", nil); res.Status != domain.JiraFailed {
		t.Fatalf("no admin: %+v", res)
	}
	unlinked := e.proj.p
	unlinked.JiraProjectKey = nil
	if res := e.s.SyncMember(ctx, "an", unlinked, "binh", nil); res != nil {
		t.Fatalf("unlinked project: %+v", res)
	}
}

func TestPullMembersThreeWayMerge(t *testing.T) {
	e := memberEnv(t, "an", "binh", "chi")
	e.client.roleAdmins = map[string]bool{"jira-an": true} // chỉ người tạo quản trị project Jira
	e.mem.roles = map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectEditor}
	ctx := context.Background()
	pull := func() {
		t.Helper()
		if err := e.s.PullAll(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Lần đầu: binh có trên ReqSentinel, chưa có trên Jira → thêm vào Member bằng tài khoản owner.
	pull()
	if got := e.takeCalls(); got != "add jira-binh to 10000 by jira-an" {
		t.Fatalf("first pull: %s", got)
	}
	pull()
	if got := e.takeCalls(); got != "" {
		t.Fatalf("second pull must be quiet: %s", got)
	}

	// Trên Jira thêm chi vào Viewer → chi vào project ReqSentinel với vai trò viewer.
	e.client.roles[2].Accounts = append(e.client.roles[2].Accounts, "jira-chi")
	pull()
	if e.mem.roles["chi"] != domain.ProjectViewer || e.takeCalls() != "" {
		t.Fatalf("jira add: %v %v", e.mem.roles, e.client.calls)
	}

	// Trên Jira nâng chi lên Administrators (vẫn còn ở Viewer) → owner trên ReqSentinel.
	e.client.roles[0].Accounts = append(e.client.roles[0].Accounts, "jira-chi")
	pull()
	if e.mem.roles["chi"] != domain.ProjectOwner {
		t.Fatalf("jira promote: %v", e.mem.roles)
	}

	// Trên Jira gỡ binh khỏi Member → binh rời project ReqSentinel.
	e.client.roles[1].Accounts = nil
	pull()
	if _, ok := e.mem.roles["binh"]; ok {
		t.Fatalf("jira remove: %v", e.mem.roles)
	}

	// Trên Jira gỡ người tạo project khỏi Administrators → ReqSentinel không cho, Jira được trả lại như cũ.
	e.client.roles[0].Accounts = []string{"jira-chi"}
	pull()
	if e.mem.roles["an"] != domain.ProjectOwner || e.roleOf("jira-an") != "Administrators" {
		t.Fatalf("creator restore: %v %v", e.mem.roles, e.client.roles)
	}
	e.takeCalls()

	// Trên ReqSentinel hạ chi xuống editor mà lần đẩy ngay bị lỗi → worker đẩy lại: vào Member, gỡ Admin/Viewer.
	e.mem.roles["chi"] = domain.ProjectEditor
	pull()
	if got := e.takeCalls(); got != "add jira-chi to 10000 by jira-an; remove jira-chi from 10002 by jira-an; "+
		"remove jira-chi from 10001 by jira-an" {
		t.Fatalf("rs change: %s", got)
	}
	// Vai trò khác (addon) và tài khoản chưa kết nối không bị đụng tới.
	if !slices.Contains(e.client.roles[3].Accounts, "addon-bot") {
		t.Fatal("addon role touched")
	}
	pull()
	if got := e.takeCalls(); got != "" {
		t.Fatalf("must converge: %s", got)
	}
}

func TestPullMembersViewerFallsBackToEditorRole(t *testing.T) {
	e := memberEnv(t, "an", "binh")
	e.client.roles = []domain.JiraRole{
		{ID: "10002", Name: "Administrators", Accounts: []string{"jira-an"}},
		{ID: "10000", Name: "Developers"},
	}
	e.mem.roles = map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectViewer}
	ctx := context.Background()
	if err := e.s.PullAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.takeCalls(); got != "add jira-binh to 10000 by jira-an" {
		t.Fatalf("fallback: %s", got)
	}
	if err := e.s.PullAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.takeCalls(); got != "" || e.mem.roles["binh"] != domain.ProjectViewer {
		t.Fatalf("viewer must stay viewer: %s %v", got, e.mem.roles)
	}
}

func TestPullMembersFirstSightKeepsReqSentinelRole(t *testing.T) {
	e := memberEnv(t, "an", "binh")
	e.client.roles[0].Accounts = append(e.client.roles[0].Accounts, "jira-binh")
	e.mem.roles = map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectViewer}
	if err := e.s.PullAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.mem.roles["binh"] != domain.ProjectViewer || e.roleOf("jira-binh") != "Viewer" {
		t.Fatalf("first sight: %v %v", e.mem.roles, e.client.roles)
	}
}

func TestCreateForProjectLinksAndAddsMembers(t *testing.T) {
	e := memberEnv(t, "an", "binh")
	e.proj.p.JiraProjectKey = nil
	e.proj.p.Name = "Quản lý nhân sự"
	e.mem.roles = map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectEditor}
	key, res, err := e.s.CreateForProject(context.Background(), actor("an"), "p1", app.RequestMeta{})
	if err != nil || key != "QLNS" || res.Status != domain.JiraSynced || e.proj.p.JiraProjectKey == nil {
		t.Fatalf("create = %q %+v %v", key, res, err)
	}
	if e.roleOf("jira-binh") != "Member" {
		t.Fatalf("members not synced: %v %v", e.client.roles, e.client.calls)
	}
	if _, _, err := e.s.CreateForProject(context.Background(), actor("an"), "p1", app.RequestMeta{}); err == nil {
		t.Fatal("second create must fail: already linked")
	}
}

// Vai trò của project company-managed trên Jira Cloud hiện nay: không có "Member"/"Viewer", chỉ có
// Administrators + atlassian-member-role (+ jira-guest-member, không đồng bộ).
func TestRoleMapCompanyManagedRoleNames(t *testing.T) {
	m := newRoleMap([]domain.JiraRole{
		{ID: "10002", Name: "Administrators"},
		{ID: "10003", Name: "atlassian-addons-project-access"},
		{ID: "10004", Name: "jira-guest-member"},
		{ID: "10005", Name: "atlassian-member-role"},
	})
	for role, want := range map[domain.ProjectRole]string{
		domain.ProjectOwner: "10002", domain.ProjectEditor: "10005", domain.ProjectViewer: "10005",
	} {
		r := role
		if got := m.want(&r); got != want {
			t.Errorf("want(%s) = %q, muốn %q", role, got, want)
		}
	}
}
