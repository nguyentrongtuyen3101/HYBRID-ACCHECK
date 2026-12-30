package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
	"unicode/utf8"
)

// Issue là 1 conflict "sống" qua nhiều lần chạy của cùng user story.
// Mỗi lần chạy sinh conflict_records (occurrence) trỏ về issue tương ứng.
type IssueStatus string

const (
	IssueTodo       IssueStatus = "todo"
	IssueInProgress IssueStatus = "in_progress"
	IssuePending    IssueStatus = "pending"
	IssueReview     IssueStatus = "review"
	IssueReopened   IssueStatus = "reopened"
	IssueDone       IssueStatus = "done"
	IssueCancel     IssueStatus = "cancel"
)

// IssueStatuses: thứ tự hiển thị.
var IssueStatuses = []IssueStatus{IssueTodo, IssueInProgress, IssuePending, IssueReview, IssueReopened, IssueDone, IssueCancel}

func (s IssueStatus) Valid() bool {
	for _, v := range IssueStatuses {
		if v == s {
			return true
		}
	}
	return false
}

// CanTransitionTo: trạng thái đang xử lý chuyển được sang mọi trạng thái khác; đã đóng (Done / Cancel) chỉ mở lại
// được bằng Reopened.
func (s IssueStatus) CanTransitionTo(t IssueStatus) bool {
	if !s.Valid() || !t.Valid() || s == t {
		return false
	}
	if s.Active() {
		return true
	}
	return t == IssueReopened
}

// Active: issue còn cần xử lý (chưa Done / Cancel).
func (s IssueStatus) Active() bool { return s.Valid() && s != IssueDone && s != IssueCancel }

type Issue struct {
	ID             string
	ProjectID      string
	UserStoryID    string
	StoryContent   string
	Fingerprint    string
	Type           ConflictType
	Explanation    string
	EvidenceUSAC   *string
	EvidencePM     *string
	Role           *string
	Action         *string
	Resource       *string
	Status         IssueStatus
	AssigneeID     *string
	AssigneeEmail  *string
	AssigneeName   *string
	AssigneeAvatar Avatar
	FirstSeenRunID string
	LastSeenRunID  string
	LastSeenAt     time.Time
	ResolvedBy     *string // nil + Status=done nghĩa là hệ thống tự đóng
	ResolvedAt     *time.Time
	CommentCount   int
	JiraIssueKey   *string    // issue Jira đã gắn (vd "RS-12"), nil = chưa đẩy lên Jira
	JiraLinkedAt   *time.Time // lúc gắn; bình luận Jira cũ hơn không kéo về
	JiraUpdatedAt  *time.Time // "updated" của issue Jira đã đồng bộ ngược gần nhất
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// HumanReviewed: đã có người xác nhận (dùng để xuất dataset train lại).
func (i Issue) HumanReviewed() bool {
	switch i.Status {
	case IssueInProgress, IssuePending, IssueReview, IssueCancel:
		return true
	case IssueDone:
		return i.ResolvedBy != nil
	}
	return false
}

type ActivityKind string

const (
	ActivityDetected      ActivityKind = "detected"
	ActivityReopened      ActivityKind = "reopened"
	ActivityAutoResolved  ActivityKind = "auto_resolved"
	ActivityStatusChanged ActivityKind = "status_changed"
	ActivityAssigned      ActivityKind = "assigned"
	ActivityComment       ActivityKind = "comment"
	ActivityJiraLinked    ActivityKind = "jira_linked"   // ToValue = key issue Jira
	ActivityJiraUnlinked  ActivityKind = "jira_unlinked" // FromValue = key issue Jira
)

type IssueActivity struct {
	ID          string
	IssueID     string
	ActorID     *string
	ActorName   *string
	ActorAvatar Avatar
	Kind        ActivityKind
	Body        *string
	FromValue   *string
	ToValue     *string
	RunID       *string
	CreatedAt   time.Time
	// Đồng bộ ngược từ Jira
	ViaJira       bool    // thao tác làm trực tiếp trên Jira
	ActorLabel    *string // tên trên Jira khi người làm chưa kết nối với ReqSentinel (ActorID nil)
	JiraCommentID *string
}

type IssueFilter struct {
	ProjectID   string
	Status      string
	Type        string
	AssigneeID  string
	UserStoryID string
	Limit       int
	Offset      int
}

// Fingerprint nhận diện cùng 1 conflict giữa các lần chạy.
func Fingerprint(storyKey string, c DetectedConflict) string {
	parts := []string{storyKey, string(c.Type), norm(c.EvidenceUSAC), norm(c.EvidencePM)}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:16])
}

