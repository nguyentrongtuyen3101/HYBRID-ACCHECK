package domain

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Tích hợp Jira Cloud. Mỗi người dùng tự kết nối tài khoản Atlassian của mình (OAuth 2.0 3LO);
// mọi thao tác trên Jira đi bằng token của chính người đang thao tác, nên lịch sử Jira ghi đúng người.

// JiraLink: kết nối Jira của một người dùng. Token đã mã hoá (nonce || ciphertext).
type JiraLink struct {
	UserID       string
	CloudID      string
	AccountID    string
	DisplayName  string
	Email        string // email tài khoản Atlassian (luôn trùng email ReqSentinel của người dùng)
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
	Email       string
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
	// Chi tiết (chỉ có khi đọc một issue): mô tả đã đổi sang văn bản thường, loại, độ ưu tiên, hạn, issue cha,
	// subtask, bình luận (service điền).
	Description string
	IssueType   string
	Priority    string
	DueDate     string // YYYY-MM-DD
	ParentKey   string
	Subtasks    []JiraIssueRef
	Comments    []JiraComment
}

// JiraIssueRef: issue Jira rút gọn (vd subtask).
type JiraIssueRef struct {
	Key     string
	Summary string
	Status  JiraStatus
	URL     string
}

type JiraPriority struct {
	ID   string
	Name string
}

// JiraCreateFields: các trường màn hình tạo issue của một loại issue có (Jira từ chối trường không có trên màn hình).
type JiraCreateFields struct {
	Priority       bool
	DueDate        bool
	TimeTracking   bool
	StartDateField string // id trường "Start date" (customfield_…), rỗng nếu không có
}

// JiraIssueAssignee: thành viên có thể nhận issue Jira (xử lý được conflict và đã kết nối Jira).
type JiraIssueAssignee struct {
	UserID          string
	Name            string
	AvatarURL       *string    // ảnh Google (nếu có)
	AvatarUpdatedAt *time.Time // khác nil = có ảnh tự tải lên
}

// JiraMentionable: thành viên project nhắc được bằng @ trong bình luận Jira.
type JiraMentionable struct {
	UserID          string
	AccountID       string
	Name            string
	AvatarURL       *string
	AvatarUpdatedAt *time.Time
}

// JiraIssueForm: dữ liệu cho hộp thoại tạo issue Jira từ conflict.
type JiraIssueForm struct {
	ProjectKey  string
	IssueTypes  []JiraIssueType
	Priorities  []JiraPriority
	Assignees   []JiraIssueAssignee
	Summary     string
	Description string
	IssueTypeID string // loại mặc định
	AssigneeID  string // user id mặc định (người được giao conflict, nếu đã kết nối Jira)
}

// JiraIssueInput: người dùng điền trong hộp thoại tạo issue / subtask. Trường rỗng = dùng mặc định / bỏ qua.
type JiraIssueInput struct {
	IssueTypeID string
	ParentKey   string // bắt buộc khi loại là subtask
	Summary     string
	Description string
	PriorityID  string
	AssigneeID  string // user id ReqSentinel
	StartDate   string // YYYY-MM-DD
	DueDate     string // YYYY-MM-DD
	Estimate    string // vd "2h", "1d 4h"
	// DescriptionADF: mô tả có định dạng từ trình soạn (ưu tiên hơn Description)
	DescriptionADF []byte
}

var (
	jiraEstimateRe = regexp.MustCompile(`^(\d{1,4}[wdhm])(\s+\d{1,4}[wdhm]){0,3}$`)
	jiraIDRe       = regexp.MustCompile(`^\d{1,18}$`)
)

