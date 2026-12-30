// Package jira: tích hợp Jira Cloud theo từng người dùng.
//
// Mỗi thành viên tự bấm "Kết nối Jira" và cấp quyền bằng tài khoản Atlassian của mình (OAuth 2.0 3LO).
// Sau đó mọi thao tác của người đó trên conflict đã gắn Jira (đổi trạng thái, giao việc, bình luận) được
// ReqSentinel làm lại trên Jira bằng chính token của người đó, nên lịch sử Jira ghi đúng người làm.
// Không có tài khoản dùng chung: người chưa kết nối vẫn thao tác được trên ReqSentinel, chỉ phần Jira bị bỏ qua.
//
// Luồng kết nối: web xin Start (URL trang đồng ý của Atlassian + state), giữ state rồi mở trang đó; Atlassian quay
// về trang /jira/callback của web kèm code, state; web so state rồi gửi Complete. State ký HMAC, gắn user id và hạn,
// nên code của người này không gắn được vào tài khoản ReqSentinel của người khác.
package jira

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/app/conflicts"
	"reqsentinel/api/internal/domain"
)

// stateTTL: hạn của state, từ lúc bấm Kết nối tới lúc Atlassian quay về.
const stateTTL = 10 * time.Minute

// refreshBefore: làm mới access token khi còn ít hơn chừng này.
const refreshBefore = time.Minute

// syncTimeout: thời gian tối đa đồng bộ một thao tác sang Jira.
const syncTimeout = 20 * time.Second

type Deps struct {
	Links    app.JiraLinkRepository
	Client   app.JiraClient // nil = máy chủ chưa cấu hình Jira
	TokenKey []byte         // JIRA_TOKEN_KEY, 32 byte
	Projects app.ProjectRepository
	Members  app.MemberRepository
	Users    app.UserRepository
	Issues   app.IssueRepository
	Auth     app.Authorizer
	Tx       app.TxManager
	Audit    app.AuditLog
	Clock    app.Clock
	NewID    app.IDGenerator
	WebURL   string
	Log      *slog.Logger
	Events   app.EventPublisher // thông báo task Jira riêng; nil = không gửi
	// Reactions: cảm xúc trên bình luận Jira; nil = tắt
	Reactions app.JiraReactionRepository
}

type Service struct {
	d        Deps
	aead     cipher.AEAD
	stateKey []byte
	applier  ExternalApplier
	assigner ConflictAssigner
	creator  ProjectCreator
	members  MemberApplier

	silenced  sync.Map   // key project Jira → true (đã tắt email Jira) hoặc time.Time (lần gán lỗi gần nhất)
	workflows sync.Map   // key project Jira → true (đã cài workflow) hoặc time.Time (lần cài lỗi gần nhất)
	schemeMu  sync.Mutex // giữ schemeID
	schemeID  string     // id notification scheme rỗng trên site
}

// ExternalApplier ghi thay đổi từ Jira vào conflict (hiện thực: conflicts.Service).
type ExternalApplier interface {
	ApplyExternal(ctx context.Context, projectID, issueID string, ch conflicts.ExternalChange) error
}

// ConflictAssigner giao conflict như thao tác trên ReqSentinel (hiện thực: conflicts.Service.Update).
type ConflictAssigner interface {
	Update(ctx context.Context, actor domain.Actor, projectID, issueID string, in conflicts.UpdateInput,
		meta app.RequestMeta) (domain.Issue, *domain.JiraSync, error)
}

// SetApplier nối nơi nhận thay đổi từ Jira (gọi ở composition root, vì conflicts cũng cần Service này).
func (s *Service) SetApplier(a ExternalApplier) {
	s.applier = a
	if as, ok := a.(ConflictAssigner); ok {
		s.assigner = as
	}
}

func New(d Deps) (*Service, error) {
	s := &Service{d: d}
	if d.Client == nil {
		return s, nil
	}
	if len(d.TokenKey) != 32 {
		return nil, errors.New("jira: JIRA_TOKEN_KEY must be 32 bytes (base64)")
	}
	block, err := aes.NewCipher(subKey(d.TokenKey, "jira-token"))
	if err != nil {
		return nil, err
	}
	if s.aead, err = cipher.NewGCM(block); err != nil {
		return nil, err
	}
	s.stateKey = subKey(d.TokenKey, "jira-state")
	return s, nil
}

func subKey(key []byte, label string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(label))
	return m.Sum(nil)
}

// Enabled: máy chủ đã cấu hình Jira.
func (s *Service) Enabled() bool { return s != nil && s.d.Client != nil }

// SiteURL: https://{tên}.atlassian.net, rỗng khi chưa cấu hình.
func (s *Service) SiteURL() string {
	if !s.Enabled() {
		return ""
	}
	return s.d.Client.SiteURL()
}

// IssueURL: link mở issue trên Jira.
func (s *Service) IssueURL(key string) string {
	if !s.Enabled() || key == "" {
		return ""
	}
	return s.d.Client.SiteURL() + "/browse/" + key
}

// ProjectURL: link mở project trên Jira.
func (s *Service) ProjectURL(key string) string {
	if !s.Enabled() || key == "" {
		return ""
	}
	return s.d.Client.SiteURL() + "/browse/" + key
}

// ---------- Kết nối tài khoản ----------

