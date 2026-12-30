-- Ảnh đại diện: ảnh Google (lấy lúc đăng nhập Google) hoặc ảnh tự tải lên (ưu tiên hơn).
ALTER TABLE users ADD COLUMN IF NOT EXISTS avatar_url text;               -- ảnh tài khoản Google
ALTER TABLE users ADD COLUMN IF NOT EXISTS avatar_updated_at timestamptz; -- có ảnh tự tải lên (dùng làm phiên bản URL)

CREATE TABLE IF NOT EXISTS user_avatars (
    user_id      uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    content_type text  NOT NULL,
    data         bytea NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