// Normalize kiểm tra và chuẩn hoá dữ liệu nhập.
func (in JiraIssueInput) Normalize() (JiraIssueInput, error) {
	in.Summary = strings.TrimSpace(in.Summary)
	in.Description = strings.TrimSpace(in.Description)
	in.ParentKey = strings.ToUpper(strings.TrimSpace(in.ParentKey))
	in.Estimate = strings.ToLower(strings.Join(strings.Fields(in.Estimate), " "))
	if utf8.RuneCountInString(in.Summary) > 255 {
		return in, Validation("jira_summary_too_long", "Summary must be at most 255 characters")
	}
	if utf8.RuneCountInString(in.Description) > 30000 {
		return in, Validation("jira_description_too_long", "Description is too long")
	}
	if in.DescriptionADF != nil {
		if err := ValidateADF(in.DescriptionADF); err != nil {
			return in, err
		}
	}
	if in.ParentKey != "" && !ValidJiraIssueKey(in.ParentKey) {
		return in, Validation("invalid_jira_issue_key", "Invalid Jira issue key")
	}
	for _, id := range []string{in.IssueTypeID, in.PriorityID} {
		if id != "" && !jiraIDRe.MatchString(id) {
			return in, Validation("invalid_jira_field", "Invalid Jira issue type or priority")
		}
	}
	for _, d := range []string{in.StartDate, in.DueDate} {
		if d == "" {
			continue
		}
		if _, err := time.Parse(time.DateOnly, d); err != nil {
			return in, Validation("invalid_date", "Dates must be YYYY-MM-DD")
		}
	}
	if in.StartDate != "" && in.DueDate != "" && in.DueDate < in.StartDate {
		return in, Validation("jira_due_before_start", "Due date must not be before start date")
	}
	if in.Estimate != "" && !jiraEstimateRe.MatchString(in.Estimate) {
		return in, Validation("invalid_jira_estimate", "Estimate must look like 2h, 1d 4h or 30m")
	}
	return in, nil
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
	Body            string // văn bản thường
	BodyADF         []byte // nguyên định dạng (ADF)
	Created         time.Time
	Updated         time.Time
	Author          *JiraPerson // service điền khi hiển thị
	Reactions       []JiraReaction
	ParentID        string // bình luận gốc nếu đây là trả lời (lưu ở ReqSentinel)
}

// JiraReaction: một cảm xúc trên bình luận Jira (lưu ở ReqSentinel; API công khai của Jira không có cảm xúc).
type JiraReaction struct {
	Emoji string
	Users []JiraReactor // người đã thả, cũ trước
}

type JiraReactor struct {
	UserID string
	Name   string
}

// JiraCommentReaction: một dòng cảm xúc đã lưu (của một người, trên một bình luận).
type JiraCommentReaction struct {
	CommentID string
	Emoji     string
	UserID    string
	UserName  string
}

// JiraReactionEmojis: bộ cảm xúc thả được, giống bộ nhanh của Jira.
var JiraReactionEmojis = []string{"👍", "👏", "🔥", "❤️", "😂", "😮", "😢", "🎉"}

func ValidJiraReaction(emoji string) bool { return slices.Contains(JiraReactionEmojis, emoji) }