// Status: tình trạng kết nối của người đang đăng nhập. Atlassian đã thu hồi quyền thì kết nối bị xoá.
func (s *Service) Status(ctx context.Context, actor domain.Actor) (domain.JiraConnection, error) {
	if !s.Enabled() {
		return domain.JiraConnection{}, nil
	}
	c := domain.JiraConnection{Configured: true, SiteURL: s.d.Client.SiteURL()}
	l, err := s.d.Links.Get(ctx, actor.ID)
	if domain.IsNotFound(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.Connected, c.DisplayName = true, l.DisplayName
	return c, nil
}

// Start: URL trang đồng ý của Atlassian và state web phải giữ để so khi quay về.
func (s *Service) Start(ctx context.Context, actor domain.Actor) (authorizeURL, state string, err error) {
	if !s.Enabled() {
		return "", "", domain.ErrJiraNotConfigured
	}
	// Mời đúng email của người này vào site Jira bằng tài khoản hệ thống, để đăng ký / đăng nhập Atlassian xong là
	// vào được Jira (đã có quyền thì Jira không làm gì). Lỗi chỉ ghi log: người dùng vẫn đi tiếp được.
	if sys := s.systemUser(ctx); sys != "" && sys != actor.ID {
		if email := s.emailOf(ctx, actor); email != "" {
			if err := do(ctx, s, sys, func(a domain.JiraAuth) error { return s.d.Client.InviteUser(ctx, a, email) }); err != nil {
				s.d.Log.WarnContext(ctx, "jira site invite failed", "user_id", actor.ID, "err", err)
			}
		}
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", "", err
	}
	payload := fmt.Sprintf("%s.%d.%s", actor.ID, s.d.Clock().Add(stateTTL).Unix(),
		base64.RawURLEncoding.EncodeToString(nonce))
	state = base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + s.sign(payload)
	return s.d.Client.AuthorizeURL(state), state, nil
}

func (s *Service) sign(payload string) string {
	m := hmac.New(sha256.New, s.stateKey)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// checkState: state do Start ký cho đúng người này, còn hạn.
func (s *Service) checkState(userID, state string) bool {
	enc, sig, ok := strings.Cut(state, ".")
	if !ok {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil || !hmac.Equal([]byte(sig), []byte(s.sign(string(raw)))) {
		return false
	}
	parts := strings.Split(string(raw), ".")
	if len(parts) != 3 || parts[0] != userID {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	return err == nil && s.d.Clock().Unix() <= exp
}

// Complete đổi code lấy token, kiểm tài khoản vào được site Jira đã cấu hình, lưu kết nối.
func (s *Service) Complete(ctx context.Context, actor domain.Actor, code, state string, meta app.RequestMeta) (domain.JiraConnection, error) {
	if !s.Enabled() {
		return domain.JiraConnection{}, domain.ErrJiraNotConfigured
	}
	if code == "" || len(code) > 4096 || !s.checkState(actor.ID, state) {
		return domain.JiraConnection{}, domain.ErrJiraConnectInvalid
	}
	t, err := s.d.Client.Exchange(ctx, code)
	if err != nil {
		return domain.JiraConnection{}, err
	}
	cloud, err := s.d.Client.CloudID(ctx, t.Access)
	if err != nil {
		return domain.JiraConnection{}, err
	}
	me, err := s.d.Client.Myself(ctx, domain.JiraAuth{CloudID: cloud, AccessToken: t.Access})
	if err != nil {
		return domain.JiraConnection{}, err
	}
	// Mỗi người chỉ dùng tài khoản Atlassian của chính mình: email phải trùng email ReqSentinel.
	got, want := domain.NormalizeEmail(me.Email), domain.NormalizeEmail(s.emailOf(ctx, actor))
	if got == "" {
		return domain.JiraConnection{}, domain.ErrJiraEmailHidden
	}
	if got != want {
		return domain.JiraConnection{}, domain.JiraEmailMismatch(want, got)
	}
	now := s.d.Clock()
	l := domain.JiraLink{UserID: actor.ID, CloudID: cloud, AccountID: me.AccountID, DisplayName: me.DisplayName,
		Email: got, ExpiresAt: t.ExpiresAt, UpdatedAt: now}
	l.AccessToken, l.RefreshToken = s.seal(actor.ID, "access", t.Access), s.seal(actor.ID, "refresh", t.Refresh)
	if err := s.d.Links.Put(ctx, l); err != nil {
		return domain.JiraConnection{}, err
	}
	// Ghi nhận ngay các project Jira có sẵn của người này để không bị nhập vào ReqSentinel (lỗi thì worker làm sau).
	if !s.baselined(ctx, actor.ID) {
		if projects, err := s.d.Client.Projects(ctx, domain.JiraAuth{CloudID: cloud, AccessToken: t.Access}); err == nil {
			mine := []domain.JiraProject{}
			for _, jp := range projects {
				if jp.ID != "" && jp.LeadAccountID == me.AccountID {
					mine = append(mine, jp)
				}
			}
			if err := s.baseline(ctx, actor.ID, mine); err != nil {
				s.d.Log.WarnContext(ctx, "jira project baseline failed", "err", err)
			}
		}
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "jira.connect", "user", actor.ID,
		map[string]any{"jira_account": me.DisplayName}))
	return domain.JiraConnection{Configured: true, Connected: true, DisplayName: me.DisplayName,
		SiteURL: s.d.Client.SiteURL()}, nil
}

// emailOf: email ReqSentinel hiện tại của người dùng (đọc lại từ DB, không tin token cũ).
func (s *Service) emailOf(ctx context.Context, actor domain.Actor) string {
	if s.d.Users != nil {
		if u, err := s.d.Users.GetByID(ctx, actor.ID); err == nil {
			return u.Email
		}
	}
	return actor.Email
}

// systemUser: quản trị viên ReqSentinel đã kết nối Jira (tài khoản hệ thống: mời vào site, tạo project, cài trạng
// thái, quản lý vai trò, tắt email Jira); "" nếu chưa có.
func (s *Service) systemUser(ctx context.Context) string {
	l, err := s.d.Links.System(ctx)
	if err != nil {
		return ""
	}
	return l.UserID
}

// systemAccount: accountId Atlassian của tài khoản hệ thống ("" nếu chưa có).
func (s *Service) systemAccount(ctx context.Context) string {
	l, err := s.d.Links.System(ctx)
	if err != nil {
		return ""
	}
	return l.AccountID
}

// adminOr: tài khoản hệ thống nếu có, không thì userID (việc cần quyền quản trị Jira).
func (s *Service) adminOr(ctx context.Context, userID string) string {
	if sys := s.systemUser(ctx); sys != "" {
		return sys
	}
	return userID
}

// baselined: người dùng đã được ghi nhận các project Jira có sẵn chưa.
func (s *Service) baselined(ctx context.Context, userID string) bool {
	l, err := s.d.Links.Get(ctx, userID)
	return err == nil && l.ProjectsBaselined
}

// Disconnect xoá kết nối ở ReqSentinel (quyền đã cấp vẫn còn trên Atlassian tới khi người đó gỡ ở trang tài khoản).
func (s *Service) Disconnect(ctx context.Context, actor domain.Actor, meta app.RequestMeta) error {
	if !s.Enabled() {
		return domain.ErrJiraNotConfigured
	}
	if err := s.d.Links.Delete(ctx, actor.ID); err != nil {
		return err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "jira.disconnect", "user", actor.ID, nil))
	return nil
}

func (s *Service) seal(userID, kind, plain string) []byte {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err) // crypto/rand không lỗi trên các nền tảng chạy service
	}
	return s.aead.Seal(nonce, nonce, []byte(plain), ad(userID, kind))
}

func (s *Service) open(userID, kind string, sealed []byte) (string, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n {
		return "", errors.New("jira: sealed token too short")
	}
	plain, err := s.aead.Open(nil, sealed[:n], sealed[n:], ad(userID, kind))
	return string(plain), err
}

