// Package app chứa use case. Chỉ phụ thuộc domain và các port (interface)
// khai báo ở đây; adapter (postgres, http, rabbitmq, ml...) hiện thực các port này.
package app

import (
	"context"
	"io"
	"time"

	"reqsentinel/api/internal/domain"
)

// ---------- Hạ tầng chung ----------

// TxManager chạy fn trong 1 transaction; repository tự lấy tx từ ctx.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// EventPublisher ghi sự kiện (outbox) trong cùng transaction với thay đổi dữ liệu.
type EventPublisher interface {
	Publish(ctx context.Context, events ...domain.Event) error
}

// AuditLog ghi nhật ký; không tham gia transaction và không làm hỏng thao tác chính khi lỗi.
type AuditLog interface {
	Record(ctx context.Context, e domain.AuditEntry)
}

type Clock func() time.Time

type IDGenerator func() string

type PasswordHasher interface {
	Hash(password string) (string, error)
	Compare(hash *string, password string) bool
}

type TokenIssuer interface {
	Issue(userID string, role domain.SystemRole) (token string, expiresAt time.Time, err error)
	Verify(token string) (userID string, err error)
}

// OpaqueTokens sinh token ngẫu nhiên (mời thành viên, reset mật khẩu); DB chỉ lưu hash.
type OpaqueTokens interface {
	New() (raw, hash string)
	Hash(raw string) string
}

type LoginLimiter interface {
	Blocked(key string) bool
	Fail(key string)
	Reset(key string)
}

// Analyzer là ML service.
type Analyzer interface {
	Analyze(ctx context.Context, in domain.AnalysisInput) (domain.AnalysisResult, error)
}

type Spreadsheet interface {
	ImportTemplate() ([]byte, error)
	ParseImport(r io.Reader) (ImportData, error)
	ProjectReport(rep domain.ProjectReport) ([]byte, error)
}

type ImportData struct {
	Stories  []ImportStory
	PMRows   []domain.PMRow
	Warnings []string
}

type ImportStory struct {
	Content            string
	AcceptanceCriteria []string
}

// ---------- Repository ----------

type UserRepository interface {
	Create(ctx context.Context, u domain.User) (domain.User, error)
	GetByID(ctx context.Context, id string) (domain.User, error)
	GetByEmail(ctx context.Context, email string) (domain.User, error)
	List(ctx context.Context, f domain.UserFilter) ([]domain.User, int, error)
	Update(ctx context.Context, id string, p domain.UserPatch) (domain.User, error)
	UpdateProfile(ctx context.Context, id string, p domain.ProfilePatch) (domain.User, error)
	SetPassword(ctx context.Context, id, hash string) error
	TouchLastLogin(ctx context.Context, id string) error
	CountActiveAdmins(ctx context.Context) (int, error)
	// GetByExternalSubject: người dùng đã gắn tài khoản ngoài (vd "google:<sub>"); không có → domain.ErrNotFound.
	GetByExternalSubject(ctx context.Context, subject string) (domain.User, error)
	// Ảnh đại diện: SetGoogleAvatar ghi ảnh Google (nil = bỏ); PutAvatar / DeleteAvatar ảnh tự tải lên;
	// GetAvatar trả ảnh tự tải lên (không có → domain.ErrAvatarNotFound).
	SetGoogleAvatar(ctx context.Context, id string, url *string) error
	PutAvatar(ctx context.Context, id, contentType string, data []byte) error
	DeleteAvatar(ctx context.Context, id string) error
	GetAvatar(ctx context.Context, id string) (contentType string, data []byte, err error)
	// LinkExternalSubject gắn tài khoản ngoài; false nếu người dùng đã gắn với một tài khoản ngoài khác.
	LinkExternalSubject(ctx context.Context, id, subject string) (bool, error)
}

// GoogleOAuth: đăng nhập bằng Google (OAuth 2.0 authorization code + userinfo).
type GoogleOAuth interface {
	AuthorizeURL(state string) string
	Exchange(ctx context.Context, code string) (accessToken string, err error)
	UserInfo(ctx context.Context, accessToken string) (domain.GoogleUser, error)
}

type PasswordResetRepository interface {
	Create(ctx context.Context, userID, tokenHash string, expiresAt time.Time) error
	// Consume đánh dấu token đã dùng, trả về user id; lỗi nếu không hợp lệ/hết hạn.
	Consume(ctx context.Context, tokenHash string, now time.Time) (string, error)
}

