package jira

import (
	"context"
	"slices"
	"strings"
	"testing"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// Mỗi người chỉ kết nối được tài khoản Atlassian cùng email với tài khoản ReqSentinel.
func TestConnectRequiresSameEmail(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	try := func(email string) error {
		e.client.email = &email
		_, state, err := e.s.Start(ctx, actor("an"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.s.Complete(ctx, actor("an"), "an", state, app.RequestMeta{})
		return err
	}
	err := try("reqsentinel@gmail.com")
	var de *domain.Error
	if !asErr(err, &de) || de.Code != "jira_email_mismatch" || de.Params["expected"] != "an@x.io" || de.Params["got"] != "reqsentinel@gmail.com" {
		t.Fatalf("mismatch: %v", err)
	}
	if _, err := e.links.Get(ctx, "an"); err == nil {
		t.Fatal("mismatched account must not be saved")
	}
	if err := try(""); err != domain.ErrJiraEmailHidden {
		t.Fatalf("hidden email: %v", err)
	}
	if err := try(" AN@x.io "); err != nil {
		t.Fatalf("same email (case, spaces) must connect: %v", err)
	}
	if l, _ := e.links.Get(ctx, "an"); l.Email != "an@x.io" {
		t.Fatalf("email not stored: %+v", l)
	}
}

// Tài khoản hệ thống (quản trị viên): mời người vào site khi họ bấm kết nối, tạo project, sửa vai trò; không bị coi
// là thành viên dự án.
func TestSystemAccount(t *testing.T) {
	e := memberEnv(t, "admin", "an", "binh")
	e.links.system = "admin"
	e.client.roles[0].Accounts = append(e.client.roles[0].Accounts, "jira-admin") // người tạo project Jira cũ
	e.mem.roles = map[string]domain.ProjectRole{"an": domain.ProjectOwner, "binh": domain.ProjectEditor}
	ctx := context.Background()

	if _, _, err := e.s.Start(ctx, actor("chi")); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.client.invites, "chi@x.io by jira-admin") {
		t.Fatalf("invites = %v", e.client.invites)
	}
	e.client.invites = nil
	if _, _, err := e.s.Start(ctx, actor("admin")); err != nil || len(e.client.invites) != 0 {
		t.Fatalf("admin must not invite itself: %v %v", err, e.client.invites)
	}

	key, sync := e.s.CreateJiraProject(ctx, actor("binh"), domain.Project{ID: "p9", Name: "Kho"}, app.RequestMeta{})
	if key == "" || sync.Status != domain.JiraSynced {
		t.Fatalf("create: %q %+v", key, sync)
	}
	if !slices.ContainsFunc(e.client.calls, func(c string) bool {
		return strings.HasPrefix(c, "create project "+key) && strings.HasSuffix(c, "lead=jira-binh by jira-admin")
	}) {
		t.Fatalf("project must be created by the system account with the creator as lead: %v", e.client.calls)
	}
	if !slices.Equal(e.client.workflows, []string{key + " (7) by jira-admin"}) {
		t.Fatalf("workflow must be set up once by the system account: %v", e.client.workflows)
	}

	e.client.calls = nil
	if err := e.s.PullAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.client.calls, "|"); !strings.Contains(got, "add jira-binh to 10000 by jira-admin") {
		t.Fatalf("roles must be managed by the system account: %s", got)
	}
	if _, ok := e.mem.roles["admin"]; ok {
		t.Fatal("system account in Jira Administrators must not become a project member")
	}
}

func asErr(err error, target **domain.Error) bool {
	de, ok := err.(*domain.Error)
	if ok {
		*target = de
	}
	return ok
}