// ad: dữ liệu gắn kèm khi mã hoá, để token của người này không giải được dưới tên người khác.
func ad(userID, kind string) []byte { return []byte("jira:" + userID + ":" + kind) }

// auth: token còn hạn của người dùng, làm mới khi sắp hết (force: làm mới luôn, sau khi Jira trả 401).
// Refresh token hết hiệu lực hoặc không giải mã được (đổi JIRA_TOKEN_KEY) thì xoá kết nối, trả ErrJiraNotConnected.
func (s *Service) auth(ctx context.Context, userID string, force bool) (domain.JiraAuth, error) {
	if !s.Enabled() {
		return domain.JiraAuth{}, domain.ErrJiraNotConfigured
	}
	l, err := s.d.Links.Get(ctx, userID)
	if domain.IsNotFound(err) {
		return domain.JiraAuth{}, domain.ErrJiraNotConnected
	}
	if err != nil {
		return domain.JiraAuth{}, err
	}
	now := s.d.Clock()
	if !force && now.Add(refreshBefore).Before(l.ExpiresAt) {
		if access, err := s.open(userID, "access", l.AccessToken); err == nil {
			return domain.JiraAuth{CloudID: l.CloudID, AccessToken: access}, nil
		}
	}
	refresh, err := s.open(userID, "refresh", l.RefreshToken)
	if err != nil {
		s.d.Log.WarnContext(ctx, "jira token cannot be decrypted, dropping link", "user_id", userID)
		return domain.JiraAuth{}, s.drop(ctx, userID)
	}
	t, err := s.d.Client.Refresh(ctx, refresh)
	if errors.Is(err, domain.ErrJiraNotConnected) {
		return domain.JiraAuth{}, s.drop(ctx, userID)
	}
	if err != nil {
		return domain.JiraAuth{}, err
	}
	next := l
	next.AccessToken, next.RefreshToken = s.seal(userID, "access", t.Access), s.seal(userID, "refresh", t.Refresh)
	next.ExpiresAt, next.UpdatedAt = t.ExpiresAt, now
	// Lời gọi khác làm mới cùng lúc thì giữ bản của nó; token vừa nhận vẫn dùng được.
	if _, err := s.d.Links.SwapTokens(ctx, next, l.RefreshToken); err != nil {
		return domain.JiraAuth{}, err
	}
	return domain.JiraAuth{CloudID: l.CloudID, AccessToken: t.Access}, nil
}

func (s *Service) drop(ctx context.Context, userID string) error {
	if err := s.d.Links.Delete(ctx, userID); err != nil {
		return err
	}
	return domain.ErrJiraNotConnected
}

// call chạy fn bằng token của người dùng; Jira trả 401 thì làm mới token một lần rồi thử lại.
func call[T any](ctx context.Context, s *Service, userID string, fn func(domain.JiraAuth) (T, error)) (T, error) {
	var zero T
	a, err := s.auth(ctx, userID, false)
	if err != nil {
		return zero, err
	}
	out, err := fn(a)
	if !errors.Is(err, domain.ErrJiraNotConnected) {
		return out, err
	}
	if a, err = s.auth(ctx, userID, true); err != nil {
		return zero, err
	}
	out, err = fn(a)
	if errors.Is(err, domain.ErrJiraNotConnected) {
		return zero, s.drop(ctx, userID)
	}
	return out, err
}

func do(ctx context.Context, s *Service, userID string, fn func(domain.JiraAuth) error) error {
	_, err := call(ctx, s, userID, func(a domain.JiraAuth) (struct{}, error) { return struct{}{}, fn(a) })
	return err
}

// Projects: các project Jira người dùng tạo được issue (để chọn khi gắn).
func (s *Service) Projects(ctx context.Context, actor domain.Actor) ([]domain.JiraProject, error) {
	return call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraProject, error) {
		return s.d.Client.Projects(ctx, a)
	})
}

// ---------- Gắn project ----------

// LinkProject gắn project ReqSentinel với project Jira (key rỗng = gỡ). Chỉ owner; key được kiểm bằng
// tài khoản Jira của chính owner.
func (s *Service) LinkProject(ctx context.Context, actor domain.Actor, projectID, key string, meta app.RequestMeta) error {
	if !s.Enabled() {
		return domain.ErrJiraNotConfigured
	}
	cur, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermManageProject)
	if err != nil {
		return err
	}
	key = strings.ToUpper(strings.TrimSpace(key))
	if key == "" {
		return domain.ErrJiraProjectRequired // mọi project phải gắn Jira: chỉ được đổi sang project Jira khác
	}
	if !domain.ValidJiraProjectKey(key) {
		return domain.Validation("invalid_jira_project_key", "Invalid Jira project key")
	}
	if cur.JiraProjectKey == nil || *cur.JiraProjectKey != key {
		// Hai project cùng gắn một project Jira thì đồng bộ thành viên của hai bên sẽ gỡ người của nhau.
		linked, err := s.d.Projects.LinkedJiraProjects(ctx)
		if err != nil {
			return err
		}
		if linked[key] {
			return domain.ErrJiraProjectInUse
		}
	}
	projects, err := s.Projects(ctx, actor)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(projects, func(p domain.JiraProject) bool { return p.Key == key })
	if i < 0 {
		return domain.ErrJiraProjectNotFound
	}
	// Đã gắn tay thì project Jira này không bị nhập thành project mới nữa.
	if projects[i].ID != "" {
		if _, err := s.d.Links.ClaimProject(ctx, projects[i].ID); err != nil {
			return err
		}
	}
	keyPtr := &key
	if err := s.d.Projects.SetJiraProject(ctx, projectID, keyPtr); err != nil {
		return err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.jira_link", "project", projectID,
		map[string]any{"jira_project_key": key}))
	s.silenceProject(ctx, s.adminOr(ctx, actor.ID), key)
	s.ensureWorkflow(ctx, s.adminOr(ctx, actor.ID), key)
	return nil
}

// ---------- Conflict ↔ issue Jira ----------