type ProjectRepository interface {
	// List: memberID nil = mọi project; khác nil = project user là thành viên (kèm MyRole).
	List(ctx context.Context, memberID *string) ([]domain.Project, error)
	Get(ctx context.Context, id string) (domain.Project, error)
	Create(ctx context.Context, ownerID, name string, description *string) (domain.Project, error)
	Update(ctx context.Context, id string, name, description *string) error
	Delete(ctx context.Context, id string) error
	AssignOrphansTo(ctx context.Context, userID string) (int64, error)
	// SetJiraProject gắn (key khác nil) hoặc gỡ (nil) project Jira.
	SetJiraProject(ctx context.Context, id string, key *string) error
	// LinkedJiraProjects: các key project Jira đang gắn với một project ReqSentinel nào đó.
	LinkedJiraProjects(ctx context.Context) (map[string]bool, error)
	// SetJiraAutoPush bật / tắt tự đẩy xung đột mới lên Jira.
	SetJiraAutoPush(ctx context.Context, id string, on bool) error
	// ListJiraLinked: các project đang gắn Jira (đồng bộ thành viên).
	ListJiraLinked(ctx context.Context) ([]domain.Project, error)
}

type MemberRepository interface {
	Get(ctx context.Context, projectID, userID string) (*domain.Member, error)
	List(ctx context.Context, projectID string) ([]domain.Member, error)
	Add(ctx context.Context, m domain.Member) error
	UpdateRole(ctx context.Context, projectID, userID string, role domain.ProjectRole) error
	Remove(ctx context.Context, projectID, userID string) error
	CountOwners(ctx context.Context, projectID string) (int, error)
}

type InvitationRepository interface {
	Create(ctx context.Context, inv domain.Invitation, tokenHash string) (domain.Invitation, error)
	Get(ctx context.Context, id string) (domain.Invitation, error)
	GetByTokenHash(ctx context.Context, hash string) (domain.Invitation, error)
	ListPending(ctx context.Context, projectID string) ([]domain.Invitation, error)
	FindPending(ctx context.Context, projectID, email string) (*domain.Invitation, error)
	SetStatus(ctx context.Context, id string, status domain.InvitationStatus, at time.Time) error
}

type StoryRepository interface {
	List(ctx context.Context, projectID string) ([]domain.UserStory, error)
	Get(ctx context.Context, projectID, storyID string) (domain.UserStory, error)
	Add(ctx context.Context, projectID, content string, criteria []string) (string, error)
	Update(ctx context.Context, projectID, storyID string, content *string, criteria *[]string) error
	Delete(ctx context.Context, projectID, storyID string) error
}

type PMRepository interface {
	List(ctx context.Context, projectID string) ([]domain.PMRow, error)
	Add(ctx context.Context, projectID string, r domain.PMRow) (domain.PMRow, error)
	Update(ctx context.Context, projectID, rowID string, p domain.PMRowPatch) (domain.PMRow, error)
	Delete(ctx context.Context, projectID, rowID string) error
	ReplaceAll(ctx context.Context, projectID string, rows []domain.PMRow) error
}

type PMVersionRepository interface {
	Latest(ctx context.Context, projectID string) (*domain.PMVersion, error)
	Create(ctx context.Context, v domain.PMVersion) (domain.PMVersion, error)
	List(ctx context.Context, projectID string) ([]domain.PMVersion, error)
	Get(ctx context.Context, projectID, id string) (domain.PMVersion, error)
}

type TermRepository interface {
	List(ctx context.Context, projectID string) ([]domain.Term, error)
	Add(ctx context.Context, t domain.Term) (domain.Term, error)
	Update(ctx context.Context, t domain.Term) (domain.Term, error)
	Delete(ctx context.Context, projectID, id string) error
}

type RunRepository interface {
	Save(ctx context.Context, run domain.Run) (string, error)
	List(ctx context.Context, f domain.RunFilter) ([]domain.RunSummary, error)
	Get(ctx context.Context, id string) (domain.RunDetail, error)
	// LatestPerStory: lần chạy mới nhất của mỗi user story trong project.
	LatestPerStory(ctx context.Context, projectID string) ([]domain.RunDetail, error)
}

