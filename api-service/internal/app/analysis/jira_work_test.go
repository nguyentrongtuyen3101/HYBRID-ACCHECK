package analysis

import (
	"testing"

	"reqsentinel/api/internal/domain"
)

func TestJiraWorkPicksLinkedAutoChanges(t *testing.T) {
	key := "RS-1"
	linked := domain.Issue{ID: "a", JiraIssueKey: &key, Status: domain.IssueResolved}
	plain := domain.Issue{ID: "b", Status: domain.IssueResolved}
	newIss := domain.Issue{ID: "c"}
	j := jiraWork(domain.IssueSync{
		Created: []domain.Issue{newIss},
		Updated: []domain.Issue{linked, plain},
		Activities: []domain.IssueActivity{
			{ID: "x1", IssueID: "a", Kind: domain.ActivityAutoResolved},
			{ID: "x2", IssueID: "b", Kind: domain.ActivityAutoResolved}, // chưa gắn Jira: bỏ qua
			{ID: "x3", IssueID: "a", Kind: domain.ActivityStatusChanged}, // không phải thay đổi tự động
		},
	})
	if len(j.changes) != 1 || j.changes[0].ActivityID != "x1" || j.changes[0].Issue.ID != "a" ||
		j.changes[0].Kind != domain.ActivityAutoResolved {
		t.Fatalf("changes = %+v", j.changes)
	}
	if len(j.created) != 1 || j.created[0].ID != "c" {
		t.Fatalf("created = %+v", j.created)
	}
}