// IssueInfo: trạng thái hiện tại của issue Jira gắn với conflict, đọc bằng token của người xem.
func (s *Service) IssueInfo(ctx context.Context, actor domain.Actor, projectID, issueID string) (domain.JiraIssue, error) {
	if !s.Enabled() {
		return domain.JiraIssue{}, domain.ErrJiraNotConfigured
	}
	if _, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermView); err != nil {
		return domain.JiraIssue{}, err
	}
	iss, err := s.d.Issues.Get(ctx, projectID, issueID)
	if err != nil {
		return domain.JiraIssue{}, app.NotFoundAs(err, "conflict_not_found", "Conflict not found")
	}
	if iss.JiraIssueKey == nil {
		return domain.JiraIssue{}, domain.ErrJiraNotLinked
	}
	ji, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (domain.JiraIssue, error) {
		return s.d.Client.Issue(ctx, a, *iss.JiraIssueKey)
	})
	if err != nil {
		return ji, err
	}
	ji.URL = s.IssueURL(*iss.JiraIssueKey)
	for i := range ji.Subtasks {
		ji.Subtasks[i].URL = s.IssueURL(ji.Subtasks[i].Key)
	}
	// Bình luận đọc trực tiếp từ Jira (gồm cả bình luận chưa kéo về / bình luận trên Jira không có nội dung chữ).
	comments, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraComment, error) {
		return s.d.Client.Comments(ctx, a, *iss.JiraIssueKey)
	})
	if err != nil {
		s.d.Log.WarnContext(ctx, "jira comments read failed", "jira_key", *iss.JiraIssueKey, "err", err)
		comments = nil
	}
	if n := len(comments); n > maxShownComments {
		comments = comments[n-maxShownComments:]
	}
	ji.Comments = comments
	return ji, nil
}

// maxShownComments: số bình luận Jira mới nhất hiện cạnh conflict.
const maxShownComments = 30

// IssueForm: dữ liệu cho hộp thoại "Đẩy lên Jira": loại issue, độ ưu tiên, người nhận được, nội dung gợi ý.
func (s *Service) IssueForm(ctx context.Context, actor domain.Actor, projectID, issueID string) (domain.JiraIssueForm, error) {
	p, err := s.consoleProject(ctx, actor, projectID, domain.PermTriage)
	if err != nil {
		return domain.JiraIssueForm{}, err
	}
	iss, err := s.d.Issues.Get(ctx, projectID, issueID)
	if err != nil {
		return domain.JiraIssueForm{}, app.NotFoundAs(err, "conflict_not_found", "Conflict not found")
	}
	return s.form(ctx, actor, p, &iss)
}

// form: loại issue, độ ưu tiên, người nhận được (owner / editor đã kết nối Jira); iss khác nil thì điền sẵn nội dung
// và người nhận theo conflict.
func (s *Service) form(ctx context.Context, actor domain.Actor, p domain.Project, iss *domain.Issue) (domain.JiraIssueForm, error) {
	types, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraIssueType, error) {
		return s.d.Client.IssueTypes(ctx, a, *p.JiraProjectKey)
	})
	if err != nil {
		return domain.JiraIssueForm{}, err
	}
	priorities, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraPriority, error) {
		return s.d.Client.Priorities(ctx, a)
	})
	if err != nil { // không đọc được độ ưu tiên: vẫn tạo được issue, chỉ ẩn ô này
		s.d.Log.WarnContext(ctx, "jira priorities read failed", "err", err)
		priorities = []domain.JiraPriority{}
	}
	form := domain.JiraIssueForm{ProjectKey: *p.JiraProjectKey, IssueTypes: types, Priorities: priorities,
		Assignees: []domain.JiraIssueAssignee{}, IssueTypeID: pickIssueType(types)}
	if iss != nil {
		form.Summary, form.Description = Summary(*iss), s.description(*iss)
	}
	members, err := s.d.Members.List(ctx, p.ID)
	if err != nil {
		return domain.JiraIssueForm{}, err
	}
	for _, m := range members {
		if m.JiraConnected && m.Role.Can(domain.PermTriage) {
			name := m.FullName
			if strings.TrimSpace(name) == "" {
				name = m.Email
			}
			form.Assignees = append(form.Assignees, domain.JiraIssueAssignee{UserID: m.UserID, Name: name,
				AvatarURL: m.AvatarURL, AvatarUpdatedAt: m.AvatarUpdatedAt})
			if iss != nil && iss.AssigneeID != nil && *iss.AssigneeID == m.UserID {
				form.AssigneeID = m.UserID
			}
		}
	}
	return form, nil
}

// Push gắn conflict với Jira bằng tài khoản Jira của người bấm: existingKey rỗng thì tạo issue mới trong project
// Jira đã gắn, khác rỗng thì gắn với issue có sẵn.
// in khác nil: nội dung người dùng điền trong hộp thoại (loại issue, độ ưu tiên, người nhận, ngày, ước lượng...).
func (s *Service) Push(ctx context.Context, actor domain.Actor, projectID, issueID, existingKey string,
	in *domain.JiraIssueInput, meta app.RequestMeta) (domain.Issue, error) {
	if !s.Enabled() {
		return domain.Issue{}, domain.ErrJiraNotConfigured
	}
	p, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermTriage)
	if err != nil {
		return domain.Issue{}, err
	}
	iss, err := s.d.Issues.Get(ctx, projectID, issueID)
	if err != nil {
		return domain.Issue{}, app.NotFoundAs(err, "conflict_not_found", "Conflict not found")
	}
	if iss.JiraIssueKey != nil {
		return domain.Issue{}, domain.ErrJiraAlreadyLinked
	}

	var key string
	created := existingKey == ""
	if !created {
		key = strings.ToUpper(strings.TrimSpace(existingKey))
		if !domain.ValidJiraIssueKey(key) {
			return domain.Issue{}, domain.Validation("invalid_jira_issue_key", "Invalid Jira issue key")
		}
		if _, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (domain.JiraIssue, error) {
			return s.d.Client.Issue(ctx, a, key)
		}); err != nil {
			return domain.Issue{}, err
		}
	} else {
		if p.JiraProjectKey == nil {
			return domain.Issue{}, domain.ErrJiraProjectNotSet
		}
		if key, err = s.create(ctx, actor, *p.JiraProjectKey, iss, in); err != nil {
			return domain.Issue{}, err
		}
		// Người nhận chọn trong hộp thoại khác người đang xử lý conflict: giao luôn conflict, đứng tên người bấm
		// (trước khi gắn key, để không làm lại trên Jira; nếu để đồng bộ ngược tự làm thì sẽ thành "ai đó trên Jira").
		if in != nil && s.assigner != nil && !sameUser(iss.AssigneeID, in.AssigneeID) {
			upd := conflicts.UpdateInput{AssigneeSet: true}
			if in.AssigneeID != "" {
				id := in.AssigneeID
				upd.AssigneeID = &id
			}
			if _, _, err := s.assigner.Update(ctx, actor, projectID, issueID, upd, meta); err != nil {
				s.d.Log.WarnContext(ctx, "assign conflict after jira create failed", "issue_id", issueID, "err", err)
			}
		}
	}

	if err := s.link(ctx, actor, projectID, issueID, key, created, meta.IP, nil); err != nil {
		return domain.Issue{}, err
	}
	return s.d.Issues.Get(ctx, projectID, issueID)
}