type IssueRepository interface {
	ListByStory(ctx context.Context, projectID, storyID string) ([]domain.Issue, error)
	List(ctx context.Context, f domain.IssueFilter) ([]domain.Issue, int, error)
	Get(ctx context.Context, projectID, id string) (domain.Issue, error)
	Create(ctx context.Context, issues []domain.Issue) error
	Update(ctx context.Context, issues []domain.Issue) error
	AddActivities(ctx context.Context, acts []domain.IssueActivity) error
	Activities(ctx context.Context, issueID string) ([]domain.IssueActivity, error)
	// Participants: những người đã bình luận / thao tác trên issue.
	Participants(ctx context.Context, issueID string) ([]string, error)
	// SetJiraKey gắn (key khác nil) hoặc gỡ (nil) issue Jira; key đã gắn cho conflict khác → ErrJiraKeyInUse.
	SetJiraKey(ctx context.Context, projectID, id string, key *string) error
	// Đồng bộ ngược Jira → ReqSentinel
	ListJiraLinked(ctx context.Context) ([]domain.Issue, error)
	FindByJiraKey(ctx context.Context, key string) ([]domain.Issue, error)
	SetJiraUpdated(ctx context.Context, id string, at time.Time) error
	SetActivityJiraComment(ctx context.Context, activityID, commentID string) error
	JiraCommentIDs(ctx context.Context, issueID string) (map[string]bool, error)
	// UpdateJiraComment / DeleteJiraComment: sửa / xóa bản sao trên conflict của bình luận Jira đã sửa / xóa.
	UpdateJiraComment(ctx context.Context, issueID, commentID, body string) error
	DeleteJiraComment(ctx context.Context, issueID, commentID string) error
	// UnassignUser bỏ giao mọi conflict của project đang giao cho userID (người đó rời project / thành viewer).
	UnassignUser(ctx context.Context, projectID, userID string) (int64, error)
}

type JobRepository interface {
	Create(ctx context.Context, j domain.AnalysisJob) (domain.AnalysisJob, error)
	Get(ctx context.Context, id string) (domain.AnalysisJob, error)
	ListByProject(ctx context.Context, projectID string, limit int) ([]domain.AnalysisJob, error)
	ActiveForProject(ctx context.Context, projectID string) (*domain.AnalysisJob, error)
	// ClaimNext lấy 1 job đang chờ và chuyển sang running (an toàn khi nhiều worker).
	ClaimNext(ctx context.Context, now time.Time) (*domain.AnalysisJob, error)
	Save(ctx context.Context, j domain.AnalysisJob) error
	FailInterrupted(ctx context.Context, now time.Time) (int64, error)
}

type AuditRepository interface {
	Insert(ctx context.Context, e domain.AuditEntry) error
	List(ctx context.Context, f domain.AuditFilter) ([]domain.AuditEntry, int, error)
}

type StatsRepository interface {
	AdminStats(ctx context.Context) (domain.AdminStats, error)
	ReviewedStories(ctx context.Context) ([]ReviewedStory, error)
}

// ReviewedStory: lần chạy mới nhất của 1 story kèm các issue (để xuất dataset).
type ReviewedStory struct {
	ProjectID string
	StoryID   string
	Run       domain.RunDetail
	Issues    []domain.Issue
}

// ---------- Jira ----------

// JiraLinkRepository lưu kết nối Jira (token đã mã hoá) của từng người dùng.
// JiraReactionRepository: cảm xúc và quan hệ trả lời của bình luận Jira (lưu ở ReqSentinel).
type JiraReactionRepository interface {
	// List: cảm xúc trên các bình luận của một issue, cũ trước.
	List(ctx context.Context, projectID, issueKey string) ([]domain.JiraCommentReaction, error)
	// Toggle: chưa thả thì thêm, đã thả thì bỏ; added cho biết kết quả.
	Toggle(ctx context.Context, projectID, issueKey, commentID, userID, emoji string) (added bool, err error)
	// DeleteComment bỏ cảm xúc và quan hệ trả lời của bình luận; các trả lời của nó thành bình luận gốc.
	DeleteComment(ctx context.Context, projectID, commentID string) error
	// Parents: bình luận trả lời → bình luận gốc, trên một issue.
	Parents(ctx context.Context, projectID, issueKey string) (map[string]string, error)
	SetParent(ctx context.Context, projectID, issueKey, commentID, parentID string) error
}

