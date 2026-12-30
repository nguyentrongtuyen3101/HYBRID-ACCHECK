package auth

import (
	"context"
	"strings"
	"testing"
	"time"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

type fakeGoogle struct {
	user    domain.GoogleUser
	codeErr error
}

func (f *fakeGoogle) AuthorizeURL(state string) string { return "https://google/auth?state=" + state }
func (f *fakeGoogle) Exchange(_ context.Context, code string) (string, error) {
	if f.codeErr != nil {
		return "", f.codeErr
	}
	return "tok-" + code, nil
}
func (f *fakeGoogle) UserInfo(context.Context, string) (domain.GoogleUser, error) { return f.user, nil }

type fakeUsers struct {
	app.UserRepository
	byID    map[string]domain.User
	subject map[string]string // subject -> user id
	created int
}

func (f *fakeUsers) find(match func(domain.User) bool) (domain.User, error) {
	for _, u := range f.byID {
		if match(u) {
			return u, nil
		}
	}
	return domain.User{}, domain.ErrNotFound
}
func (f *fakeUsers) GetByEmail(_ context.Context, email string) (domain.User, error) {
	return f.find(func(u domain.User) bool { return u.Email == email })
}
func (f *fakeUsers) GetByExternalSubject(_ context.Context, sub string) (domain.User, error) {
	id, ok := f.subject[sub]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return f.byID[id], nil
}
func (f *fakeUsers) LinkExternalSubject(_ context.Context, id, sub string) (bool, error) {
	for s, uid := range f.subject {
		if uid == id && s != sub {
			return false, nil
		}
	}
	f.subject[sub] = id
	return true, nil
}
func (f *fakeUsers) Create(_ context.Context, u domain.User) (domain.User, error) {
	f.created++
	u.ID, u.Status = "new-user", domain.UserActive
	f.byID[u.ID] = u
	return u, nil
}
func (f *fakeUsers) TouchLastLogin(context.Context, string) error { return nil }
func (f *fakeUsers) SetGoogleAvatar(_ context.Context, id string, url *string) error {
	u := f.byID[id]
	u.AvatarURL = url
	f.byID[id] = u
	return nil
}

type fakeTokens struct{}

func (fakeTokens) Issue(id string, _ domain.SystemRole) (string, time.Time, error) {
	return "jwt-" + id, time.Unix(9999, 0), nil
}
func (fakeTokens) Verify(string) (string, error) { return "", nil }

type noAudit struct{}

func (noAudit) Record(context.Context, domain.AuditEntry) {}

type googleEnv struct {
	s     *Service
	g     *fakeGoogle
	users *fakeUsers
	now   time.Time
}

func newGoogleEnv(signup bool) *googleEnv {
	e := &googleEnv{g: &fakeGoogle{user: domain.GoogleUser{Subject: "g1", Email: "An@Example.com", EmailVerified: true, Name: "An"}},
		users: &fakeUsers{byID: map[string]domain.User{
			"u-an":  {ID: "u-an", Email: "an@example.com", Status: domain.UserActive},
			"u-off": {ID: "u-off", Email: "off@example.com", Status: domain.UserDisabled},
		}, subject: map[string]string{}}, now: time.Unix(1000, 0)}
	e.s = New(Deps{Users: e.users, Tokens: fakeTokens{}, Audit: noAudit{}, Google: e.g, StateKey: []byte("k"),
		AllowSignup: signup, Clock: func() time.Time { return e.now }})
	return e
}

func (e *googleEnv) login(t *testing.T) (Session, error) {
	t.Helper()
	u, state, err := e.s.GoogleStart()
	if err != nil || !strings.HasSuffix(u, state) {
		t.Fatalf("start: %v %q", err, u)
	}
	return e.s.GoogleLogin(context.Background(), "code", state, app.RequestMeta{})
}

func TestGoogleStateMustBeSignedAndFresh(t *testing.T) {
	e := newGoogleEnv(false)
	_, state, _ := e.s.GoogleStart()
	ctx := context.Background()
	bad := []string{"", "a.b", state[:len(state)-2] + "xx", strings.Replace(state, ".", ".9", 1)}
	for _, st := range bad {
		if _, err := e.s.GoogleLogin(ctx, "code", st, app.RequestMeta{}); err != domain.ErrGoogleLoginInvalid {
			t.Fatalf("state %q: %v", st, err)
		}
	}
	if _, err := e.s.GoogleLogin(ctx, "", state, app.RequestMeta{}); err != domain.ErrGoogleLoginInvalid {
		t.Fatalf("empty code: %v", err)
	}
	e.now = e.now.Add(googleStateTTL + time.Second)
	if _, err := e.s.GoogleLogin(ctx, "code", state, app.RequestMeta{}); err != domain.ErrGoogleLoginInvalid {
		t.Fatalf("expired: %v", err)
	}
	// khoá khác (máy chủ khác) không nhận state này
	other := New(Deps{Google: e.g, StateKey: []byte("other"), Clock: func() time.Time { return time.Unix(1000, 0) }})
	if _, err := other.GoogleLogin(ctx, "code", state, app.RequestMeta{}); err != domain.ErrGoogleLoginInvalid {
		t.Fatalf("other key: %v", err)
	}
}

func TestGoogleLinksByVerifiedEmailThenBySubject(t *testing.T) {
	e := newGoogleEnv(false)
	e.g.user.Picture = "https://lh3.googleusercontent.com/a/x"
	s, err := e.login(t)
	if a := e.users.byID["u-an"].AvatarURL; a == nil || *a != e.g.user.Picture || s.User.AvatarURL == nil {
		t.Fatalf("google avatar not stored: %v", a)
	}
	e.g.user.Picture = "http://insecure/x.png" // không phải https: giữ ảnh cũ
	if s, err = e.login(t); err != nil || *e.users.byID["u-an"].AvatarURL != "https://lh3.googleusercontent.com/a/x" {
		t.Fatalf("insecure picture accepted: %v", err)
	}
	if err != nil || s.User.ID != "u-an" || s.Token != "jwt-u-an" || e.users.subject["google:g1"] != "u-an" {
		t.Fatalf("first login: %+v %v %v", s, err, e.users.subject)
	}
	// Lần sau tìm theo sub, kể cả khi email Google đã đổi
	e.g.user.Email = "renamed@example.com"
	if s, err := e.login(t); err != nil || s.User.ID != "u-an" {
		t.Fatalf("by subject: %+v %v", s, err)
	}
	// Một tài khoản Google khác cùng email nhưng tài khoản đã gắn Google khác: từ chối
	e.g.user = domain.GoogleUser{Subject: "g2", Email: "an@example.com", EmailVerified: true}
	if _, err := e.login(t); err != domain.ErrGoogleAccountMismatch {
		t.Fatalf("mismatch: %v", err)
	}
}

func TestGoogleRejects(t *testing.T) {
	e := newGoogleEnv(false)
	e.g.user.EmailVerified = false
	if _, err := e.login(t); err != domain.ErrGoogleEmailUnverified {
		t.Fatalf("unverified: %v", err)
	}
	e.g.user = domain.GoogleUser{Subject: "g3", Email: "new@example.com", EmailVerified: true}
	if _, err := e.login(t); err != domain.ErrGoogleNotRegistered || e.users.created != 0 {
		t.Fatalf("signup off: %v", err)
	}
	e.g.user = domain.GoogleUser{Subject: "g4", Email: "off@example.com", EmailVerified: true}
	if _, err := e.login(t); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled: %v", err)
	}
	e.g.codeErr = domain.ErrGoogleLoginInvalid
	if _, err := e.login(t); err != domain.ErrGoogleLoginInvalid {
		t.Fatalf("bad code: %v", err)
	}
	if _, _, err := New(Deps{}).GoogleStart(); err != domain.ErrGoogleNotConfigured {
		t.Fatalf("not configured: %v", err)
	}
}

func TestGoogleSignupCreatesPasswordlessUser(t *testing.T) {
	e := newGoogleEnv(true)
	e.g.user = domain.GoogleUser{Subject: "g5", Email: "New@Example.com", EmailVerified: true, Name: "Mới"}
	s, err := e.login(t)
	if err != nil || s.User.ID != "new-user" || s.User.Email != "new@example.com" || s.User.PasswordHash != nil ||
		s.User.FullName != "Mới" || e.users.subject["google:g5"] != "new-user" {
		t.Fatalf("signup: %+v %v", s, err)
	}
}