// link ghi key issue Jira vào conflict kèm hoạt động "đã gắn Jira" và audit.
func (s *Service) link(ctx context.Context, actor domain.Actor, projectID, issueID, key string, created bool, ip string,
	extra map[string]any) error {
	err := s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.d.Issues.SetJiraKey(ctx, projectID, issueID, &key); err != nil {
			return err
		}
		return s.d.Issues.AddActivities(ctx, []domain.IssueActivity{
			s.activity(issueID, actor, domain.ActivityJiraLinked, nil, &key),
		})
	})
	if err != nil {
		if created {
			s.d.Log.WarnContext(ctx, "jira issue created but not linked", "jira_key", key, "issue_id", issueID, "err", err)
		}
		return err
	}
	detail := map[string]any{"jira_issue_key": key, "created": created}
	for k, v := range extra {
		detail[k] = v
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, ip, "conflict.jira_link", "conflict", issueID, detail))
	return nil
}

// create tạo issue Jira mô tả conflict, giao cho người được giao (nếu họ đã kết nối Jira), rồi chuyển trạng thái
// theo trạng thái conflict. form khác nil: người dùng đã chọn loại issue, độ ưu tiên, người nhận... trong hộp thoại.
func (s *Service) create(ctx context.Context, actor domain.Actor, projectKey string, iss domain.Issue,
	form *domain.JiraIssueInput) (string, error) {
	types, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraIssueType, error) {
		return s.d.Client.IssueTypes(ctx, a, projectKey)
	})
	if err != nil {
		return "", err
	}
	in := domain.JiraNewIssue{ProjectKey: projectKey, IssueTypeID: pickIssueType(types), Summary: Summary(iss),
		Description: s.description(iss), Labels: []string{"reqsentinel"}}
	if iss.AssigneeID != nil {
		if l, err := s.d.Links.Get(ctx, *iss.AssigneeID); err == nil {
			in.AssigneeID = l.AccountID
		}
	}
	if form != nil {
		if err := s.applyForm(ctx, actor, iss.ProjectID, types, *form, &in); err != nil {
			return "", err
		}
	}
	if in.IssueTypeID == "" {
		return "", domain.JiraRejected("no issue type available in project " + projectKey)
	}
	key, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (string, error) {
		return s.d.Client.CreateIssue(ctx, a, in)
	})
	if err != nil {
		return "", err
	}
	if iss.Status != domain.IssueTodo {
		if err := s.moveTo(ctx, actor.ID, key, iss.Status); err != nil {
			s.d.Log.WarnContext(ctx, "jira transition after create failed", "jira_key", key, "err", err)
		}
	}
	return key, nil
}

func sameUser(cur *string, id string) bool {
	if cur == nil {
		return id == ""
	}
	return *cur == id
}

// applyForm ghi nội dung người dùng điền vào issue sắp tạo. Trường không có trên màn hình tạo issue của loại đã chọn
// (vd ước lượng khi project tắt time tracking) thì bỏ qua thay vì để Jira từ chối cả issue.
func (s *Service) applyForm(ctx context.Context, actor domain.Actor, projectID string, types []domain.JiraIssueType,
	form domain.JiraIssueInput, in *domain.JiraNewIssue) error {
	form, err := form.Normalize()
	if err != nil {
		return err
	}
	if form.IssueTypeID != "" {
		i := slices.IndexFunc(types, func(t domain.JiraIssueType) bool { return t.ID == form.IssueTypeID })
		if i < 0 {
			return domain.Validation("invalid_jira_field", "This issue type is not available in the Jira project")
		}
		in.IssueTypeID = form.IssueTypeID
		if types[i].Subtask {
			if form.ParentKey == "" {
				return domain.Validation("jira_parent_required", "Choose the parent issue for a sub-task")
			}
			in.ParentKey = form.ParentKey
		}
	}
	if form.Summary != "" {
		in.Summary = form.Summary
	}
	if form.Description != "" {
		in.Description = form.Description
	}
	if form.DescriptionADF != nil {
		in.DescriptionADF = form.DescriptionADF
	}
	// Người nhận đúng như chọn trong hộp thoại; "Chưa giao" thì không gán.
	in.AssigneeID = ""
	if form.AssigneeID != "" {
		account, err := s.assigneeAccount(ctx, projectID, form.AssigneeID)
		if err != nil {
			return err
		}
		in.AssigneeID = account
	}
	if form.PriorityID == "" && form.DueDate == "" && form.StartDate == "" && form.Estimate == "" {
		return nil
	}
	fields, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (domain.JiraCreateFields, error) {
		return s.d.Client.CreateFields(ctx, a, in.ProjectKey, in.IssueTypeID)
	})
	if err != nil {
		return err
	}
	if fields.Priority {
		in.PriorityID = form.PriorityID
	}
	if fields.DueDate {
		in.DueDate = form.DueDate
	}
	if fields.StartDateField != "" {
		in.StartDate, in.StartDateField = form.StartDate, fields.StartDateField
	}
	if fields.TimeTracking {
		in.Estimate = form.Estimate
	}
	return nil
}

// assigneeAccount: tài khoản Jira của thành viên userID; họ phải xử lý được conflict và đã kết nối Jira.
func (s *Service) assigneeAccount(ctx context.Context, projectID, userID string) (string, error) {
	m, err := s.d.Members.Get(ctx, projectID, userID)
	if err != nil {
		return "", err
	}
	if m == nil || !m.Role.Can(domain.PermTriage) {
		return "", domain.Validation("invalid_assignee", "Assignee must be an owner or editor of this project")
	}
	l, err := s.d.Links.Get(ctx, userID)
	if domain.IsNotFound(err) {
		return "", domain.Validation("jira_assignee_not_connected", "This member has not connected Jira yet")
	}
	if err != nil {
		return "", err
	}
	return l.AccountID, nil
}