type JiraLinkRepository interface {
	Get(ctx context.Context, userID string) (domain.JiraLink, error) // không có → domain.ErrNotFound
	Put(ctx context.Context, l domain.JiraLink) error
	Delete(ctx context.Context, userID string) error
	// SwapTokens ghi token mới nếu refresh token trong DB vẫn là oldRefresh (tránh hai lời gọi làm mới đè nhau).
	SwapTokens(ctx context.Context, l domain.JiraLink, oldRefresh []byte) (bool, error)
	GetByAccount(ctx context.Context, accountID string) (domain.JiraLink, error)
	// System: kết nối Jira của quản trị viên ReqSentinel (tài khoản hệ thống); không có → domain.ErrNotFound.
	System(ctx context.Context) (domain.JiraLink, error)
	// ReaderForProject: user id của một thành viên đã kết nối Jira (chỉ dùng để đọc khi đồng bộ ngược).
	ReaderForProject(ctx context.Context, projectID string) (string, error)
	// All: mọi kết nối (quét project mới tạo trên Jira).
	All(ctx context.Context) ([]domain.JiraLink, error)
	// ClaimProject đánh dấu project Jira (theo id) là đã xử lý; false nếu đã đánh dấu từ trước.
	ClaimProject(ctx context.Context, jiraProjectID string) (bool, error)
	// UnclaimProject bỏ đánh dấu (nhập thất bại, để lượt sau thử lại).
	UnclaimProject(ctx context.Context, jiraProjectID string) error
	// SetProjectsBaselined: đã đánh dấu các project Jira có sẵn của người dùng này.
	SetProjectsBaselined(ctx context.Context, userID string) error
	// Báo cáo dữ liệu cá nhân: kết nối chưa báo từ trước before (tối đa limit), đánh dấu đã báo, cập nhật tên.
	DueForReport(ctx context.Context, before time.Time, limit int) ([]domain.JiraLink, error)
	MarkReported(ctx context.Context, userIDs []string, at time.Time) error
	SetProfile(ctx context.Context, userID, displayName string, at time.Time) error
	// MemberSnapshot: vai trò Jira (role id) đã khớp lần cuối của từng tài khoản trong project, theo account id.
	MemberSnapshot(ctx context.Context, projectID string) (map[string]string, error)
	// SetMemberSnapshot ghi vai trò đã khớp; roleID rỗng = tài khoản không còn trong project.
	SetMemberSnapshot(ctx context.Context, projectID, accountID, roleID string) error
}

