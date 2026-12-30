package http

import (
	"encoding/json"
	"net/http"
	"time"

	"reqsentinel/api/internal/domain"
)

// ---------- Màn issue Jira (danh sách, xem / sửa issue, bình luận, tạo task riêng) ----------

type jiraPersonDTO struct {
	AccountID string  `json:"account_id"`
	Name      string  `json:"name"`
	UserID    string  `json:"user_id,omitempty"`
	UserName  string  `json:"user_name,omitempty"`
	AvatarURL *string `json:"avatar_url,omitempty"`
}

func toJiraPersonDTO(p *domain.JiraPerson) *jiraPersonDTO {
	if p == nil {
		return nil
	}
	var avatar *string
	if p.UserID != "" {
		avatar = avatarURL(p.UserID, p.AvatarURL, p.AvatarUpdatedAt)
	}
	return &jiraPersonDTO{p.AccountID, p.Name, p.UserID, p.UserName, avatar}
}

type jiraIssueItemDTO struct {
	Key            string         `json:"key"`
	URL            string         `json:"url"`
	Summary        string         `json:"summary"`
	Status         string         `json:"status"`
	StatusCategory string         `json:"status_category"`
	IssueType      string         `json:"issue_type"`
	Subtask        bool           `json:"subtask"`
	Priority       string         `json:"priority"`
	Assignee       *jiraPersonDTO `json:"assignee"`
	DueDate        string         `json:"due_date"`
	ParentKey      string         `json:"parent_key"`
	Updated        time.Time      `json:"updated"`
	ConflictID     string         `json:"conflict_id"`
}

type jiraEditableDTO struct {
	Summary     bool `json:"summary"`
	Description bool `json:"description"`
	Priority    bool `json:"priority"`
	Assignee    bool `json:"assignee"`
	DueDate     bool `json:"due_date"`
	StartDate   bool `json:"start_date"`
	Estimate    bool `json:"estimate"`
}

type jiraIssueDetailDTO struct {
	Key              string             `json:"key"`
	URL              string             `json:"url"`
	Summary          string             `json:"summary"`
	Status           string             `json:"status"`
	StatusCategory   string             `json:"status_category"`
	IssueType        string             `json:"issue_type"`
	Subtask          bool               `json:"subtask"`
	Priority         *jiraOptionDTO     `json:"priority"`
	Priorities       []jiraOptionDTO    `json:"priorities"`
	Assignee         *jiraPersonDTO     `json:"assignee"`
	Reporter         *jiraPersonDTO     `json:"reporter"`
	Created          time.Time          `json:"created"`
	Updated          time.Time          `json:"updated"`
	DueDate          string             `json:"due_date"`
	StartDate        string             `json:"start_date"`
	OriginalEstimate string             `json:"original_estimate"`
	Description      json.RawMessage    `json:"description"`
	Parent           *jiraIssueRefDTO   `json:"parent"`
	Subtasks         []jiraIssueRefDTO  `json:"subtasks"`
	SubtaskItems     []jiraIssueItemDTO `json:"subtask_items"` // subtask đủ trường, sửa ngay trên dòng
	Editable         jiraEditableDTO    `json:"editable"`
	ConflictID       string             `json:"conflict_id"`
}

func toJiraIssueDetailDTO(d domain.JiraIssueDetail) jiraIssueDetailDTO {
	out := jiraIssueDetailDTO{Key: d.Key, URL: d.URL, Summary: d.Summary, Status: d.Status.Name,
		StatusCategory: d.Status.Category, IssueType: d.IssueType, Subtask: d.Subtask, Priorities: []jiraOptionDTO{},
		Assignee: toJiraPersonDTO(d.Assignee), Reporter: toJiraPersonDTO(d.Reporter), Created: d.Created, Updated: d.Updated,
		DueDate: d.DueDate, StartDate: d.StartDate, OriginalEstimate: d.OriginalEstimate, Subtasks: []jiraIssueRefDTO{},
		ConflictID: d.ConflictID, Description: json.RawMessage("null"),
		Editable: jiraEditableDTO{d.Editable.Summary, d.Editable.Description, d.Editable.Priority, d.Editable.Assignee,
			d.Editable.DueDate, d.Editable.StartDate, d.Editable.Estimate}}
	if len(d.Description) > 0 {
		out.Description = json.RawMessage(d.Description)
	}
	if d.Priority != nil {
		out.Priority = &jiraOptionDTO{d.Priority.ID, d.Priority.Name}
	}
	for _, p := range d.Priorities {
		out.Priorities = append(out.Priorities, jiraOptionDTO{p.ID, p.Name})
	}
	if d.Parent != nil {
		r := toJiraIssueRefDTO(*d.Parent)
		out.Parent = &r
	}
	for _, st := range d.Subtasks {
		out.Subtasks = append(out.Subtasks, toJiraIssueRefDTO(st))
	}
	out.SubtaskItems = make([]jiraIssueItemDTO, 0, len(d.Children))
	for _, c := range d.Children {
		out.SubtaskItems = append(out.SubtaskItems, toJiraIssueItemDTO(c))
	}
	return out
}