// CreateSubtask tạo subtask dưới issue Jira đã gắn với conflict (vd chia việc sửa xung đột cho nhiều người).
// Subtask chỉ nằm trên Jira; khung Jira của conflict đọc danh sách subtask từ Jira.
func (s *Service) CreateSubtask(ctx context.Context, actor domain.Actor, projectID, issueID string, form domain.JiraIssueInput,
	meta app.RequestMeta) (domain.JiraIssueRef, error) {
	if !s.Enabled() {
		return domain.JiraIssueRef{}, domain.ErrJiraNotConfigured
	}
	if _, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermTriage); err != nil {
		return domain.JiraIssueRef{}, err
	}
	iss, err := s.d.Issues.Get(ctx, projectID, issueID)
	if err != nil {
		return domain.JiraIssueRef{}, app.NotFoundAs(err, "conflict_not_found", "Conflict not found")
	}
	if iss.JiraIssueKey == nil {
		return domain.JiraIssueRef{}, domain.ErrJiraNotLinked
	}
	if strings.TrimSpace(form.Summary) == "" {
		return domain.JiraIssueRef{}, domain.Validation("jira_summary_required", "Summary is required")
	}
	parent := *iss.JiraIssueKey
	projectKey := parent[:strings.LastIndex(parent, "-")]
	types, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) ([]domain.JiraIssueType, error) {
		return s.d.Client.IssueTypes(ctx, a, projectKey)
	})
	if err != nil {
		return domain.JiraIssueRef{}, err
	}
	i := slices.IndexFunc(types, func(t domain.JiraIssueType) bool { return t.Subtask })
	if i < 0 {
		return domain.JiraIssueRef{}, domain.JiraRejected("no sub-task issue type in project " + projectKey)
	}
	form.IssueTypeID, form.ParentKey = types[i].ID, parent
	in := domain.JiraNewIssue{ProjectKey: projectKey, Labels: []string{"reqsentinel"}}
	if err := s.applyForm(ctx, actor, projectID, types, form, &in); err != nil {
		return domain.JiraIssueRef{}, err
	}
	key, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (string, error) {
		return s.d.Client.CreateIssue(ctx, a, in)
	})
	if err != nil {
		return domain.JiraIssueRef{}, err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "conflict.jira_subtask", "conflict", issueID,
		map[string]any{"jira_issue_key": key, "parent": parent}))
	return domain.JiraIssueRef{Key: key, Summary: in.Summary, URL: s.IssueURL(key)}, nil
}

// pickIssueType: ưu tiên Bug, rồi Task, rồi loại không phải subtask đầu tiên.
func pickIssueType(types []domain.JiraIssueType) string {
	for _, want := range []string{"bug", "task"} {
		for _, t := range types {
			if !t.Subtask && strings.EqualFold(t.Name, want) {
				return t.ID
			}
		}
	}
	for _, t := range types {
		if !t.Subtask {
			return t.ID
		}
	}
	return ""
}

// Summary: tiêu đề issue Jira (Jira giới hạn 255 ký tự).
func Summary(iss domain.Issue) string {
	parts := []string{}
	for _, v := range []*string{iss.Role, iss.Action, iss.Resource} {
		if v != nil && strings.TrimSpace(*v) != "" {
			parts = append(parts, strings.TrimSpace(*v))
		}
	}
	sum := "[ReqSentinel] " + string(iss.Type)
	if len(parts) > 0 {
		sum += ": " + strings.Join(parts, " / ")
	}
	return truncate(sum, 250)
}

func (s *Service) description(iss domain.Issue) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Conflict phát hiện bởi ReqSentinel (loại: %s).\n\n", iss.Type)
	fmt.Fprintf(&b, "Giải thích: %s\n", iss.Explanation)
	fmt.Fprintf(&b, "User story: %s\n", iss.StoryContent)
	if iss.EvidenceUSAC != nil {
		fmt.Fprintf(&b, "Bằng chứng trong user story / tiêu chí chấp nhận: %s\n", *iss.EvidenceUSAC)
	}
	if iss.EvidencePM != nil {
		fmt.Fprintf(&b, "Bằng chứng trong bảng phân quyền: %s\n", *iss.EvidencePM)
	}
	fmt.Fprintf(&b, "\nXem trên ReqSentinel: %s/projects/%s?tab=conflicts&issue=%s", s.d.WebURL, iss.ProjectID, iss.ID)
	return b.String()
}

// Unlink gỡ liên kết conflict với issue Jira (issue trên Jira giữ nguyên).
func (s *Service) Unlink(ctx context.Context, actor domain.Actor, projectID, issueID string, meta app.RequestMeta) (domain.Issue, error) {
	if _, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermTriage); err != nil {
		return domain.Issue{}, err
	}
	err := s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		iss, err := s.d.Issues.Get(ctx, projectID, issueID)
		if err != nil {
			return app.NotFoundAs(err, "conflict_not_found", "Conflict not found")
		}
		if iss.JiraIssueKey == nil {
			return domain.ErrJiraNotLinked
		}
		if err := s.d.Issues.SetJiraKey(ctx, projectID, issueID, nil); err != nil {
			return err
		}
		return s.d.Issues.AddActivities(ctx, []domain.IssueActivity{
			s.activity(issueID, actor, domain.ActivityJiraUnlinked, iss.JiraIssueKey, nil),
		})
	})
	if err != nil {
		return domain.Issue{}, err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "conflict.jira_unlink", "conflict", issueID, nil))
	return s.d.Issues.Get(ctx, projectID, issueID)
}

func (s *Service) activity(issueID string, actor domain.Actor, kind domain.ActivityKind, from, to *string) domain.IssueActivity {
	id, name := actor.ID, actor.DisplayName()
	return domain.IssueActivity{ID: s.d.NewID(), IssueID: issueID, ActorID: &id, ActorName: &name, Kind: kind,
		FromValue: from, ToValue: to, CreatedAt: s.d.Clock()}
}

// ---------- Đồng bộ thao tác sang Jira (gọi sau khi thao tác trên ReqSentinel đã lưu) ----------

// SyncUpdate làm lại trên Jira việc đổi trạng thái / giao việc, bằng tài khoản Jira của người thao tác.
// nil: không có gì để đồng bộ (chưa cấu hình, conflict chưa gắn Jira, không đổi gì).
func (s *Service) SyncUpdate(ctx context.Context, actor domain.Actor, iss domain.Issue, statusChanged, assigneeChanged bool) *domain.JiraSync {
	if !s.Enabled() || iss.JiraIssueKey == nil || (!statusChanged && !assigneeChanged) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	key := *iss.JiraIssueKey
	res := &domain.JiraSync{Status: domain.JiraSynced}
	if statusChanged {
		res = worse(res, s.result(ctx, s.moveTo(ctx, actor.ID, key, iss.Status)))
	}
	if assigneeChanged {
		account := ""
		if iss.AssigneeID != nil {
			l, err := s.d.Links.Get(ctx, *iss.AssigneeID)
			switch {
			case domain.IsNotFound(err):
				return worse(res, &domain.JiraSync{Status: domain.JiraSkipped, Reason: "jira_assignee_not_connected"})
			case err != nil:
				return worse(res, s.result(ctx, err))
			}
			account = l.AccountID
		}
		res = worse(res, s.result(ctx, do(ctx, s, actor.ID, func(a domain.JiraAuth) error {
			return s.d.Client.Assign(ctx, a, key, account)
		})))
	}
	return res
}

