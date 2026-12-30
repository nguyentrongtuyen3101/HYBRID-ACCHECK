package domain

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func pngOf(w, h int) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

func TestValidateAvatar(t *testing.T) {
	if ct, err := ValidateAvatar(pngOf(64, 64)); err != nil || ct != "image/png" {
		t.Fatalf("png: %q %v", ct, err)
	}
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), make([]byte, 20)...)
	if ct, err := ValidateAvatar(webp); err != nil || ct != "image/webp" {
		t.Fatalf("webp: %q %v", ct, err)
	}
	for name, data := range map[string][]byte{
		"html":     []byte("<html><script>alert(1)</script></html>"),
		"svg":      []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
		"empty":    nil,
		"too wide": pngOf(5000, 1),
	} {
		if _, err := ValidateAvatar(data); err != ErrAvatarInvalid {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := ValidateAvatar(make([]byte, MaxAvatarBytes+1)); err != ErrAvatarTooLarge {
		t.Fatalf("too large: %v", err)
	}
	if GoogleAvatarURL("javascript:alert(1)") != nil || GoogleAvatarURL("https://lh3.googleusercontent.com/a") == nil {
		t.Fatal("google avatar url check")
	}
}
