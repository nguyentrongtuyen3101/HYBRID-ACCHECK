package domain

import (
	"regexp"
	"time"
)

// Tích hợp Jira Cloud. Mỗi người dùng tự kết nối tài khoản Atlassian của mình (OAuth 2.0 3LO);
// mọi thao tác trên Jira đi bằng token của chính người đang thao tác, nên lịch sử Jira ghi đúng người.

// JiraLink: kết nối Jira của một người dùng. Token đã mã hoá (nonce || ciphertext).
type JiraLink struct {
	UserID       string
	CloudID      string
	AccountID    string
	DisplayName  string
	AccessToken  []byte
	RefreshToken []byte
	ExpiresAt    time.Time
	UpdatedAt    time.Time
	// ProjectsBaselined: đã ghi nhận các project Jira có sẵn của người này (để chỉ nhập project tạo về sau).
	ProjectsBaselined bool
	// ProfileAt: lúc đọc accountId / tên Jira (dữ liệu cá nhân, báo cho Atlassian làm updatedAt).
	ProfileAt time.Time
}

// JiraAccountReport: một tài khoản báo cho Atlassian (Personal Data Reporting API).
type JiraAccountReport struct {
	AccountID string
	UpdatedAt time.Time
}

// JiraReportResult: Atlassian trả về tài khoản đã đóng (phải xoá dữ liệu) và đã đổi (đọc lại hoặc xoá).
type JiraReportResult struct {
	Closed  []string
	Updated []string
	Cycle   time.Duration // chu kỳ báo Atlassian yêu cầu (0 = giữ mặc định)
}

// JiraConnection: tình trạng kết nối hiển thị cho người dùng.
type JiraConnection struct {
	Configured  bool   // máy chủ đã cấu hình Jira (JIRA_SITE_URL, client id/secret)
	Connected   bool   // người dùng đã kết nối tài khoản Jira
	DisplayName string // tên trên Jira
	SiteURL     string // https://{tên}.atlassian.net
}

type JiraUser struct {
	AccountID   string
	DisplayName string
}

type JiraProject struct {
	ID            string
	Key           string
	Name          string
	LeadAccountID string
}

// JiraNewProject: project Jira tạo từ ReqSentinel (Kanban, company-managed, người tạo làm lead).
type JiraNewProject struct {
	Key           string
	Name          string
	Description   string
	LeadAccountID string
}

type JiraIssueType struct {
	ID      string
	Name    string
	Subtask bool
}

// JiraStatus: Category là statusCategory.key của Jira: "new" (To Do), "indeterminate" (In Progress), "done".
type JiraStatus struct {
	Name     string
	Category string
}

type JiraTransition struct {
	ID   string
	Name string
	To   JiraStatus
}

// JiraIssue: thông tin issue Jira hiển thị cạnh conflict.
type JiraIssue struct {
	Key               string
	Summary           string
	Status            JiraStatus
	Assignee          string // tên hiển thị
	AssigneeAccountID string
	Updated           time.Time
	URL               string
}

// JiraChange: một mục trong lịch sử thay đổi của issue Jira (Field: "status", "assignee"...).
type JiraChange struct {
	AuthorAccountID string
	AuthorName      string
	Created         time.Time
	Field           string
	To              string // với assignee: accountId mới (rỗng = bỏ gán)
}

type JiraComment struct {
	ID              string
	AuthorAccountID string
	AuthorName      string
	Body            string
	Created         time.Time
}

// IssueStatusForJira: trạng thái conflict tương ứng nhóm trạng thái Jira (đồng bộ ngược). Nhóm "done" giữ
// nguyên Đã xử lý / Báo nhầm nếu conflict đang ở một trong hai.
func IssueStatusForJira(category string, current IssueStatus) IssueStatus {
	switch category {
	case "indeterminate":
		return IssueAcknowledged
	case "done":
		if current == IssueResolved || current == IssueFalsePositive {
			return current
		}
		return IssueResolved
	default:
		return IssueOpen
	}
}

type JiraNewIssue struct {
	ProjectKey  string
	IssueTypeID string
	Summary     string
	Description string // văn bản thường, client đổi sang ADF
	AssigneeID  string // accountId, rỗng = không giao
	Labels      []string
}

// JiraTokens: kết quả đổi code / làm mới token.
type JiraTokens struct {
	Access    string
	Refresh   string
	ExpiresAt time.Time
}

