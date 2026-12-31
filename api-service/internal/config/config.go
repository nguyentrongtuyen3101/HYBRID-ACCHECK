// Package config đọc cấu hình từ biến môi trường (và file .env nếu có).
package config

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppName    string
	AppVersion string
	Port       string
	LogLevel   string

	DatabaseURL string

	JWTSecret   string
	TokenTTL    time.Duration
	AllowSignup bool

	// Admin đầu tiên được tạo khi DB chưa có admin nào.
	AdminEmail    string
	AdminPassword string
	AdminName     string

	MLServiceURL   string
	MLServiceToken string
	// MLServiceBearer: token gửi kèm "Authorization: Bearer" (ML đặt trên Hugging Face Space private)
	MLServiceBearer string
	MLTimeout       time.Duration

	// URL của web-app, dùng để tạo link trong email (mời thành viên, reset mật khẩu)
	WebURL string
	// Để trống = không đẩy sự kiện sang notification service (sự kiện vẫn nằm trong outbox)
	RabbitMQURL string
	// Số worker chạy job phân tích cả project
	JobWorkers int

	CORSAllowedOrigins []string
	// TrustProxy: lấy IP client từ X-Real-IP (khi chạy sau nginx của web-app).
	TrustProxy bool

	// Jira Cloud (OAuth 2.0 3LO, mỗi người dùng tự kết nối). JiraSiteURL trống = tắt tích hợp.
	JiraSiteURL      string
	JiraAuthURL      string
	JiraAPIURL       string
	JiraClientID     string
	JiraClientSecret string
	JiraRedirectURL  string
	JiraTokenKey     []byte // 32 byte, giải từ base64 JIRA_TOKEN_KEY
	// Đồng bộ ngược Jira → ReqSentinel: chu kỳ đọc Jira (0 = tắt), secret của webhook Jira (trống = tắt webhook)
	JiraSyncInterval  time.Duration
	JiraWebhookSecret string

	// Đăng nhập bằng Google (OAuth 2.0). GoogleClientID trống = tắt.
	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURL  string
	GoogleAuthURL      string
	GoogleTokenURL     string
	GoogleUserInfoURL  string
}

func Load() (Config, error) {
	loadDotEnv(".env")

	var err error
	cfg := Config{
		AppName:            env("APP_NAME", "ReqSentinel API"),
		AppVersion:         env("APP_VERSION", "0.2.0"),
		Port:               env("PORT", "8000"),
		LogLevel:           env("LOG_LEVEL", "INFO"),
		DatabaseURL:        normalizeDatabaseURL(env("DATABASE_URL", "")),
		JWTSecret:          env("JWT_SECRET", ""),
		AllowSignup:        envBool("ALLOW_SIGNUP", true),
		AdminEmail:         env("ADMIN_EMAIL", ""),
		AdminPassword:      env("ADMIN_PASSWORD", ""),
		AdminName:          env("ADMIN_NAME", "Administrator"),
		MLServiceURL:       strings.TrimRight(env("ML_SERVICE_URL", "http://localhost:8001"), "/"),
		MLServiceToken:     env("ML_SERVICE_TOKEN", ""),
		MLServiceBearer:    env("ML_SERVICE_BEARER", ""),
		CORSAllowedOrigins: splitList(env("CORS_ALLOWED_ORIGINS", "")),
		TrustProxy:         envBool("TRUST_PROXY", false),
		WebURL:             strings.TrimRight(env("WEB_URL", "http://localhost:5173"), "/"),
		RabbitMQURL:        env("RABBITMQ_URL", ""),
	}
	if err := loadGoogle(&cfg); err != nil {
		return cfg, err
	}
	if err := loadJira(&cfg); err != nil {
		return cfg, err
	}
	if cfg.JobWorkers, err = strconv.Atoi(env("JOB_WORKERS", "1")); err != nil || cfg.JobWorkers < 1 {
		return cfg, errors.New("JOB_WORKERS must be a positive integer")
	}

	if cfg.TokenTTL, err = time.ParseDuration(env("TOKEN_TTL", "24h")); err != nil {
		return cfg, fmt.Errorf("TOKEN_TTL: %w", err)
	}
	if cfg.MLTimeout, err = time.ParseDuration(env("ML_TIMEOUT", "120s")); err != nil {
		return cfg, fmt.Errorf("ML_TIMEOUT: %w", err)
	}
	if cfg.DatabaseURL == "" {
		return cfg, errors.New("DATABASE_URL is required")
	}
	if len(cfg.JWTSecret) < 32 {
		return cfg, errors.New("JWT_SECRET is required and must be at least 32 characters")
	}
	return cfg, nil
}