// ValidJiraCommentID: id bình luận Jira là số.
func ValidJiraCommentID(id string) bool {
	if id == "" || len(id) > 20 {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ADFMentions: accountId của những người được @nhắc trong tài liệu ADF (không trùng, theo thứ tự xuất hiện).
func ADFMentions(raw []byte) []string {
	type node struct {
		Type  string `json:"type"`
		Attrs struct {
			ID string `json:"id"`
		} `json:"attrs"`
		Content []node `json:"content"`
	}
	var root node
	if json.Unmarshal(raw, &root) != nil {
		return nil
	}
	out := []string{}
	var walk func(n node)
	walk = func(n node) {
		if n.Type == "mention" && n.Attrs.ID != "" && !slices.Contains(out, n.Attrs.ID) {
			out = append(out, n.Attrs.ID)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(root)
	return out
}

// jiraStatusNames: tên trạng thái Jira ứng với từng trạng thái ReqSentinel (tên đầu là tên chuẩn khi tạo workflow).
var jiraStatusNames = map[IssueStatus][]string{
	IssueTodo:       {"To Do", "Todo"},
	IssueInProgress: {"In Progress"},
	IssuePending:    {"Pending"},
	IssueReview:     {"Review", "In Review"},
	IssueReopened:   {"Reopened", "Reopen"},
	IssueDone:       {"Done"},
	IssueCancel:     {"Cancel", "Cancelled", "Canceled"},
}

// JiraStatusName: tên chuẩn của trạng thái trên Jira.
func JiraStatusName(s IssueStatus) string {
	if n := jiraStatusNames[s]; len(n) > 0 {
		return n[0]
	}
	return string(s)
}

// JiraStatusIs: trạng thái Jira có đúng tên ứng với s không (không phân biệt hoa thường).
func JiraStatusIs(st JiraStatus, s IssueStatus) bool {
	for _, n := range jiraStatusNames[s] {
		if strings.EqualFold(strings.TrimSpace(st.Name), n) {
			return true
		}
	}
	return false
}

// IssueStatusForJira: trạng thái conflict tương ứng trạng thái Jira (đồng bộ ngược). Khớp theo tên trước; tên lạ thì
// theo nhóm trạng thái, giữ nguyên trạng thái hiện tại nếu nó đã thuộc nhóm đó.
func IssueStatusForJira(st JiraStatus, current IssueStatus) IssueStatus {
	for _, s := range IssueStatuses {
		if JiraStatusIs(st, s) {
			return s
		}
	}
	if JiraCategoryFor(current) == st.Category {
		return current
	}
	switch st.Category {
	case "indeterminate":
		return IssueInProgress
	case "done":
		return IssueDone
	default:
		return IssueTodo
	}
}

// JiraStatusSpec: một trạng thái trong workflow Jira mà ReqSentinel cài cho project đã gắn.
type JiraStatusSpec struct {
	Status   IssueStatus
	Names    []string      // tên chấp nhận (không phân biệt hoa thường); tên đầu dùng khi phải tạo mới
	Category string        // TODO | IN_PROGRESS | DONE
	From     []IssueStatus // các trạng thái chuyển sang được trạng thái này
}

// JiraWorkflow: 7 trạng thái và luật chuyển giống ReqSentinel (đang xử lý → mọi trạng thái; Done / Cancel → Reopened).
func JiraWorkflow() []JiraStatusSpec {
	cat := map[string]string{"new": "TODO", "indeterminate": "IN_PROGRESS", "done": "DONE"}
	out := make([]JiraStatusSpec, 0, len(IssueStatuses))
	for _, to := range IssueStatuses {
		sp := JiraStatusSpec{Status: to, Names: jiraStatusNames[to], Category: cat[JiraCategoryFor(to)]}
		for _, from := range IssueStatuses {
			if from.CanTransitionTo(to) {
				sp.From = append(sp.From, from)
			}
		}
		out = append(out, sp)
	}
	return out
}

type JiraNewIssue struct {
	ProjectKey  string
	IssueTypeID string
	Summary     string
	Description string // văn bản thường, client đổi sang ADF
	// DescriptionADF: mô tả có định dạng (ưu tiên hơn Description)
	DescriptionADF []byte
	AssigneeID     string // accountId, rỗng = không giao
	Labels         []string
	// Tuỳ chọn: chỉ gửi khi khác rỗng (service đã bỏ trường không có trên màn hình tạo issue).
	ParentKey      string
	PriorityID     string
	DueDate        string
	StartDate      string
	StartDateField string
	Estimate       string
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
	case IssueInProgress, IssuePending, IssueReview:
		return "indeterminate"
	case IssueDone, IssueCancel:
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
	ErrJiraEmailHidden     = Validation("jira_email_hidden", "Jira did not share the email of your Atlassian account")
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
// JiraEmailMismatch: tài khoản Atlassian vừa đăng nhập không cùng email với tài khoản ReqSentinel.
func JiraEmailMismatch(expected, got string) *Error {
	return Validation("jira_email_mismatch", "Sign in to Atlassian with "+expected).
		With(map[string]any{"expected": expected, "got": got})
}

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

// ---------- Màn issue Jira trong ReqSentinel (xem, sửa như trên Jira) ----------

// JiraPerson: tài khoản Jira, kèm người dùng ReqSentinel tương ứng (nếu người đó đã kết nối Jira).
type JiraPerson struct {
	AccountID string
	Name      string // tên trên Jira
	UserID    string // người dùng ReqSentinel, rỗng nếu chưa kết nối
	UserName  string
	// Ảnh của người dùng ReqSentinel (người không phải thành viên project, vd. admin, vẫn có ảnh)
	AvatarURL       *string
	AvatarUpdatedAt *time.Time
}

// JiraEditable: trường nào sửa được (theo màn sửa của Jira và quyền của người xem).
type JiraEditable struct {
	Summary, Description, Priority, Assignee, DueDate, StartDate, Estimate bool
}

// JiraIssueDetail: một issue đọc đầy đủ để xem / sửa.
type JiraIssueDetail struct {
	Key              string
	URL              string
	Summary          string
	Status           JiraStatus
	IssueType        string
	Subtask          bool
	Priority         *JiraPriority
	Priorities       []JiraPriority // các mức chọn được khi sửa
	Assignee         *JiraPerson
	Reporter         *JiraPerson
	Created          time.Time
	Updated          time.Time
	DueDate          string
	StartDate        string
	StartDateField   string
	OriginalEstimate string
	Description      []byte          // ADF (JSON), nil = không có mô tả
	Children         []JiraIssueItem // subtask đầy đủ (người nhận, độ ưu tiên) để sửa ngay trên dòng
	Parent           *JiraIssueRef
	Subtasks         []JiraIssueRef
	Editable         JiraEditable
	ConflictID       string // conflict ReqSentinel gắn với issue này, rỗng nếu là task riêng
}

// JiraIssueItem: một dòng trong danh sách issue của project Jira.
type JiraIssueItem struct {
	Key        string
	URL        string
	Summary    string
	Status     JiraStatus
	IssueType  string
	Subtask    bool // loại issue là subtask (task con của epic cũng có ParentKey nhưng không phải subtask)
	Priority   string
	Assignee   *JiraPerson
	DueDate    string
	ParentKey  string
	Updated    time.Time
	ConflictID string
}

// JiraIssueEdit: các trường đổi (nil = giữ nguyên). Assignee là user id ReqSentinel, "" = bỏ giao.
type JiraIssueEdit struct {
	Summary     *string
	Description []byte // ADF; nil = giữ nguyên
	PriorityID  *string
	AssigneeID  *string
	StartDate   *string
	DueDate     *string
	Estimate    *string
}

// Empty: không đổi gì.
func (e JiraIssueEdit) Empty() bool {
	return e.Summary == nil && e.Description == nil && e.PriorityID == nil && e.AssigneeID == nil &&
		e.StartDate == nil && e.DueDate == nil && e.Estimate == nil
}

// Normalize kiểm tra trường đổi (dùng chung luật với hộp thoại tạo issue).
func (e JiraIssueEdit) Normalize() (JiraIssueEdit, error) {
	in := JiraIssueInput{}
	if e.Summary != nil {
		if strings.TrimSpace(*e.Summary) == "" {
			return e, Validation("jira_summary_required", "Summary is required")
		}
		in.Summary = *e.Summary
	}
	if e.PriorityID != nil {
		in.PriorityID = *e.PriorityID
	}
	if e.StartDate != nil {
		in.StartDate = *e.StartDate
	}
	if e.DueDate != nil {
		in.DueDate = *e.DueDate
	}
	if e.Estimate != nil {
		in.Estimate = *e.Estimate
	}
	n, err := in.Normalize()
	if err != nil {
		return e, err
	}
	if e.Summary != nil {
		e.Summary = &n.Summary
	}
	if e.Estimate != nil {
		e.Estimate = &n.Estimate
	}
	if e.Description != nil {
		if err := ValidateADF(e.Description); err != nil {
			return e, err
		}
	}
	return e, nil
}

// MaxADFBytes: giới hạn mô tả / bình luận gửi lên Jira.
const MaxADFBytes = 200 << 10

// ValidateADF: tài liệu ADF hợp lệ ở mức tối thiểu (gốc là doc); Jira kiểm chi tiết.
func ValidateADF(raw []byte) error {
	if len(raw) > MaxADFBytes {
		return Validation("jira_description_too_long", "Content is too long")
	}
	var root struct {
		Type    string `json:"type"`
		Version int    `json:"version"`
		Content []any  `json:"content"`
	}
	if err := json.Unmarshal(raw, &root); err != nil || root.Type != "doc" || root.Version != 1 {
		return Validation("invalid_adf", "Invalid rich text content")
	}
	return nil
}

// ADFEmpty: tài liệu không có chữ (chỉ đoạn trống).
func ADFEmpty(raw []byte) bool {
	var root struct {
		Content []struct {
			Type    string `json:"type"`
			Content []any  `json:"content"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &root) != nil {
		return true
	}
	for _, n := range root.Content {
		if n.Type != "paragraph" || len(n.Content) > 0 {
			return false
		}
	}
	return true
}