// JiraAuth: thông tin gọi REST API thay mặt một người dùng.
type JiraAuth struct {
	CloudID     string
	AccessToken string
}

// JiraSync: kết quả đồng bộ một thao tác trên ReqSentinel sang Jira.
// Thao tác trên ReqSentinel luôn được lưu; Jira lỗi hay người dùng chưa kết nối thì chỉ bỏ qua phần Jira.
type JiraSync struct {
	Status  string `json:"status"`           // synced | skipped | failed
	Reason  string `json:"reason,omitempty"` // mã lỗi để client dịch, vd jira_not_connected
	Message string `json:"message,omitempty"`
}

const (
	JiraSynced  = "synced"
	JiraSkipped = "skipped"
	JiraFailed  = "failed"
)

// JiraCategoryFor: nhóm trạng thái Jira tương ứng trạng thái conflict.
func JiraCategoryFor(s IssueStatus) string {
	switch s {
	case IssueAcknowledged:
		return "indeterminate"
	case IssueResolved, IssueFalsePositive:
		return "done"
	default:
		return "new"
	}
}

var (
	jiraProjectKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,9}$`)
	jiraIssueKeyRe   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,9}-[1-9][0-9]{0,8}$`)
)

func ValidJiraProjectKey(k string) bool { return jiraProjectKeyRe.MatchString(k) }
func ValidJiraIssueKey(k string) bool   { return jiraIssueKeyRe.MatchString(k) }

var (
	ErrJiraNotConfigured   = Unavailable("jira_not_configured", "Jira integration is not configured on this server")
	ErrJiraNotConnected    = Conflict("jira_not_connected", "Connect your Jira account first")
	ErrJiraConnectInvalid  = Validation("jira_connect_invalid", "Jira connection request is invalid or expired, please try again")
	ErrJiraSiteNotAllowed  = Forbidden("jira_site_not_allowed", "Your Atlassian account has no access to the configured Jira site")
	ErrJiraUnavailable     = Unavailable("jira_unavailable", "Jira is not reachable right now")
	ErrJiraIssueNotFound   = NotFound("jira_issue_not_found", "Jira issue not found or you cannot see it")
	ErrJiraProjectNotFound = NotFound("jira_project_not_found", "Jira project not found or you cannot create issues in it")
	ErrJiraProjectNotSet   = Validation("jira_project_not_linked", "Link this project to a Jira project first")
	ErrJiraAlreadyLinked   = Conflict("jira_issue_already_linked", "This conflict is already linked to a Jira issue")
	ErrJiraKeyInUse        = Conflict("jira_issue_key_in_use", "This Jira issue is already linked to another conflict")
	ErrJiraNotLinked       = Validation("jira_issue_not_linked", "This conflict is not linked to a Jira issue")
	// ErrJiraConnectRequired: máy chủ bật Jira thì mọi thao tác trong project (trừ xem) cần đã kết nối Jira.
	ErrJiraConnectRequired = Forbidden("jira_connect_required", "Connect your Jira account to work in this project")
	// ErrJiraProjectRequired: project đã gắn Jira thì không được gỡ gắn (chỉ đổi sang project Jira khác).
	ErrJiraProjectInUse    = Conflict("jira_project_in_use", "This Jira project is already linked to another project")
	ErrProjectJiraRequired = Forbidden("project_jira_required", "Link this project to a Jira project before working in it")
	ErrJiraProjectRequired = Validation("jira_project_required", "Every project must stay linked to a Jira project")
)

// RunIssueChange: conflict đã gắn Jira bị lần chạy phân tích tự đóng hoặc mở lại, kèm hoạt động đã ghi.
type RunIssueChange struct {
	Issue      Issue
	ActivityID string
	Kind       ActivityKind
}

// JiraRejected: Jira từ chối yêu cầu (thiếu quyền, trường bắt buộc...), kèm lời Jira.
func JiraRejected(message string) *Error {
	return Validation("jira_rejected", "Jira rejected the request: "+message).With(map[string]any{"message": message})
}

// JiraRole: một vai trò project trên Jira (Administrators, Member/Developers, Viewer/Users…) và các tài khoản
// được gán trực tiếp (không tính nhóm).
type JiraRole struct {
	ID       string
	Name     string
	Accounts []string
}