// loadJira đọc cấu hình Jira; JIRA_SITE_URL trống thì tắt tích hợp, có thì bắt buộc đủ các biến còn lại.
func loadJira(cfg *Config) error {
	cfg.JiraSiteURL = strings.TrimRight(env("JIRA_SITE_URL", ""), "/")
	if cfg.JiraSiteURL == "" {
		return nil
	}
	cfg.JiraAuthURL = env("JIRA_AUTH_URL", "https://auth.atlassian.com")
	cfg.JiraAPIURL = env("JIRA_API_URL", "https://api.atlassian.com")
	cfg.JiraClientID = env("JIRA_CLIENT_ID", "")
	cfg.JiraClientSecret = env("JIRA_CLIENT_SECRET", "")
	cfg.JiraRedirectURL = env("JIRA_REDIRECT_URL", cfg.WebURL+"/jira/callback")
	if cfg.JiraClientID == "" || cfg.JiraClientSecret == "" {
		return errors.New("JIRA_SITE_URL is set: JIRA_CLIENT_ID and JIRA_CLIENT_SECRET are required")
	}
	key, err := base64.StdEncoding.DecodeString(env("JIRA_TOKEN_KEY", ""))
	if err != nil || len(key) != 32 {
		return errors.New("JIRA_SITE_URL is set: JIRA_TOKEN_KEY must be 32 random bytes in base64 (openssl rand -base64 32)")
	}
	cfg.JiraTokenKey = key
	if cfg.JiraSyncInterval, err = time.ParseDuration(env("JIRA_SYNC_INTERVAL", "60s")); err != nil || cfg.JiraSyncInterval < 0 {
		return errors.New("JIRA_SYNC_INTERVAL must be a duration like 60s (0 = off)")
	}
	cfg.JiraWebhookSecret = env("JIRA_WEBHOOK_SECRET", "")
	return nil
}

// loadGoogle đọc cấu hình đăng nhập Google; GOOGLE_CLIENT_ID trống thì tắt.
func loadGoogle(cfg *Config) error {
	cfg.GoogleClientID = env("GOOGLE_CLIENT_ID", "")
	if cfg.GoogleClientID == "" {
		return nil
	}
	cfg.GoogleClientSecret = env("GOOGLE_CLIENT_SECRET", "")
	if cfg.GoogleClientSecret == "" {
		return errors.New("GOOGLE_CLIENT_ID is set: GOOGLE_CLIENT_SECRET is required")
	}
	cfg.GoogleRedirectURL = env("GOOGLE_REDIRECT_URL", cfg.WebURL+"/auth/google/callback")
	cfg.GoogleAuthURL = env("GOOGLE_AUTH_URL", "https://accounts.google.com/o/oauth2/v2/auth")
	cfg.GoogleTokenURL = env("GOOGLE_TOKEN_URL", "https://oauth2.googleapis.com/token")
	cfg.GoogleUserInfoURL = env("GOOGLE_USERINFO_URL", "https://openidconnect.googleapis.com/v1/userinfo")
	return nil
}

// normalizeDatabaseURL cho phép dùng lại DATABASE_URL kiểu SQLAlchemy
// (postgresql+asyncpg://...) từ bản Python cũ.
func normalizeDatabaseURL(u string) string {
	for _, prefix := range []string{"postgresql+asyncpg://", "postgresql+psycopg2://", "postgresql+psycopg://"} {
		if strings.HasPrefix(u, prefix) {
			return "postgres://" + strings.TrimPrefix(u, prefix)
		}
	}
	return u
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// loadDotEnv nạp KEY=VALUE từ file; không ghi đè biến đã có trong môi trường.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		if _, exists := os.LookupEnv(key); !exists {
			os.Setenv(key, val)
		}
	}
}