// SyncComment đăng bình luận lên issue Jira bằng tài khoản Jira của người bình luận, rồi ghi id bình luận Jira vào
// hoạt động (để đồng bộ ngược không kéo chính bình luận này về lần nữa).
func (s *Service) SyncComment(ctx context.Context, actor domain.Actor, iss domain.Issue, act domain.IssueActivity) *domain.JiraSync {
	if !s.Enabled() || iss.JiraIssueKey == nil || act.Body == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	id, err := call(ctx, s, actor.ID, func(a domain.JiraAuth) (string, error) {
		return s.d.Client.AddComment(ctx, a, *iss.JiraIssueKey, *act.Body)
	})
	if err == nil && id != "" {
		if err := s.d.Issues.SetActivityJiraComment(ctx, act.ID, id); err != nil {
			s.d.Log.WarnContext(ctx, "store jira comment id failed", "activity_id", act.ID, "err", err)
		}
	}
	return s.result(ctx, err)
}

// moveTo chuyển issue Jira sang nhóm trạng thái category (bỏ qua nếu đã ở nhóm đó).
func (s *Service) moveTo(ctx context.Context, userID, key string, want domain.IssueStatus) error {
	category := domain.JiraCategoryFor(want)
	return do(ctx, s, userID, func(a domain.JiraAuth) error {
		cur, err := s.d.Client.Issue(ctx, a, key)
		if err != nil {
			return err
		}
		if domain.JiraStatusIs(cur.Status, want) {
			return nil
		}
		ts, err := s.d.Client.Transitions(ctx, a, key)
		if err != nil {
			return err
		}
		// Ưu tiên trạng thái cùng tên; workflow không có thì chuyển theo nhóm trạng thái.
		for _, t := range ts {
			if domain.JiraStatusIs(t.To, want) {
				return s.d.Client.Transition(ctx, a, key, t.ID)
			}
		}
		if cur.Status.Category == category {
			return nil
		}
		for _, t := range ts {
			if t.To.Category == category {
				return s.d.Client.Transition(ctx, a, key, t.ID)
			}
		}
		return domain.JiraRejected("no workflow transition to '" + domain.JiraStatusName(want) + "' from " + cur.Status.Name)
	})
}

// result đổi lỗi đồng bộ thành JiraSync (người dùng chưa kết nối: bỏ qua, không phải lỗi).
func (s *Service) result(ctx context.Context, err error) *domain.JiraSync {
	if err == nil {
		return &domain.JiraSync{Status: domain.JiraSynced}
	}
	var de *domain.Error
	if errors.As(err, &de) {
		if errors.Is(err, domain.ErrJiraNotConnected) {
			return &domain.JiraSync{Status: domain.JiraSkipped, Reason: de.Code}
		}
		msg, _ := de.Params["message"].(string)
		return &domain.JiraSync{Status: domain.JiraFailed, Reason: de.Code, Message: msg}
	}
	s.d.Log.WarnContext(ctx, "jira sync failed", "err", err)
	return &domain.JiraSync{Status: domain.JiraFailed, Reason: "jira_unavailable"}
}

var severity = map[string]int{domain.JiraSynced: 0, domain.JiraSkipped: 1, domain.JiraFailed: 2}

