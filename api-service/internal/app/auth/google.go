package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// Đăng nhập bằng Google: web xin GoogleStart (URL trang chọn tài khoản Google + state), giữ state trong
// sessionStorage rồi mở trang đó; Google quay về /auth/google/callback của web kèm code, state; web so state rồi gửi
// GoogleLogin. State có chữ ký HMAC và hạn dùng, nên không giả được và không dùng lại được sau khi hết hạn.
//
// Ghép tài khoản: đã từng đăng nhập Google → theo "sub" của Google; chưa → theo email đã được Google xác minh (rồi
// gắn "sub" vào tài khoản đó). Chưa có tài khoản: được tự đăng ký (ALLOW_SIGNUP) thì tạo mới, không thì từ chối.

// googleStateTTL: hạn của state, từ lúc bấm nút tới lúc Google quay về.
const googleStateTTL = 10 * time.Minute

// GoogleEnabled: máy chủ đã cấu hình đăng nhập Google.
func (s *Service) GoogleEnabled() bool { return s.d.Google != nil }

// GoogleStart trả URL trang đăng nhập Google và state phải gửi lại ở GoogleLogin.
func (s *Service) GoogleStart() (authorizeURL, state string, err error) {
	if s.d.Google == nil {
		return "", "", domain.ErrGoogleNotConfigured
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(nonce) + "." +
		strconv.FormatInt(s.d.Clock().Add(googleStateTTL).Unix(), 10)
	state = payload + "." + s.signState(payload)
	return s.d.Google.AuthorizeURL(state), state, nil
}

func (s *Service) signState(payload string) string {
	m := hmac.New(sha256.New, s.d.StateKey)
	m.Write([]byte("google-login:" + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Service) checkState(state string) bool {
	parts := strings.Split(state, ".")
	if len(parts) != 3 || len(s.d.StateKey) == 0 {
		return false
	}
	payload := parts[0] + "." + parts[1]
	if !hmac.Equal([]byte(parts[2]), []byte(s.signState(payload))) {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	return err == nil && s.d.Clock().Unix() <= exp
}

// GoogleLogin đổi code của Google lấy phiên đăng nhập ReqSentinel.
func (s *Service) GoogleLogin(ctx context.Context, code, state string, meta app.RequestMeta) (Session, error) {
	if s.d.Google == nil {
		return Session{}, domain.ErrGoogleNotConfigured
	}
	if code == "" || len(code) > 4096 || !s.checkState(state) {
		return Session{}, domain.ErrGoogleLoginInvalid
	}
	token, err := s.d.Google.Exchange(ctx, code)
	if err != nil {
		return Session{}, err
	}
	gu, err := s.d.Google.UserInfo(ctx, token)
	if err != nil {
		return Session{}, err
	}
	email := domain.NormalizeEmail(gu.Email)
	if !gu.EmailVerified || domain.ValidateEmail(email) != nil {
		return Session{}, domain.ErrGoogleEmailUnverified
	}
	subject := domain.GoogleSubject(gu.Subject)
	u, err := s.d.Users.GetByExternalSubject(ctx, subject)
	if domain.IsNotFound(err) {
		u, err = s.googleAccount(ctx, email, gu.Name, subject, meta)
	}
	if err != nil {
		return Session{}, err
	}
	if !u.IsActive() {
		return Session{}, domain.Forbidden("account_disabled", "Account is disabled")
	}
	// Ảnh Google cập nhật mỗi lần đăng nhập; ảnh tự tải lên (nếu có) vẫn được ưu tiên khi hiển thị.
	if pic := domain.GoogleAvatarURL(gu.Picture); pic != nil && (u.AvatarURL == nil || *u.AvatarURL != *pic) {
		if err := s.d.Users.SetGoogleAvatar(ctx, u.ID, pic); err != nil {
			return Session{}, err
		}
		u.AvatarURL = pic
	}
	if err := s.d.Users.TouchLastLogin(ctx, u.ID); err != nil {
		return Session{}, err
	}
	now := s.d.Clock()
	u.LastLoginAt = &now
	actor := u.Actor()
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "auth.login", "user", u.ID, map[string]any{"method": "google"}))
	return s.session(u)
}

// googleAccount: tài khoản có email này (gắn Google vào), hoặc tạo mới nếu được tự đăng ký.
func (s *Service) googleAccount(ctx context.Context, email, name, subject string, meta app.RequestMeta) (domain.User, error) {
	u, err := s.d.Users.GetByEmail(ctx, email)
	switch {
	case domain.IsNotFound(err):
		if !s.d.AllowSignup {
			return domain.User{}, domain.ErrGoogleNotRegistered
		}
		// Không có mật khẩu: chỉ đăng nhập bằng Google, muốn có mật khẩu thì dùng "Quên mật khẩu".
		if u, err = s.d.Users.Create(ctx, domain.User{Email: email, Profile: domain.Profile{FullName: name},
			Role: domain.SystemRoleUser}); err != nil {
			return domain.User{}, err
		}
		actor := u.Actor()
		s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "auth.register", "user", u.ID, map[string]any{"method": "google"}))
	case err != nil:
		return domain.User{}, err
	}
	ok, err := s.d.Users.LinkExternalSubject(ctx, u.ID, subject)
	if err != nil {
		return domain.User{}, err
	}
	if !ok {
		return domain.User{}, domain.ErrGoogleAccountMismatch
	}
	return u, nil
}