func norm(s *string) string {
	if s == nil {
		return ""
	}
	return strings.ToLower(strings.Join(strings.Fields(*s), " "))
}

func ValidateComment(body string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" || utf8.RuneCountInString(body) > 5000 {
		return "", Validation("invalid_comment", "Comment must be 1-5000 characters")
	}
	return body, nil
}

// IssueSync là kết quả đồng bộ issue của 1 user story sau 1 lần chạy.
type IssueSync struct {
	Created    []Issue
	Updated    []Issue
	Activities []IssueActivity
	// RunIssueIDs[i] là issue của RealConflicts()[i]
	RunIssueIDs []string
}

// SyncIssues áp luật nghiệp vụ:
//   - conflict mới → tạo issue "todo"
//   - conflict đã có, issue đang "done" → "reopened"
//   - "cancel" (báo nhầm) và các trạng thái đang xử lý giữ nguyên (người dùng đã đánh giá)
//   - issue đang xử lý không còn xuất hiện → hệ thống tự "done"
func SyncIssues(projectID, storyID, runID string, existing []Issue, detected []DetectedConflict,
	now time.Time, newID func() string) IssueSync {

	res := IssueSync{RunIssueIDs: make([]string, len(detected))}
	byFP := map[string]*Issue{}
	for i := range existing {
		byFP[existing[i].Fingerprint] = &existing[i]
	}
	created := map[string]*Issue{}
	updated := map[string]bool{}
	seen := map[string]bool{}
	runRef := &runID

	activity := func(issueID string, kind ActivityKind, from, to *string) {
		res.Activities = append(res.Activities, IssueActivity{
			ID: newID(), IssueID: issueID, Kind: kind, FromValue: from, ToValue: to, RunID: runRef, CreatedAt: now,
		})
	}

	for i, c := range detected {
		fp := Fingerprint(storyID, c)
		seen[fp] = true
		if iss, ok := created[fp]; ok {
			res.RunIssueIDs[i] = iss.ID
			continue
		}
		if iss, ok := byFP[fp]; ok {
			iss.LastSeenRunID, iss.LastSeenAt, iss.UpdatedAt = runID, now, now
			if iss.Status == IssueDone {
				from := string(iss.Status)
				iss.Status, iss.ResolvedBy, iss.ResolvedAt = IssueReopened, nil, nil
				activity(iss.ID, ActivityReopened, &from, strPtr(string(IssueReopened)))
			}
			updated[iss.ID] = true
			res.RunIssueIDs[i] = iss.ID
			continue
		}
		role, action, resource := relatedFields(c)
		iss := Issue{
			ID: newID(), ProjectID: projectID, UserStoryID: storyID, Fingerprint: fp,
			Type: c.Type, Explanation: c.Explanation, EvidenceUSAC: c.EvidenceUSAC, EvidencePM: c.EvidencePM,
			Role: role, Action: action, Resource: resource, Status: IssueTodo,
			FirstSeenRunID: runID, LastSeenRunID: runID, LastSeenAt: now, CreatedAt: now, UpdatedAt: now,
		}
		created[fp] = &iss
		res.Created = append(res.Created, iss)
		res.RunIssueIDs[i] = iss.ID
		activity(iss.ID, ActivityDetected, nil, strPtr(string(IssueTodo)))
	}

	for i := range existing {
		iss := &existing[i]
		if seen[iss.Fingerprint] || !iss.Status.Active() {
			continue
		}
		from := string(iss.Status)
		iss.Status, iss.ResolvedBy, iss.ResolvedAt, iss.UpdatedAt = IssueDone, nil, &now, now
		updated[iss.ID] = true
		activity(iss.ID, ActivityAutoResolved, &from, strPtr(string(IssueDone)))
	}

	for i := range existing {
		if updated[existing[i].ID] {
			res.Updated = append(res.Updated, existing[i])
		}
	}
	return res
}

func relatedFields(c DetectedConflict) (role, action, resource *string) {
	if len(c.Related) == 0 {
		return nil, nil, nil
	}
	e := c.Related[0]
	return e.Role, e.Action, e.Resource
}

func strPtr(s string) *string { return &s }