func worse(a, b *domain.JiraSync) *domain.JiraSync {
	if severity[b.Status] > severity[a.Status] {
		return b
	}
	return a
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ---------- Đồng bộ ngược: thao tác làm trực tiếp trên Jira → ReqSentinel ----------
//
// Đọc Jira bằng tài khoản của một thành viên đã kết nối (ưu tiên owner) — chỉ ĐỌC. Thay đổi được ghi lại trên
// ReqSentinel đứng tên người đã làm trên Jira (map accountId → người dùng đã kết nối; chưa kết nối thì ghi tên Jira).
// Không đẩy ngược lên Jira nữa nên không lặp vô hạn: trạng thái / người giao đã khớp thì bỏ qua, bình luận đã có id
// Jira thì bỏ qua.

// PullAll nhập project mới tạo trên Jira, đồng bộ thành viên, rồi đồng bộ mọi conflict đang gắn Jira (worker gọi theo chu kỳ).
func (s *Service) PullAll(ctx context.Context) error {
	if err := s.PullProjects(ctx); err != nil && ctx.Err() == nil {
		s.d.Log.WarnContext(ctx, "jira project pull failed", "err", err)
	}
	if err := s.PullMembers(ctx); err != nil && ctx.Err() == nil {
		s.d.Log.WarnContext(ctx, "jira member pull failed", "err", err)
	}
	if !s.Enabled() || s.applier == nil {
		return nil
	}
	issues, err := s.d.Issues.ListJiraLinked(ctx)
	if err != nil {
		return err
	}
	byProject := map[string][]domain.Issue{}
	order := []string{}
	for _, iss := range issues {
		if _, ok := byProject[iss.ProjectID]; !ok {
			order = append(order, iss.ProjectID)
		}
		byProject[iss.ProjectID] = append(byProject[iss.ProjectID], iss)
	}
	for _, pid := range order {
		if err := s.pullProject(ctx, pid, byProject[pid]); err != nil && ctx.Err() == nil {
			s.d.Log.WarnContext(ctx, "jira pull failed", "project_id", pid, "err", err)
		}
	}
	return nil
}

// PullKey đồng bộ ngay các conflict gắn với issue Jira key (webhook của Jira gọi).
func (s *Service) PullKey(ctx context.Context, key string) error {
	if !s.Enabled() || s.applier == nil || !domain.ValidJiraIssueKey(key) {
		return nil
	}
	issues, err := s.d.Issues.FindByJiraKey(ctx, key)
	if err != nil {
		return err
	}
	for _, iss := range issues {
		if err := s.pullProject(ctx, iss.ProjectID, []domain.Issue{iss}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) pullProject(ctx context.Context, projectID string, issues []domain.Issue) error {
	reader, err := s.d.Links.ReaderForProject(ctx, projectID)
	if domain.IsNotFound(err) {
		if reader = s.systemUser(ctx); reader == "" {
			return nil // chưa ai trong project kết nối Jira
		}
		err = nil
	}
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(issues))
	for _, iss := range issues {
		keys = append(keys, *iss.JiraIssueKey)
	}
	states, err := call(ctx, s, reader, func(a domain.JiraAuth) ([]domain.JiraIssue, error) {
		return s.d.Client.SearchIssues(ctx, a, keys)
	})
	if err != nil {
		return err
	}
	byKey := make(map[string]domain.JiraIssue, len(states))
	for _, st := range states {
		byKey[st.Key] = st
	}
	for _, iss := range issues {
		st, ok := byKey[*iss.JiraIssueKey]
		if !ok || st.Updated.IsZero() {
			continue // issue bị xoá hoặc người đọc không còn quyền xem
		}
		if iss.JiraUpdatedAt != nil && !st.Updated.After(*iss.JiraUpdatedAt) {
			continue // Jira không có gì mới
		}
		if err := s.pullIssue(ctx, reader, iss, st); err != nil {
			s.d.Log.WarnContext(ctx, "jira pull issue failed", "jira_key", st.Key, "err", err)
		}
	}
	return nil
}

func (s *Service) pullIssue(ctx context.Context, reader string, iss domain.Issue, st domain.JiraIssue) error {
	key := st.Key
	ch := conflicts.ExternalChange{JiraUpdatedAt: st.Updated}

	// Trạng thái
	// Trên Jira chuyển gì cũng theo (workflow Jira là nơi quyết định), không áp luật chuyển của ReqSentinel.
	if want := domain.IssueStatusForJira(st.Status, iss.Status); want != iss.Status {
		ch.Status = &want
	}
	// Người được giao: so accountId Jira với tài khoản Jira của người đang được giao ở ReqSentinel
	current := ""
	if iss.AssigneeID != nil {
		if l, err := s.d.Links.Get(ctx, *iss.AssigneeID); err == nil {
			current = l.AccountID
		}
	}
	if st.AssigneeAccountID != current {
		if st.AssigneeAccountID == "" {
			ch.AssigneeSet = true
		} else if l, err := s.d.Links.GetByAccount(ctx, st.AssigneeAccountID); err == nil {
			ch.AssigneeSet, ch.AssigneeID = true, &l.UserID
		} // gán cho người chưa kết nối Jira với ReqSentinel: không biết là ai, bỏ qua
	}
	// Ai đã làm: mục mới nhất trong lịch sử Jira của từng trường
	if ch.Status != nil || ch.AssigneeSet {
		changes, err := call(ctx, s, reader, func(a domain.JiraAuth) ([]domain.JiraChange, error) {
			return s.d.Client.Changelog(ctx, a, key)
		})
		if err != nil {
			return err
		}
		for _, c := range changes {
			switch c.Field {
			case "status":
				ch.StatusBy = s.author(ctx, c.AuthorAccountID, c.AuthorName)
			case "assignee":
				ch.AssigneeBy = s.author(ctx, c.AuthorAccountID, c.AuthorName)
			}
		}
	}
	// Bình luận mới viết trên Jira (sau lúc gắn, chưa có ở ReqSentinel)
	comments, err := call(ctx, s, reader, func(a domain.JiraAuth) ([]domain.JiraComment, error) {
		return s.d.Client.Comments(ctx, a, key)
	})
	if err != nil {
		return err
	}
	known, err := s.d.Issues.JiraCommentIDs(ctx, iss.ID)
	if err != nil {
		return err
	}
	plain := map[string]string{} // chữ thường của bình luận mới (cho thông báo nhắc tên)
	for _, c := range comments {
		if known[c.ID] || (iss.JiraLinkedAt != nil && c.Created.Before(*iss.JiraLinkedAt)) {
			continue
		}
		plain[c.ID] = adfPlain(c.BodyADF)
		author := s.author(ctx, c.AuthorAccountID, c.AuthorName)
		authorID := ""
		if author.UserID != nil {
			authorID = *author.UserID
		}
		ch.Comments = append(ch.Comments, conflicts.ExternalComment{Author: author, Body: c.Body, JiraCommentID: c.ID,
			At: c.Created, Mentioned: s.mentionedMembers(ctx, iss.ProjectID, authorID, c.BodyADF)})
	}
	if err := s.applier.ApplyExternal(ctx, iss.ProjectID, iss.ID, ch); err != nil {
		return err
	}
	// Người được @nhắc trong bình luận mới (viết ở ReqSentinel hay thẳng trên Jira): báo "nhắc tên" như Jira.
	for _, c := range ch.Comments {
		if len(c.Mentioned) == 0 || s.d.Projects == nil {
			continue
		}
		p, err := s.d.Projects.Get(ctx, iss.ProjectID)
		if err != nil {
			return nil
		}
		actor := domain.Actor{Name: c.Author.Name}
		if c.Author.UserID != nil {
			actor.ID = *c.Author.UserID
		}
		s.taskEvent(ctx, domain.EventJiraTaskMentioned, actor, p, key, st.Summary, c.Mentioned,
			map[string]any{"comment": truncate(plain[c.JiraCommentID], 200)})
	}
	return nil
}

// author: người dùng ReqSentinel có tài khoản Jira này (nếu đã kết nối), kèm tên trên Jira.
func (s *Service) author(ctx context.Context, accountID, name string) conflicts.ExternalAuthor {
	a := conflicts.ExternalAuthor{Name: name}
	if accountID == "" {
		return a
	}
	if l, err := s.d.Links.GetByAccount(ctx, accountID); err == nil {
		id := l.UserID
		a.UserID = &id
	}
	return a
}

// rawJSON: ADF đã kiểm, gửi nguyên văn trong body JSON.
type rawJSON []byte

func (r rawJSON) MarshalJSON() ([]byte, error) { return r, nil }

// adfPlain: chữ thường của ADF (cho thông báo / email).
func adfPlain(raw []byte) string {
	var walk func(n map[string]any) string
	walk = func(n map[string]any) string {
		switch t, _ := n["type"].(string); t {
		case "text":
			s, _ := n["text"].(string)
			return s
		case "mention", "emoji": // @Tên, :smile: → chữ hiển thị (cách chữ sau, như nhãn trên Jira)
			a, _ := n["attrs"].(map[string]any)
			s, _ := a["text"].(string)
			return s + " "
		}
		var b strings.Builder
		kids, _ := n["content"].([]any)
		for _, k := range kids {
			if m, ok := k.(map[string]any); ok {
				b.WriteString(walk(m))
			}
		}
		switch n["type"] {
		case "paragraph", "heading", "listItem", "codeBlock", "blockquote":
			b.WriteString(" ")
		}
		return b.String()
	}
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil {
		return ""
	}
	return strings.Join(strings.Fields(walk(root)), " ")
}
