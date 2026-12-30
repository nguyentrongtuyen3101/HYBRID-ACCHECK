package http

import (
	"errors"
	"io"
	"net/http"

	"reqsentinel/api/internal/domain"
)

// ---------- Ảnh đại diện ----------

// uploadAvatar: PUT /auth/me/avatar, multipart trường "file".
func (s *Server) uploadAvatar(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domain.MaxAvatarBytes+64<<10)
	file, _, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.fail(w, r, domain.ErrAvatarTooLarge)
			return
		}
		writeDetail(w, http.StatusBadRequest, "file_missing", "Missing file (max 2MB)")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, domain.MaxAvatarBytes+1))
	if err != nil {
		s.fail(w, r, domain.ErrAvatarTooLarge)
		return
	}
	u, err := s.Auth.UploadAvatar(r.Context(), actorFrom(r), data)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUserDTO(u))
}

func (s *Server) deleteAvatar(w http.ResponseWriter, r *http.Request) {
	u, err := s.Auth.DeleteAvatar(r.Context(), actorFrom(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUserDTO(u))
}

// avatar: GET /users/{id}/avatar, công khai (thẻ <img> không gửi được token; id là UUID khó đoán).
// URL có ?v=<thời điểm tải lên> nên cho trình duyệt giữ lâu.
func (s *Server) avatar(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validUUID(id) {
		s.fail(w, r, domain.ErrAvatarNotFound)
		return
	}
	contentType, data, err := s.Auth.Avatar(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(data)
}
