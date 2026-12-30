package jira

import (
	"context"
	"strings"
	"testing"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

func linkedIssue(e *env, status domain.IssueStatus) domain.Issue {
	key := "RS-1"
	e.client.status[key] = domain.JiraStatus{Name: "To Do", Category: "new"}
	e.issues.iss.JiraIssueKey, e.issues.iss.Status = &key, status
	return e.issues.iss
}

func TestSyncRunMovesAndCommentsAsRunner(t *testing.T) {
	e := memberEnv(t, "an", "binh")
	iss := linkedIssue(e, domain.IssueDone)
	e.s.SyncRun(context.Background(), "binh", "p1",
		[]domain.RunIssueChange{{Issue: iss, ActivityID: "act-1", Kind: domain.ActivityAutoResolved}}, nil)
	got := e.takeCalls()
	if !strings.Contains(got, "comment RS-1 "+commentAutoResolved+" by jira-binh") ||
		!strings.Contains(got, "transition RS-1 31 by jira-binh") {
		t.Fatalf("calls = %s", got)
	}
	// id bình luận Jira gắn vào hoạt động để đồng bộ ngược không kéo về lần nữa
	if len(e.issues.commentIDs) != 1 || e.issues.commentIDs[0] != "act-1=c-"+commentAutoResolved {
		t.Fatalf("comment ids = %v", e.issues.commentIDs)
	}

	// Người chạy chưa kết nối: dùng tài khoản người tạo project
	e.client.status["RS-1"] = domain.JiraStatus{Name: "Done", Category: "done"}
	iss.Status = domain.IssueTodo
	e.s.SyncRun(context.Background(), "chi", "p1",
		[]domain.RunIssueChange{{Issue: iss, ActivityID: "act-2", Kind: domain.ActivityReopened}}, nil)
	if got := e.takeCalls(); !strings.Contains(got, commentReopened+" by jira-an") || !strings.Contains(got, "transition RS-1 11 by jira-an") {
		t.Fatalf("fallback calls = %s", got)
	}
}

func TestSyncRunAutoPushOnlyWhenEnabled(t *testing.T) {
	e := memberEnv(t, "an")
	created := []domain.Issue{e.issues.iss}
	e.s.SyncRun(context.Background(), "an", "p1", nil, created)
	if got := e.takeCalls(); got != "" || e.issues.iss.JiraIssueKey != nil {
		t.Fatalf("auto push off must do nothing: %s", got)
	}
	e.proj.p.JiraAutoPush = true
	e.s.SyncRun(context.Background(), "an", "p1", nil, created)
	if e.issues.iss.JiraIssueKey == nil || *e.issues.iss.JiraIssueKey != "RS-1" ||
		!strings.Contains(e.takeCalls(), "create RS type=3 assignee= by jira-an") {
		t.Fatalf("auto push: %+v %v", e.issues.iss, e.client.calls)
	}
	if len(e.issues.acts) != 1 || e.issues.acts[0].Kind != domain.ActivityJiraLinked {
		t.Fatalf("activities = %+v", e.issues.acts)
	}
}

func TestCloseForDeletedStoryClosesOnlyLinked(t *testing.T) {
	e := memberEnv(t, "an")
	iss := linkedIssue(e, domain.IssueTodo)
	other := domain.Issue{ID: "i2"}
	e.s.CloseForDeletedStory(context.Background(), "an", "p1", []domain.Issue{iss, other})
	if got := e.takeCalls(); got != "comment RS-1 "+commentStoryDeleted+" by jira-an; transition RS-1 31 by jira-an" {
		t.Fatalf("calls = %s", got)
	}
}

func TestLinkProjectRules(t *testing.T) {
	e := memberEnv(t, "an")
	ctx := context.Background()
	if err := e.s.LinkProject(ctx, actor("an"), "p1", "", app.RequestMeta{}); err != domain.ErrJiraProjectRequired {
		t.Fatalf("unlink must be refused: %v", err)
	}
	// RS đang là của chính project này: gắn lại được
	e.client.projects = []domain.JiraProject{{ID: "100", Key: "RS", Name: "RS"}}
	if err := e.s.LinkProject(ctx, actor("an"), "p1", "rs", app.RequestMeta{}); err != nil {
		t.Fatalf("relink same: %v", err)
	}
	// project Jira đã gắn với project khác: từ chối
	e.client.projects = append(e.client.projects, domain.JiraProject{ID: "101", Key: "HR", Name: "HR"})
	e.proj.extraLinked = map[string]bool{"HR": true}
	if err := e.s.LinkProject(ctx, actor("an"), "p1", "HR", app.RequestMeta{}); err != domain.ErrJiraProjectInUse {
		t.Fatalf("in use: %v", err)
	}
}

func TestSetAutoPushNeedsJiraProject(t *testing.T) {
	e := memberEnv(t, "an")
	ctx := context.Background()
	if err := e.s.SetAutoPush(ctx, actor("an"), "p1", true, app.RequestMeta{}); err != nil || !e.proj.p.JiraAutoPush {
		t.Fatalf("on: %v %v", err, e.proj.p.JiraAutoPush)
	}
	e.proj.p.JiraProjectKey = nil
	if err := e.s.SetAutoPush(ctx, actor("an"), "p1", true, app.RequestMeta{}); err != domain.ErrJiraProjectNotSet {
		t.Fatalf("no key: %v", err)
	}
	if err := e.s.SetAutoPush(ctx, actor("an"), "p1", false, app.RequestMeta{}); err != nil || e.proj.p.JiraAutoPush {
		t.Fatalf("off: %v", err)
	}
}

func TestMoveToPrefersStatusName(t *testing.T) {
	e := memberEnv(t, "an")
	ctx := context.Background()
	e.client.status["RS-1"] = domain.JiraStatus{Name: "To Do", Category: "new"}
	// Workflow chưa có Pending / Cancel: chuyển theo nhóm; đã cùng nhóm thì không chuyển
	_ = e.s.moveTo(ctx, "an", "RS-1", domain.IssuePending)
	_ = e.s.moveTo(ctx, "an", "RS-1", domain.IssueReopened)
	if got := e.takeCalls(); got != "transition RS-1 21 by jira-an" {
		t.Fatalf("fallback calls = %q", got)
	}
	e.client.extraTs = []domain.JiraTransition{
		{ID: "41", To: domain.JiraStatus{Name: "Pending", Category: "indeterminate"}},
		{ID: "51", To: domain.JiraStatus{Name: "Cancel", Category: "done"}},
		{ID: "61", To: domain.JiraStatus{Name: "Reopened", Category: "new"}},
	}
	_ = e.s.moveTo(ctx, "an", "RS-1", domain.IssuePending)
	_ = e.s.moveTo(ctx, "an", "RS-1", domain.IssueCancel)
	_ = e.s.moveTo(ctx, "an", "RS-1", domain.IssueReopened)
	if got := e.takeCalls(); got != "transition RS-1 41 by jira-an; transition RS-1 51 by jira-an; transition RS-1 61 by jira-an" {
		t.Fatalf("named calls = %q", got)
	}
	e.client.status["RS-1"] = domain.JiraStatus{Name: "pending", Category: "indeterminate"}
	_ = e.s.moveTo(ctx, "an", "RS-1", domain.IssuePending)
	if got := e.takeCalls(); got != "" {
		t.Fatalf("already there = %q", got)
	}
}
