package jira

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

func TestProjectKeyFor(t *testing.T) {
	none := func(string) bool { return false }
	cases := map[string]string{
		"Quản lý thư viện":     "QLTV",
		"Hospital":             "HOSPITAL",
		"Đặt phòng khách sạn":  "DPKS",
		"Supercalifragilistic": "SUPERCALIF",
		"a":                    "RSA",
		"2024 kế hoạch":        "KH",
		"Hệ thống bán hàng 2":  "HTBH2",
		"!!!":                  "RS",
		"một hai ba bốn năm sáu bảy tám chín mười mười một": "MHBBNSBTCM",
	}
	for name, want := range cases {
		if got := ProjectKeyFor(name, none); got != want || !domain.ValidJiraProjectKey(got) {
			t.Errorf("ProjectKeyFor(%q) = %q, want %q", name, got, want)
		}
	}
	taken := map[string]bool{"QLTV": true, "QLTV2": true}
	if got := ProjectKeyFor("Quản lý thư viện", func(k string) bool { return taken[k] }); got != "QLTV3" {
		t.Errorf("with taken keys = %q", got)
	}
	long := map[string]bool{"SUPERCALIF": true}
	if got := ProjectKeyFor("Supercalifragilistic", func(k string) bool { return long[k] }); got != "SUPERCALI2" {
		t.Errorf("long taken = %q", got)
	}
}

func TestCreateJiraProjectAsCreatorAndLinks(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	e.client.rejectKeys = map[string]bool{"QLTV": true} // key đã có trong thùng rác Jira
	p := domain.Project{ID: "p1", Name: "Quản lý thư viện"}
	key, sync := e.s.CreateJiraProject(context.Background(), actor("an"), p, app.RequestMeta{})
	if key != "QLTV2" || sync.Status != domain.JiraSynced {
		t.Fatalf("key=%q sync=%+v", key, sync)
	}
	if e.proj.p.JiraProjectKey == nil || *e.proj.p.JiraProjectKey != "QLTV2" {
		t.Fatalf("project not linked: %+v", e.proj.p.JiraProjectKey)
	}
	want := "create project QLTV2 Quản lý thư viện lead=jira-an by jira-an"
	if !slices.Contains(e.client.calls, want) {
		t.Fatalf("calls = %v", e.client.calls)
	}
	if !e.links.seen["9QLTV2"] {
		t.Fatal("created Jira project must be marked seen so it is never imported back")
	}
}

func TestCreateJiraProjectSkipsWhenNotConnected(t *testing.T) {
	e := newEnv(t)
	key, sync := e.s.CreateJiraProject(context.Background(), actor("binh"), domain.Project{ID: "p1", Name: "X"}, app.RequestMeta{})
	if key != "" || sync.Status != domain.JiraSkipped || sync.Reason != "jira_not_connected" {
		t.Fatalf("key=%q sync=%+v", key, sync)
	}
	if len(e.client.calls) != 0 {
		t.Fatalf("calls = %v", e.client.calls)
	}
}

type fakeCreator struct {
	created []string
	fail    bool
}

func (f *fakeCreator) CreateFromJira(_ context.Context, owner, name string, _ *string, key string) (domain.Project, error) {
	if f.fail {
		return domain.Project{}, domain.ErrNotFound
	}
	f.created = append(f.created, owner+":"+name+":"+key)
	return domain.Project{ID: "new-" + key}, nil
}

