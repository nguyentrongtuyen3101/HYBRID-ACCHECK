package http

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"reqsentinel/api/internal/domain"
)

// ---------- Kết nối tài khoản Jira của người đang đăng nhập ----------

func (s *Server) jiraConnection(w http.ResponseWriter, r *http.Request) {
	c, err := s.Jira.Status(r.Context(), actorFrom(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJiraConnectionDTO(c))
}

func (s *Server) jiraConnectStart(w http.ResponseWriter, r *http.Request) {
	u, state, err := s.Jira.Start(r.Context(), actorFrom(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"authorize_url": u, "state": state})
}

func (s *Server) jiraConnectComplete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	c, err := s.Jira.Complete(r.Context(), actorFrom(r), body.Code, body.State, s.meta(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJiraConnectionDTO(c))
}

func (s *Server) jiraDisconnect(w http.ResponseWriter, r *http.Request) {
	if err := s.Jira.Disconnect(r.Context(), actorFrom(r), s.meta(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) jiraProjects(w http.ResponseWriter, r *http.Request) {
	items, err := s.Jira.Projects(r.Context(), actorFrom(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mapSlice(items, toJiraProjectDTO))
}

// ---------- Project ↔ project Jira ----------

func (s *Server) linkJiraProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id", "project_not_found", "Project not found")
	if !ok {
		return
	}
	var body struct {
		ProjectKey string `json:"project_key"` // rỗng = gỡ
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.Jira.LinkProject(r.Context(), actorFrom(r), id, body.ProjectKey, s.meta(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// createJiraProject: tạo project Jira mới cho dự án đã có rồi gắn luôn.
func (s *Server) createJiraProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id", "project_not_found", "Project not found")
	if !ok {
		return
	}
	key, sync, err := s.Jira.CreateForProject(r.Context(), actorFrom(r), id, s.meta(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var k *string
	if key != "" {
		k = &key
	}
	writeJSON(w, http.StatusOK, struct {
		Key      *string          `json:"jira_project_key"`
		JiraSync *domain.JiraSync `json:"jira_sync"`
	}{k, sync})
}

// setJiraAutoPush bật / tắt tự đẩy xung đột mới lên Jira.
func (s *Server) setJiraAutoPush(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id", "project_not_found", "Project not found")
	if !ok {
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.Jira.SetAutoPush(r.Context(), actorFrom(r), id, body.Enabled, s.meta(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- Conflict ↔ issue Jira ----------

func (s *Server) jiraIssueInfo(w http.ResponseWriter, r *http.Request) {
	id, issueID, ok := s.issuePath(w, r)
	if !ok {
		return
	}
	ji, err := s.Jira.IssueInfo(r.Context(), actorFrom(r), id, issueID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJiraIssueDTO(ji))
}

func (s *Server) pushToJira(w http.ResponseWriter, r *http.Request) {
	id, issueID, ok := s.issuePath(w, r)
	if !ok {
		return
	}
	var body struct {
		IssueKey string             `json:"issue_key"` // rỗng = tạo issue mới
		Fields   *jiraIssueInputDTO `json:"fields"`    // nội dung hộp thoại tạo issue (không có = mặc định)
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &body) {
		return
	}
	var in *domain.JiraIssueInput
	if body.Fields != nil {
		v := body.Fields.toDomain()
		in = &v
	}
	iss, err := s.Jira.Push(r.Context(), actorFrom(r), id, issueID, body.IssueKey, in, s.meta(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueDTO(iss))
}

func (s *Server) jiraIssueForm(w http.ResponseWriter, r *http.Request) {
	id, issueID, ok := s.issuePath(w, r)
	if !ok {
		return
	}
	f, err := s.Jira.IssueForm(r.Context(), actorFrom(r), id, issueID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJiraIssueFormDTO(f))
}

func (s *Server) createJiraSubtask(w http.ResponseWriter, r *http.Request) {
	id, issueID, ok := s.issuePath(w, r)
	if !ok {
		return
	}
	var body jiraIssueInputDTO
	if !decodeJSON(w, r, &body) {
		return
	}
	ref, err := s.Jira.CreateSubtask(r.Context(), actorFrom(r), id, issueID, body.toDomain(), s.meta(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toJiraIssueRefDTO(ref))
}

func (s *Server) unlinkJira(w http.ResponseWriter, r *http.Request) {
	id, issueID, ok := s.issuePath(w, r)
	if !ok {
		return
	}
	iss, err := s.Jira.Unlink(r.Context(), actorFrom(r), id, issueID, s.meta(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toIssueDTO(iss))
}

func (s *Server) issuePath(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	id, ok := pathID(w, r, "id", "project_not_found", "Project not found")
	if !ok {
		return "", "", false
	}
	issueID, ok := pathID(w, r, "issueID", "conflict_not_found", "Conflict not found")
	return id, issueID, ok
}

// jiraWebhook: Jira gọi khi issue/bình luận thay đổi hoặc có project mới (project_created) (webhook tạo ở Jira: Settings → System → WebHooks, có Secret).
// Chỉ dùng làm tín hiệu "issue X vừa đổi": dữ liệu vẫn đọc lại từ Jira bằng token của thành viên, không tin payload.
func (s *Server) jiraWebhook(w http.ResponseWriter, r *http.Request) {
	if s.cfg.JiraWebhookSecret == "" || !s.Jira.Enabled() {
		writeDetail(w, http.StatusNotFound, "not_found", "Not found")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBody))
	if err != nil {
		writeDetail(w, http.StatusBadRequest, "invalid_body", "Cannot read body")
		return
	}
	mac := hmac.New(sha256.New, []byte(s.cfg.JiraWebhookSecret))
	mac.Write(raw)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(r.Header.Get("X-Hub-Signature")), []byte(want)) {
		writeDetail(w, http.StatusUnauthorized, "invalid_signature", "Invalid webhook signature")
		return
	}
	var body struct {
		WebhookEvent string `json:"webhookEvent"`
		Issue        struct {
			Key string `json:"key"`
		} `json:"issue"`
	}
	if json.Unmarshal(raw, &body) != nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var pull func(context.Context) error
	switch {
	case body.WebhookEvent == "project_created":
		pull = s.Jira.PullProjects
	case body.Issue.Key != "":
		pull = func(ctx context.Context) error { return s.Jira.PullKey(ctx, body.Issue.Key) }
	default:
		w.WriteHeader(http.StatusAccepted)
		return
	}
	// Trả lời Jira ngay, đồng bộ chạy nền.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
	go func() {
		defer cancel()
		if err := pull(ctx); err != nil {
			s.log.Warn("jira webhook pull failed", "event", body.WebhookEvent, "jira_key", body.Issue.Key, "err", err)
		}
	}()
	w.WriteHeader(http.StatusAccepted)
}