// JiraClient: OAuth 2.0 (3LO) của Atlassian và Jira Cloud REST API v3, gọi bằng token của từng người dùng.
// Lỗi: 401 → domain.ErrJiraNotConnected, mạng/5xx → domain.ErrJiraUnavailable, 4xx khác → domain.JiraRejected.
type JiraClient interface {
	SiteURL() string
	AuthorizeURL(state string) string
	Exchange(ctx context.Context, code string) (domain.JiraTokens, error)
	Refresh(ctx context.Context, refreshToken string) (domain.JiraTokens, error)
	// CloudID: id của site JIRA_SITE_URL trong các site token này vào được; không có → ErrJiraSiteNotAllowed.
	CloudID(ctx context.Context, accessToken string) (string, error)
	Myself(ctx context.Context, a domain.JiraAuth) (domain.JiraUser, error)
	InviteUser(ctx context.Context, a domain.JiraAuth, email string) error
	// Projects: project người dùng tạo được issue, kèm id và accountId của lead.
	Projects(ctx context.Context, a domain.JiraAuth) ([]domain.JiraProject, error)
	// CreateProject tạo project Jira (cần quyền quản trị Jira của người gọi), trả id và key.
	CreateProject(ctx context.Context, a domain.JiraAuth, in domain.JiraNewProject) (domain.JiraProject, error)
	IssueTypes(ctx context.Context, a domain.JiraAuth, projectKey string) ([]domain.JiraIssueType, error)
	CreateIssue(ctx context.Context, a domain.JiraAuth, in domain.JiraNewIssue) (string, error)
	// Priorities / CreateFields: lựa chọn cho hộp thoại tạo issue (độ ưu tiên; trường có trên màn hình tạo issue).
	Priorities(ctx context.Context, a domain.JiraAuth) ([]domain.JiraPriority, error)
	CreateFields(ctx context.Context, a domain.JiraAuth, projectKey, issueTypeID string) (domain.JiraCreateFields, error)
	// Issue: một issue kèm mô tả, loại, độ ưu tiên, hạn, issue cha và subtask.
	Issue(ctx context.Context, a domain.JiraAuth, key string) (domain.JiraIssue, error)
	// AddComment trả id bình luận Jira vừa tạo.
	AddComment(ctx context.Context, a domain.JiraAuth, key, text string) (string, error)
	// SearchIssues: trạng thái, người được gán, thời điểm sửa của các issue (theo key); issue không thấy thì bỏ.
	SearchIssues(ctx context.Context, a domain.JiraAuth, keys []string) ([]domain.JiraIssue, error)
	// Changelog: tối đa 100 thay đổi mới nhất của issue, cũ trước.
	Changelog(ctx context.Context, a domain.JiraAuth, key string) ([]domain.JiraChange, error)
	// Comments: tối đa 100 bình luận mới nhất, cũ trước, nội dung đã đổi sang văn bản thường.
	Comments(ctx context.Context, a domain.JiraAuth, key string) ([]domain.JiraComment, error)
	Transitions(ctx context.Context, a domain.JiraAuth, key string) ([]domain.JiraTransition, error)
	Transition(ctx context.Context, a domain.JiraAuth, key, transitionID string) error
	// Assign: accountID rỗng = bỏ giao.
	Assign(ctx context.Context, a domain.JiraAuth, key, accountID string) error
	// ProjectRoles: vai trò của project Jira và tài khoản gán trực tiếp; AddRoleActor / RemoveRoleActor sửa gán.
	ProjectRoles(ctx context.Context, a domain.JiraAuth, projectKey string) ([]domain.JiraRole, error)
	AddRoleActor(ctx context.Context, a domain.JiraAuth, projectKey, roleID, accountID string) error
	RemoveRoleActor(ctx context.Context, a domain.JiraAuth, projectKey, roleID, accountID string) error
	// Màn issue Jira: đọc đầy đủ kèm quyền sửa, sửa trường, bình luận có định dạng, danh sách issue của project.
	IssueDetail(ctx context.Context, a domain.JiraAuth, key string) (domain.JiraIssueDetail, error)
	EditIssue(ctx context.Context, a domain.JiraAuth, key string, fields map[string]any) error
	AddCommentADF(ctx context.Context, a domain.JiraAuth, key string, body []byte) (string, error)
	UpdateCommentADF(ctx context.Context, a domain.JiraAuth, key, id string, body []byte) error
	DeleteComment(ctx context.Context, a domain.JiraAuth, key, id string) error
	ProjectIssues(ctx context.Context, a domain.JiraAuth, projectKey string) ([]domain.JiraIssueItem, error)
	ChildIssues(ctx context.Context, a domain.JiraAuth, parentKey string) ([]domain.JiraIssueItem, error)
	// Notification scheme (cần quyền quản trị Jira): ReqSentinel gán cho project Jira một scheme rỗng để Jira không
	// gửi email nữa, email do ReqSentinel gửi và dẫn về webapp.
	FindNotificationScheme(ctx context.Context, a domain.JiraAuth, name string) (string, error)
	CreateNotificationScheme(ctx context.Context, a domain.JiraAuth, name, description string) (string, error)
	SetProjectNotificationScheme(ctx context.Context, a domain.JiraAuth, projectKey, schemeID string) error
	// EnsureWorkflow đưa workflow của project về đúng các trạng thái / luật chuyển trong spec (tạo trạng thái còn
	// thiếu, bỏ trạng thái thừa và dời issue sang trạng thái cùng nhóm). changed=false nếu đã đúng sẵn.
	EnsureWorkflow(ctx context.Context, a domain.JiraAuth, projectKey string, spec []domain.JiraStatusSpec) (changed bool, err error)
	// EnsureScreenField thêm trường (vd timetracking) vào các màn hình issue của project nếu còn thiếu.
	EnsureScreenField(ctx context.Context, a domain.JiraAuth, projectKey, fieldID string) (changed bool, err error)
	// ReportAccounts: Personal Data Reporting API (tối đa 90 tài khoản/lần). Bị giới hạn tốc độ → ErrJiraUnavailable.
	ReportAccounts(ctx context.Context, accessToken string, accounts []domain.JiraAccountReport) (domain.JiraReportResult, error)
}
