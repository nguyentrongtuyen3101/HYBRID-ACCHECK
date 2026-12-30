package domain

import (
	"bytes"
	"image"
	_ "image/gif" // đăng ký bộ đọc ảnh cho image.DecodeConfig
	_ "image/jpeg"
	_ "image/png"
	"strings"
)

// Ảnh đại diện tự tải lên: PNG / JPEG / GIF / WebP, tối đa 2 MB và 4096×4096.
const (
	MaxAvatarBytes = 2 << 20
	maxAvatarSide  = 4096
)

var (
	ErrAvatarTooLarge = Validation("avatar_too_large", "Avatar must be at most 2 MB")
	ErrAvatarInvalid  = Validation("avatar_invalid", "Avatar must be a PNG, JPEG, GIF or WebP image")
	ErrAvatarNotFound = NotFound("avatar_not_found", "Avatar not found")
)

// ValidateAvatar kiểm tra nội dung đúng là ảnh (không tin phần mở rộng / Content-Type trình duyệt gửi)
// và trả Content-Type để phục vụ lại.
func ValidateAvatar(data []byte) (string, error) {
	if len(data) > MaxAvatarBytes {
		return "", ErrAvatarTooLarge
	}
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp", nil // thư viện chuẩn không đọc được WebP: chỉ kiểm tra chữ ký tệp
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxAvatarSide || cfg.Height > maxAvatarSide {
		return "", ErrAvatarInvalid
	}
	return "image/" + format, nil
}

// GoogleAvatarURL: chỉ nhận ảnh https (ảnh Google nằm ở lh3.googleusercontent.com…).
func GoogleAvatarURL(picture string) *string {
	if !strings.HasPrefix(picture, "https://") || len(picture) > 2048 {
		return nil
	}
	return &picture
}
