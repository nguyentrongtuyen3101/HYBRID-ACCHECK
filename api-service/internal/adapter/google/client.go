// Package google: đăng nhập bằng tài khoản Google (OAuth 2.0 / OpenID Connect, luồng authorization code).
package google

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"reqsentinel/api/internal/domain"
)

// Scopes: chỉ xin định danh và email (không đọc Gmail, Drive...).
const Scopes = "openid email profile"

type Config struct {
	ClientID     string // GOOGLE_CLIENT_ID
	ClientSecret string // GOOGLE_CLIENT_SECRET
	RedirectURL  string // GOOGLE_REDIRECT_URL, mặc định {WEB_URL}/auth/google/callback
	AuthURL      string // https://accounts.google.com/o/oauth2/v2/auth
	TokenURL     string // https://oauth2.googleapis.com/token
	UserInfoURL  string // https://openidconnect.googleapis.com/v1/userinfo
}

type Client struct {
	cfg Config
	hc  *http.Client
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, hc: &http.Client{Timeout: 15 * time.Second}}
}

// AuthorizeURL: trang chọn tài khoản / đồng ý của Google.
func (c *Client) AuthorizeURL(state string) string {
	q := url.Values{
		"client_id":     {c.cfg.ClientID},
		"redirect_uri":  {c.cfg.RedirectURL},
		"response_type": {"code"},
		"scope":         {Scopes},
		"state":         {state},
		"prompt":        {"select_account"},
	}
	return c.cfg.AuthURL + "?" + q.Encode()
}

// Exchange đổi code lấy access token.
func (c *Client) Exchange(ctx context.Context, code string) (string, error) {
	form := url.Values{
		"code":          {code},
		"client_id":     {c.cfg.ClientID},
		"client_secret": {c.cfg.ClientSecret},
		"redirect_uri":  {c.cfg.RedirectURL},
		"grant_type":    {"authorization_code"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var out struct {
		AccessToken string `json:"access_token"`
	}
	status, err := c.do(req, &out)
	switch {
	case err != nil:
		return "", err
	case status == http.StatusBadRequest || status == http.StatusUnauthorized:
		return "", domain.ErrGoogleLoginInvalid // code hết hạn / đã dùng / sai redirect
	case status != http.StatusOK || out.AccessToken == "":
		return "", fmt.Errorf("%w: token %d", domain.ErrGoogleUnavailable, status)
	}
	return out.AccessToken, nil
}

// UserInfo: định danh (sub), email và tên của tài khoản Google.
func (c *Client) UserInfo(ctx context.Context, accessToken string) (domain.GoogleUser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.UserInfoURL, nil)
	if err != nil {
		return domain.GoogleUser{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	var out struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	status, err := c.do(req, &out)
	switch {
	case err != nil:
		return domain.GoogleUser{}, err
	case status == http.StatusUnauthorized:
		return domain.GoogleUser{}, domain.ErrGoogleLoginInvalid
	case status != http.StatusOK || out.Sub == "":
		return domain.GoogleUser{}, fmt.Errorf("%w: userinfo %d", domain.ErrGoogleUnavailable, status)
	}
	return domain.GoogleUser{Subject: out.Sub, Email: out.Email, EmailVerified: out.EmailVerified, Name: out.Name,
		Picture: out.Picture}, nil
}

func (c *Client) do(req *http.Request, out any) (int, error) {
	res, err := c.hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", domain.ErrGoogleUnavailable, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return 0, fmt.Errorf("%w: %w", domain.ErrGoogleUnavailable, err)
	}
	if res.StatusCode == http.StatusOK && json.Unmarshal(raw, out) != nil {
		return 0, fmt.Errorf("%w: invalid response", domain.ErrGoogleUnavailable)
	}
	return res.StatusCode, nil
}