func TestPullProjectsImportsOnlyNewProjectsLedByConnectedUser(t *testing.T) {
	e := newEnv(t)
	cr := &fakeCreator{}
	e.s.SetProjectCreator(cr)
	// Có sẵn lúc An kết nối: không nhập.
	e.client.projects = []domain.JiraProject{{ID: "100", Key: "OLD", Name: "Old", LeadAccountID: "jira-an"}}
	e.connect(t, "an")
	if !e.links.m["an"].ProjectsBaselined || !e.links.seen["100"] {
		t.Fatalf("baseline not recorded: %+v %v", e.links.m["an"], e.links.seen)
	}
	// Sau đó: An tạo NEW, người khác tạo OTHER, RS đã gắn sẵn.
	e.client.projects = append(e.client.projects,
		domain.JiraProject{ID: "101", Key: "NEW", Name: "Dự án mới", LeadAccountID: "jira-an"},
		domain.JiraProject{ID: "102", Key: "OTHER", Name: "Other", LeadAccountID: "jira-someone"},
		domain.JiraProject{ID: "103", Key: "RS", Name: "ReqSentinel", LeadAccountID: "jira-an"})
	rs := "RS"
	e.proj.p.JiraProjectKey = &rs
	ctx := context.Background()
	if err := e.s.PullProjects(ctx); err != nil {
		t.Fatal(err)
	}
	if want := []string{"an:Dự án mới:NEW"}; !slices.Equal(cr.created, want) {
		t.Fatalf("created = %v, want %v", cr.created, want)
	}
	// Lượt sau (kể cả khi project đã bị gỡ gắn) không nhập lại.
	_ = e.s.PullProjects(ctx)
	if len(cr.created) != 1 {
		t.Fatalf("imported twice: %v", cr.created)
	}
}

func TestPullProjectsRetriesAfterFailure(t *testing.T) {
	e := newEnv(t)
	cr := &fakeCreator{fail: true}
	e.s.SetProjectCreator(cr)
	e.client.projects = []domain.JiraProject{}
	e.connect(t, "an")
	e.client.projects = []domain.JiraProject{{ID: "200", Key: "NEW", Name: "New", LeadAccountID: "jira-an"}}
	_ = e.s.PullProjects(context.Background())
	if e.links.seen["200"] {
		t.Fatal("failed import must be unclaimed")
	}
	cr.fail = false
	_ = e.s.PullProjects(context.Background())
	if len(cr.created) != 1 {
		t.Fatalf("created = %v", cr.created)
	}
}

func TestLinkProjectMarksJiraProjectSeen(t *testing.T) {
	e := newEnv(t)
	e.connect(t, "an")
	delete(e.links.seen, "100")
	if err := e.s.LinkProject(context.Background(), actor("an"), "p1", "RS", app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if !e.links.seen["100"] {
		t.Fatal("manually linked project must be marked seen")
	}
}

func TestReportPersonalDataErasesClosedAndRefreshesUpdated(t *testing.T) {
	e := newEnv(t)
	for _, u := range []string{"an", "binh", "chi"} {
		e.connect(t, u)
	}
	e.client.report = domain.JiraReportResult{Closed: []string{"jira-binh"}, Updated: []string{"jira-chi"}}
	e.now = e.now.Add(time.Hour)
	ctx := context.Background()
	if err := e.s.ReportPersonalData(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.client.reports) != 1 || !strings.HasSuffix(e.client.reports[0], ": jira-an,jira-binh,jira-chi") {
		t.Fatalf("reports = %v", e.client.reports)
	}
	if _, ok := e.links.m["binh"]; ok {
		t.Fatal("closed account must be erased")
	}
	if l := e.links.m["chi"]; !l.ProfileAt.Equal(e.now) || l.DisplayName != "Name jira-chi" {
		t.Fatalf("updated account not refreshed: %+v", l)
	}
	// Chưa tới chu kỳ: không báo lại.
	e.client.report = domain.JiraReportResult{}
	e.now = e.now.Add(24 * time.Hour)
	_ = e.s.ReportPersonalData(ctx)
	if len(e.client.reports) != 1 {
		t.Fatalf("reported again before cycle: %v", e.client.reports)
	}
	e.now = e.now.Add(7 * 24 * time.Hour)
	_ = e.s.ReportPersonalData(ctx)
	if len(e.client.reports) != 2 {
		t.Fatalf("not reported after cycle: %v", e.client.reports)
	}
}