func toJiraIssueItemDTO(i domain.JiraIssueItem) jiraIssueItemDTO {
	return jiraIssueItemDTO{Key: i.Key, URL: i.URL, Summary: i.Summary, Status: i.Status.Name,
		StatusCategory: i.Status.Category, IssueType: i.IssueType, Subtask: i.Subtask, Priority: i.Priority,
		Assignee: toJiraPersonDTO(i.Assignee), DueDate: i.DueDate, ParentKey: i.ParentKey, Updated: i.Updated,
		ConflictID: i.ConflictID}
}

type jiraCommentDTO struct {
	ID        string            `json:"id"`
	Author    *jiraPersonDTO    `json:"author"`
	Body      json.RawMessage   `json:"body"`
	Created   time.Time         `json:"created"`
	Updated   time.Time         `json:"updated"`
	Reactions []jiraReactionDTO `json:"reactions"`
	ParentID  string            `json:"parent_id,omitempty"`
}

type jiraReactionDTO struct {
	Emoji string           `json:"emoji"`
	Users []jiraReactorDTO `json:"users"`
}

type jiraReactorDTO struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
}

func toJiraReactionsDTO(rs []domain.JiraReaction) []jiraReactionDTO {
	out := make([]jiraReactionDTO, 0, len(rs))
	for _, r := range rs {
		users := make([]jiraReactorDTO, 0, len(r.Users))
		for _, u := range r.Users {
			users = append(users, jiraReactorDTO{u.UserID, u.Name})
		}
		out = append(out, jiraReactionDTO{r.Emoji, users})
	}
	return out
}

// jiraIssueKeyPath: project id và key issue Jira trong URL.
func (s *Server) jiraIssueKeyPath(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	id, ok := pathID(w, r, "id", "project_not_found", "Project not found")
	if !ok {
		return "", "", false
	}
	key := r.PathValue("key")
	if !domain.ValidJiraIssueKey(key) {
		s.fail(w, r, domain.ErrJiraIssueNotFound)
		return "", "", false
	}
	return id, key, true
}

