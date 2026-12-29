package app

import (
	"context"
	"testing"

	"reqsentinel/api/internal/domain"
)

type accProjects struct {
	ProjectRepository
	key *string
}

func (a accProjects) Get(context.Context, string) (domain.Project, error) {
	return domain.Project{ID: "p1", JiraProjectKey: a.key}, nil
}

type accMembers struct{ MemberRepository }

func (accMembers) Get(_ context.Context, pid, uid string) (*domain.Member, error) {
	return &domain.Member{ProjectID: pid, UserID: uid, Role: domain.ProjectOwner}, nil
}

type accLinks struct {
	JiraLinkRepository
	connected map[string]bool
}

func (l accLinks) Get(_ context.Context, uid string) (domain.JiraLink, error) {
	if !l.connected[uid] {
		return domain.JiraLink{}, domain.ErrNotFound
	}
	return domain.JiraLink{UserID: uid}, nil
}

func TestRequireNeedsJiraConnectionExceptForViewing(t *testing.T) {
	ctx := context.Background()
	key := "RS"
	a := Authorizer{Projects: accProjects{key: &key}, Members: accMembers{}, JiraLinks: accLinks{connected: map[string]bool{"an": true}}}
	if _, _, err := a.Require(ctx, domain.Actor{ID: "binh"}, "p1", domain.PermView); err != nil {
		t.Fatalf("view without Jira: %v", err)
	}
	for _, perm := range []domain.Permission{domain.PermComment, domain.PermEdit, domain.PermManageProject} {
		if _, _, err := a.Require(ctx, domain.Actor{ID: "binh"}, "p1", perm); err != domain.ErrJiraConnectRequired {
			t.Fatalf("%v without Jira: %v", perm, err)
		}
		if _, _, err := a.Require(ctx, domain.Actor{ID: "an"}, "p1", perm); err != nil {
			t.Fatalf("%v with Jira: %v", perm, err)
		}
	}
	// Máy chủ không bật Jira: không chặn
	a.JiraLinks = nil
	if _, _, err := a.Require(ctx, domain.Actor{ID: "binh"}, "p1", domain.PermManageProject); err != nil {
		t.Fatalf("Jira off: %v", err)
	}
}

func TestRequireNeedsLinkedJiraProjectForContentWork(t *testing.T) {
	ctx := context.Background()
	a := Authorizer{Projects: accProjects{}, Members: accMembers{}, JiraLinks: accLinks{connected: map[string]bool{"an": true}}}
	an := domain.Actor{ID: "an"}
	for _, perm := range []domain.Permission{domain.PermComment, domain.PermEdit, domain.PermRunAnalysis, domain.PermTriage} {
		if _, _, err := a.Require(ctx, an, "p1", perm); err != domain.ErrProjectJiraRequired {
			t.Fatalf("%v on unlinked project: %v", perm, err)
		}
	}
	// vẫn xem, gắn Jira và quản lý thành viên được
	for _, perm := range []domain.Permission{domain.PermView, domain.PermManageProject, domain.PermManageMembers} {
		if _, _, err := a.Require(ctx, an, "p1", perm); err != nil {
			t.Fatalf("%v on unlinked project: %v", perm, err)
		}
	}
}