func (s *Server) jiraIssues(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id", "project_not_found", "Project not found")
	if !ok {
		return
	}
	items, err := s.Jira.ListIssues(r.Context(), actorFrom(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]jiraIssueItemDTO, 0, len(items))
	for _, i := range items {
		out = append(out, toJiraIssueItemDTO(i))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) jiraProjectForm(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id", "project_not_found", "Project not found")
	if !ok {
		return
	}
	f, err := s.Jira.ProjectForm(r.Context(), actorFrom(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJiraIssueFormDTO(f))
}

func (s *Server) createJiraTask(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id", "project_not_found", "Project not found")
	if !ok {
		return
	}
	var body jiraIssueInputDTO
	if !decodeJSON(w, r, &body) {
		return
	}
	ref, err := s.Jira.CreateTask(r.Context(), actorFrom(r), id, body.toDomain(), s.meta(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toJiraIssueRefDTO(ref))
}

func (s *Server) jiraIssueDetail(w http.ResponseWriter, r *http.Request) {
	id, key, ok := s.jiraIssueKeyPath(w, r)
	if !ok {
		return
	}
	d, err := s.Jira.IssueDetail(r.Context(), actorFrom(r), id, key)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJiraIssueDetailDTO(d))
}

func (s *Server) editJiraIssue(w http.ResponseWriter, r *http.Request) {
	id, key, ok := s.jiraIssueKeyPath(w, r)
	if !ok {
		return
	}
	var body struct {
		Summary     *string         `json:"summary"`
		Description json.RawMessage `json:"description"`
		PriorityID  *string         `json:"priority_id"`
		AssigneeID  *string         `json:"assignee_id"`
		StartDate   *string         `json:"start_date"`
		DueDate     *string         `json:"due_date"`
		Estimate    *string         `json:"estimate"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	e := domain.JiraIssueEdit{Summary: body.Summary, PriorityID: body.PriorityID, AssigneeID: body.AssigneeID,
		StartDate: body.StartDate, DueDate: body.DueDate, Estimate: body.Estimate}
	if len(body.Description) > 0 && string(body.Description) != "null" {
		e.Description = []byte(body.Description)
	}
	d, err := s.Jira.EditIssue(r.Context(), actorFrom(r), id, key, e, s.meta(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJiraIssueDetailDTO(d))
}

func (s *Server) jiraIssueTransitions(w http.ResponseWriter, r *http.Request) {
	id, key, ok := s.jiraIssueKeyPath(w, r)
	if !ok {
		return
	}
	ts, err := s.Jira.IssueTransitions(r.Context(), actorFrom(r), id, key)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	type tDTO struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		To             string `json:"to"`
		StatusCategory string `json:"status_category"`
	}
	out := make([]tDTO, 0, len(ts))
	for _, t := range ts {
		out = append(out, tDTO{t.ID, t.Name, t.To.Name, t.To.Category})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) transitionJiraIssue(w http.ResponseWriter, r *http.Request) {
	id, key, ok := s.jiraIssueKeyPath(w, r)
	if !ok {
		return
	}
	var body struct {
		TransitionID string `json:"transition_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	d, err := s.Jira.TransitionIssue(r.Context(), actorFrom(r), id, key, body.TransitionID, s.meta(r))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toJiraIssueDetailDTO(d))
}

func (s *Server) jiraIssueComments(w http.ResponseWriter, r *http.Request) {
	id, key, ok := s.jiraIssueKeyPath(w, r)
	if !ok {
		return
	}
	cs, err := s.Jira.IssueComments(r.Context(), actorFrom(r), id, key)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]jiraCommentDTO, 0, len(cs))
	for _, c := range cs {
		body := json.RawMessage("null")
		if len(c.BodyADF) > 0 {
			body = json.RawMessage(c.BodyADF)
		}
		out = append(out, jiraCommentDTO{c.ID, toJiraPersonDTO(c.Author), body, c.Created, c.Updated,
			toJiraReactionsDTO(c.Reactions), c.ParentID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) addJiraIssueComment(w http.ResponseWriter, r *http.Request) {
	id, key, ok := s.jiraIssueKeyPath(w, r)
	if !ok {
		return
	}
	var body struct {
		Body     json.RawMessage `json:"body"`
		ParentID string          `json:"parent_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.Jira.ReplyIssueComment(r.Context(), actorFrom(r), id, key, body.ParentID, []byte(body.Body),
		s.meta(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// jiraCommentPath: project id, key issue và id bình luận trong URL.
func (s *Server) jiraCommentPath(w http.ResponseWriter, r *http.Request) (string, string, string, bool) {
	id, key, ok := s.jiraIssueKeyPath(w, r)
	if !ok {
		return "", "", "", false
	}
	return id, key, r.PathValue("commentID"), true
}

func (s *Server) editJiraIssueComment(w http.ResponseWriter, r *http.Request) {
	id, key, cid, ok := s.jiraCommentPath(w, r)
	if !ok {
		return
	}
	var body struct {
		Body json.RawMessage `json:"body"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.Jira.EditIssueComment(r.Context(), actorFrom(r), id, key, cid, []byte(body.Body), s.meta(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteJiraIssueComment(w http.ResponseWriter, r *http.Request) {
	id, key, cid, ok := s.jiraCommentPath(w, r)
	if !ok {
		return
	}
	if err := s.Jira.DeleteIssueComment(r.Context(), actorFrom(r), id, key, cid, s.meta(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) toggleJiraReaction(w http.ResponseWriter, r *http.Request) {
	id, key, cid, ok := s.jiraCommentPath(w, r)
	if !ok {
		return
	}
	var body struct {
		Emoji string `json:"emoji"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	rs, err := s.Jira.ToggleReaction(r.Context(), actorFrom(r), id, key, cid, body.Emoji)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reactions": toJiraReactionsDTO(rs)})
}

type jiraMentionableDTO struct {
	UserID    string  `json:"user_id"`
	AccountID string  `json:"account_id"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatar_url"`
}

func (s *Server) jiraMentionable(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id", "project_not_found", "Project not found")
	if !ok {
		return
	}
	ms, err := s.Jira.Mentionable(r.Context(), actorFrom(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]jiraMentionableDTO, 0, len(ms))
	for _, m := range ms {
		out = append(out, jiraMentionableDTO{m.UserID, m.AccountID, m.Name, avatarURL(m.UserID, m.AvatarURL, m.AvatarUpdatedAt)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}
