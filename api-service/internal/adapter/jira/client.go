// Package jira hiện thực app.JiraClient: OAuth 2.0 (3LO) của Atlassian và Jira Cloud REST API v3, gọi bằng
// token của từng người dùng. URL của Atlassian lấy từ cấu hình (JIRA_AUTH_URL, JIRA_API_URL) để test được.
package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// Scopes: đọc/ghi issue (tạo, bình luận, chuyển trạng thái, giao việc), đọc người dùng, tạo project và thêm người vào
// vai trò project (manage:jira-configuration), gỡ người khỏi vai trò project (manage:jira-project), báo tài khoản đang
// lưu dữ liệu cá nhân (report:personal-data), offline_access để có refresh token. Khai đúng các scope này ở ứng dụng
// OAuth trên developer.atlassian.com.
const Scopes = "read:jira-work write:jira-work read:jira-user manage:jira-configuration manage:jira-project " +
	"report:personal-data offline_access"

type Config struct {
	SiteURL      string // JIRA_SITE_URL, vd https://reqsentinel.atlassian.net
	AuthURL      string // JIRA_AUTH_URL, mặc định https://auth.atlassian.com
	APIURL       string // JIRA_API_URL, mặc định https://api.atlassian.com
	ClientID     string
	ClientSecret string
	RedirectURL  string // {WEB_URL}/jira/callback, khai ở ứng dụng OAuth
	HTTPClient   *http.Client
}

type Client struct {
	cfg Config
	hc  *http.Client
}

var _ app.JiraClient = (*Client)(nil)

func New(cfg Config) *Client {
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	cfg.SiteURL = strings.TrimRight(cfg.SiteURL, "/")
	cfg.AuthURL = strings.TrimRight(cfg.AuthURL, "/")
	cfg.APIURL = strings.TrimRight(cfg.APIURL, "/")
	return &Client{cfg: cfg, hc: hc}
}

func (c *Client) SiteURL() string { return c.cfg.SiteURL }

func (c *Client) AuthorizeURL(state string) string {
	q := url.Values{
		"audience":      {"api.atlassian.com"},
		"client_id":     {c.cfg.ClientID},
		"scope":         {Scopes},
		"redirect_uri":  {c.cfg.RedirectURL},
		"state":         {state},
		"response_type": {"code"},
		"prompt":        {"consent"},
	}
	return c.cfg.AuthURL + "/authorize?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

func (c *Client) Exchange(ctx context.Context, code string) (domain.JiraTokens, error) {
	return c.token(ctx, map[string]string{"grant_type": "authorization_code", "code": code,
		"redirect_uri": c.cfg.RedirectURL})
}

func (c *Client) Refresh(ctx context.Context, refreshToken string) (domain.JiraTokens, error) {
	return c.token(ctx, map[string]string{"grant_type": "refresh_token", "refresh_token": refreshToken})
}

// token: Atlassian trả 4xx (invalid_grant) khi code hay refresh token không còn dùng được.
func (c *Client) token(ctx context.Context, body map[string]string) (domain.JiraTokens, error) {
	body["client_id"], body["client_secret"] = c.cfg.ClientID, c.cfg.ClientSecret
	status, raw, err := c.send(ctx, http.MethodPost, c.cfg.AuthURL+"/oauth/token", "", body)
	if err != nil {
		return domain.JiraTokens{}, err
	}
	if status >= 400 && status < 500 {
		if body["grant_type"] == "authorization_code" {
			return domain.JiraTokens{}, domain.ErrJiraConnectInvalid
		}
		return domain.JiraTokens{}, domain.ErrJiraNotConnected
	}
	var out tokenResponse
	if status != http.StatusOK || json.Unmarshal(raw, &out) != nil || out.AccessToken == "" {
		return domain.JiraTokens{}, fmt.Errorf("%w: token endpoint %d", domain.ErrJiraUnavailable, status)
	}
	refresh := out.RefreshToken
	if refresh == "" {
		refresh = body["refresh_token"]
	}
	return domain.JiraTokens{Access: out.AccessToken, Refresh: refresh,
		ExpiresAt: time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)}, nil
}

func (c *Client) CloudID(ctx context.Context, accessToken string) (string, error) {
	var sites []struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := c.api(ctx, http.MethodGet, c.cfg.APIURL+"/oauth/token/accessible-resources", accessToken, nil,
		&sites); err != nil {
		return "", err
	}
	for _, s := range sites {
		if strings.EqualFold(strings.TrimRight(s.URL, "/"), c.cfg.SiteURL) {
			return s.ID, nil
		}
	}
	return "", domain.ErrJiraSiteNotAllowed
}

// rest: đường dẫn REST v3 của site qua cổng API của Atlassian.
func (c *Client) rest(a domain.JiraAuth, path string) string {
	return c.cfg.APIURL + "/ex/jira/" + url.PathEscape(a.CloudID) + "/rest/api/3" + path
}

func (c *Client) issuePath(a domain.JiraAuth, key, suffix string) string {
	return c.rest(a, "/issue/"+url.PathEscape(key)+suffix)
}

type user struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
}

func (c *Client) Myself(ctx context.Context, a domain.JiraAuth) (domain.JiraUser, error) {
	var u struct {
		user
		EmailAddress string `json:"emailAddress"`
	}
	if err := c.api(ctx, http.MethodGet, c.rest(a, "/myself"), a.AccessToken, nil, &u); err != nil {
		return domain.JiraUser{}, err
	}
	return domain.JiraUser{AccountID: u.AccountID, DisplayName: u.DisplayName, Email: u.EmailAddress}, nil
}

// InviteUser cho email vào site Jira (cần quyền quản trị site): chưa có tài khoản Atlassian thì Atlassian gửi thư
// mời đăng ký; đã có tài khoản thì được thêm vào nhóm mặc định của Jira. Đã có quyền vào Jira thì không làm gì.
func (c *Client) InviteUser(ctx context.Context, a domain.JiraAuth, email string) error {
	err := c.api(ctx, http.MethodPost, c.rest(a, "/user"), a.AccessToken,
		map[string]any{"emailAddress": email, "products": []string{"jira-software"}}, nil)
	if err == nil {
		return nil
	}
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "jira_rejected" {
		return err
	}
	// Tài khoản Atlassian đã có nhưng chưa vào Jira: thêm vào nhóm mặc định của Jira Software.
	var found []user
	q := url.Values{"query": {email}, "maxResults": {"5"}}
	if err := c.api(ctx, http.MethodGet, c.rest(a, "/user/search?"+q.Encode()), a.AccessToken, nil, &found); err != nil {
		return err
	}
	if len(found) == 0 {
		return err
	}
	var role struct {
		DefaultGroups []string `json:"defaultGroups"`
	}
	if err := c.api(ctx, http.MethodGet, c.rest(a, "/applicationrole/jira-software"), a.AccessToken, nil, &role); err != nil {
		return err
	}
	for _, g := range role.DefaultGroups {
		gerr := c.api(ctx, http.MethodPost, c.rest(a, "/group/user?"+url.Values{"groupname": {g}}.Encode()), a.AccessToken,
			map[string]any{"accountId": found[0].AccountID}, nil)
		if gerr != nil && !errors.As(gerr, &de) {
			return gerr
		}
	}
	return nil
}

// maxListed: trần số project đọc về.
const maxListed = 500

// Projects: project người dùng tạo được issue, kèm id và lead.
func (c *Client) Projects(ctx context.Context, a domain.JiraAuth) ([]domain.JiraProject, error) {
	out := []domain.JiraProject{}
	for start := 0; ; {
		var page struct {
			IsLast bool `json:"isLast"`
			Values []struct {
				ID   string `json:"id"`
				Key  string `json:"key"`
				Name string `json:"name"`
				Lead struct {
					AccountID string `json:"accountId"`
				} `json:"lead"`
			} `json:"values"`
		}
		q := url.Values{"action": {"create"}, "expand": {"lead"}, "orderBy": {"name"}, "maxResults": {"50"},
			"startAt": {strconv.Itoa(start)}}
		if err := c.api(ctx, http.MethodGet, c.rest(a, "/project/search?"+q.Encode()), a.AccessToken, nil,
			&page); err != nil {
			return nil, err
		}
		for _, p := range page.Values {
			out = append(out, domain.JiraProject{ID: p.ID, Key: p.Key, Name: p.Name, LeadAccountID: p.Lead.AccountID})
		}
		start += len(page.Values)
		if page.IsLast || len(page.Values) == 0 || start >= maxListed {
			return out, nil
		}
	}
}

// Mẫu project tạo từ ReqSentinel: Kanban company-managed (To Do / In Progress / Done).
const (
	projectType     = "software"
	projectTemplate = "com.pyxis.greenhopper.jira:gh-simplified-kanban-classic"
)

func (c *Client) CreateProject(ctx context.Context, a domain.JiraAuth, in domain.JiraNewProject) (domain.JiraProject, error) {
	body := map[string]any{
		"key":                in.Key,
		"name":               in.Name,
		"description":        in.Description,
		"leadAccountId":      in.LeadAccountID,
		"projectTypeKey":     projectType,
		"projectTemplateKey": projectTemplate,
	}
	var res struct {
		ID  json.Number `json:"id"`
		Key string      `json:"key"`
	}
	if err := c.api(ctx, http.MethodPost, c.rest(a, "/project"), a.AccessToken, body, &res); err != nil {
		return domain.JiraProject{}, err
	}
	return domain.JiraProject{ID: res.ID.String(), Key: res.Key, Name: in.Name, LeadAccountID: in.LeadAccountID}, nil
}

// FindNotificationScheme: id notification scheme có tên name ("" nếu chưa có). Cần quyền quản trị Jira.
func (c *Client) FindNotificationScheme(ctx context.Context, a domain.JiraAuth, name string) (string, error) {
	for start := 0; start < maxListed; {
		var page struct {
			IsLast bool `json:"isLast"`
			Values []struct {
				ID   json.Number `json:"id"`
				Name string      `json:"name"`
			} `json:"values"`
		}
		q := url.Values{"maxResults": {"50"}, "startAt": {strconv.Itoa(start)}}
		if err := c.api(ctx, http.MethodGet, c.rest(a, "/notificationscheme?"+q.Encode()), a.AccessToken, nil,
			&page); err != nil {
			return "", err
		}
		for _, v := range page.Values {
			if v.Name == name {
				return v.ID.String(), nil
			}
		}
		start += len(page.Values)
		if page.IsLast || len(page.Values) == 0 {
			break
		}
	}
	return "", nil
}

// CreateNotificationScheme tạo notification scheme không có sự kiện nào (Jira không gửi email), trả id.
func (c *Client) CreateNotificationScheme(ctx context.Context, a domain.JiraAuth, name, description string) (string, error) {
	var res struct {
		ID json.Number `json:"id"`
	}
	body := map[string]any{"name": name, "description": description}
	if err := c.api(ctx, http.MethodPost, c.rest(a, "/notificationscheme"), a.AccessToken, body, &res); err != nil {
		return "", err
	}
	return res.ID.String(), nil
}

// SetProjectNotificationScheme gán notification scheme cho project Jira (company-managed).
func (c *Client) SetProjectNotificationScheme(ctx context.Context, a domain.JiraAuth, projectKey, schemeID string) error {
	id, err := strconv.ParseInt(schemeID, 10, 64)
	if err != nil {
		return fmt.Errorf("jira: notification scheme id %q: %w", schemeID, err)
	}
	return c.api(ctx, http.MethodPut, c.rest(a, "/project/"+url.PathEscape(projectKey)), a.AccessToken,
		map[string]any{"notificationScheme": id}, nil)
}

// ProjectRoles: các vai trò của project Jira kèm tài khoản được gán trực tiếp (cần quyền quản trị project).
func (c *Client) ProjectRoles(ctx context.Context, a domain.JiraAuth, projectKey string) ([]domain.JiraRole, error) {
	var links map[string]string // tên vai trò → URL .../role/{id}
	base := "/project/" + url.PathEscape(projectKey) + "/role"
	if err := c.api(ctx, http.MethodGet, c.rest(a, base), a.AccessToken, nil, &links); err != nil {
		return nil, err
	}
	out := []domain.JiraRole{}
	for _, name := range slices.Sorted(maps.Keys(links)) {
		id := links[name][strings.LastIndex(links[name], "/")+1:]
		if _, err := strconv.Atoi(id); err != nil {
			continue
		}
		var role struct {
			Actors []struct {
				Type      string `json:"type"`
				ActorUser struct {
					AccountID string `json:"accountId"`
				} `json:"actorUser"`
			} `json:"actors"`
		}
		if err := c.api(ctx, http.MethodGet, c.rest(a, base+"/"+id), a.AccessToken, nil, &role); err != nil {
			return nil, err
		}
		r := domain.JiraRole{ID: id, Name: name, Accounts: []string{}}
		for _, act := range role.Actors {
			if act.Type == "atlassian-user-role-actor" && act.ActorUser.AccountID != "" {
				r.Accounts = append(r.Accounts, act.ActorUser.AccountID)
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// AddRoleActor gán tài khoản vào vai trò project.
func (c *Client) AddRoleActor(ctx context.Context, a domain.JiraAuth, projectKey, roleID, accountID string) error {
	u := c.rest(a, "/project/"+url.PathEscape(projectKey)+"/role/"+url.PathEscape(roleID))
	return c.api(ctx, http.MethodPost, u, a.AccessToken, map[string][]string{"user": {accountID}}, nil)
}

// RemoveRoleActor gỡ tài khoản khỏi vai trò project (đã không có thì thôi).
func (c *Client) RemoveRoleActor(ctx context.Context, a domain.JiraAuth, projectKey, roleID, accountID string) error {
	u := c.rest(a, "/project/"+url.PathEscape(projectKey)+"/role/"+url.PathEscape(roleID)+"?"+
		url.Values{"user": {accountID}}.Encode())
	if err := c.api(ctx, http.MethodDelete, u, a.AccessToken, nil, nil); !errors.Is(err, errNotFound) {
		return err
	}
	return nil
}

func (c *Client) IssueTypes(ctx context.Context, a domain.JiraAuth, projectKey string) ([]domain.JiraIssueType, error) {
	var page struct {
		IssueTypes []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Subtask bool   `json:"subtask"`
		} `json:"issueTypes"`
	}
	err := c.api(ctx, http.MethodGet, c.rest(a, "/issue/createmeta/"+url.PathEscape(projectKey)+
		"/issuetypes?maxResults=100"), a.AccessToken, nil, &page)
	if errors.Is(err, errNotFound) {
		return nil, domain.ErrJiraProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	out := make([]domain.JiraIssueType, 0, len(page.IssueTypes))
	for _, t := range page.IssueTypes {
		out = append(out, domain.JiraIssueType{ID: t.ID, Name: t.Name, Subtask: t.Subtask})
	}
	return out, nil
}

func (c *Client) CreateIssue(ctx context.Context, a domain.JiraAuth, in domain.JiraNewIssue) (string, error) {
	fields := map[string]any{
		"project":   map[string]string{"key": in.ProjectKey},
		"issuetype": map[string]string{"id": in.IssueTypeID},
		"summary":   in.Summary,
	}
	if len(in.DescriptionADF) > 0 {
		fields["description"] = json.RawMessage(in.DescriptionADF)
	} else if in.Description != "" {
		fields["description"] = adf(in.Description)
	}
	if in.AssigneeID != "" {
		fields["assignee"] = map[string]string{"accountId": in.AssigneeID}
	}
	if len(in.Labels) > 0 {
		fields["labels"] = in.Labels
	}
	if in.ParentKey != "" {
		fields["parent"] = map[string]string{"key": in.ParentKey}
	}
	if in.PriorityID != "" {
		fields["priority"] = map[string]string{"id": in.PriorityID}
	}
	if in.DueDate != "" {
		fields["duedate"] = in.DueDate
	}
	if in.StartDate != "" && in.StartDateField != "" {
		fields[in.StartDateField] = in.StartDate
	}
	if in.Estimate != "" {
		fields["timetracking"] = map[string]string{"originalEstimate": in.Estimate}
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := c.api(ctx, http.MethodPost, c.rest(a, "/issue"), a.AccessToken, map[string]any{"fields": fields},
		&out); err != nil {
		return "", err
	}
	if out.Key == "" {
		return "", domain.ErrJiraUnavailable
	}
	return out.Key, nil
}

type status struct {
	Name     string `json:"name"`
	Category struct {
		Key string `json:"key"`
	} `json:"statusCategory"`
}

func (s status) domain() domain.JiraStatus {
	return domain.JiraStatus{Name: s.Name, Category: s.Category.Key}
}

type named struct {
	Name string `json:"name"`
}

func (c *Client) Issue(ctx context.Context, a domain.JiraAuth, key string) (domain.JiraIssue, error) {
	var b struct {
		Key    string `json:"key"`
		Fields struct {
			Summary     string          `json:"summary"`
			Status      status          `json:"status"`
			Assignee    *user           `json:"assignee"`
			Description json.RawMessage `json:"description"`
			IssueType   *named          `json:"issuetype"`
			Priority    *named          `json:"priority"`
			DueDate     string          `json:"duedate"`
			Parent      *struct {
				Key string `json:"key"`
			} `json:"parent"`
			Subtasks []struct {
				Key    string `json:"key"`
				Fields struct {
					Summary string `json:"summary"`
					Status  status `json:"status"`
				} `json:"fields"`
			} `json:"subtasks"`
		} `json:"fields"`
	}
	err := c.api(ctx, http.MethodGet, c.issuePath(a, key,
		"?fields=summary,status,assignee,description,issuetype,priority,duedate,parent,subtasks"), a.AccessToken, nil, &b)
	if errors.Is(err, errNotFound) {
		return domain.JiraIssue{}, domain.ErrJiraIssueNotFound
	}
	if err != nil {
		return domain.JiraIssue{}, err
	}
	f := b.Fields
	out := domain.JiraIssue{Key: b.Key, Summary: f.Summary, Status: f.Status.domain(), DueDate: f.DueDate,
		Subtasks: []domain.JiraIssueRef{}}
	if len(f.Description) > 0 {
		out.Description = adfText(f.Description)
	}
	if f.Assignee != nil {
		out.Assignee, out.AssigneeAccountID = f.Assignee.DisplayName, f.Assignee.AccountID
	}
	if f.IssueType != nil {
		out.IssueType = f.IssueType.Name
	}
	if f.Priority != nil {
		out.Priority = f.Priority.Name
	}
	if f.Parent != nil {
		out.ParentKey = f.Parent.Key
	}
	for _, st := range f.Subtasks {
		out.Subtasks = append(out.Subtasks, domain.JiraIssueRef{Key: st.Key, Summary: st.Fields.Summary,
			Status: st.Fields.Status.domain()})
	}
	return out, nil
}

// Priorities: các độ ưu tiên của site (tối đa 50).
func (c *Client) Priorities(ctx context.Context, a domain.JiraAuth) ([]domain.JiraPriority, error) {
	var page struct {
		Values []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"values"`
	}
	if err := c.api(ctx, http.MethodGet, c.rest(a, "/priority/search?maxResults=50"), a.AccessToken, nil,
		&page); err != nil {
		return nil, err
	}
	out := make([]domain.JiraPriority, 0, len(page.Values))
	for _, p := range page.Values {
		out = append(out, domain.JiraPriority{ID: p.ID, Name: p.Name})
	}
	return out, nil
}

// CreateFields: trường có trên màn hình tạo issue của loại issueTypeID trong project.
func (c *Client) CreateFields(ctx context.Context, a domain.JiraAuth, projectKey, issueTypeID string) (domain.JiraCreateFields, error) {
	type field struct {
		FieldID string `json:"fieldId"`
		Name    string `json:"name"`
		Schema  struct {
			Custom string `json:"custom"`
		} `json:"schema"`
	}
	var page struct {
		Fields  []field `json:"fields"`
		Results []field `json:"results"` // một số phiên bản API trả tên khác
	}
	u := c.rest(a, "/issue/createmeta/"+url.PathEscape(projectKey)+"/issuetypes/"+url.PathEscape(issueTypeID)+
		"?maxResults=200")
	if err := c.api(ctx, http.MethodGet, u, a.AccessToken, nil, &page); err != nil {
		return domain.JiraCreateFields{}, err
	}
	out := domain.JiraCreateFields{}
	for _, f := range append(page.Fields, page.Results...) {
		switch {
		case f.FieldID == "priority":
			out.Priority = true
		case f.FieldID == "duedate":
			out.DueDate = true
		case f.FieldID == "timetracking":
			out.TimeTracking = true
		case strings.HasPrefix(f.FieldID, "customfield_") && strings.EqualFold(f.Name, "Start date") &&
			strings.HasSuffix(f.Schema.Custom, ":datepicker"):
			out.StartDateField = f.FieldID
		}
	}
	return out, nil
}

func (c *Client) AddComment(ctx context.Context, a domain.JiraAuth, key, text string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := issueErr(c.api(ctx, http.MethodPost, c.issuePath(a, key, "/comment"), a.AccessToken,
		map[string]any{"body": adf(text)}, &out))
	return out.ID, err
}

// jiraTime: định dạng thời gian của Jira REST, vd 2026-12-29T10:00:00.000+0700.
const jiraTime = "2006-01-02T15:04:05.000-0700"

func parseTime(v string) time.Time {
	t, _ := time.Parse(jiraTime, v)
	return t
}

// bulkMax: số issue tối đa mỗi lần bulkfetch.
const bulkMax = 100

// SearchIssues đọc nhiều issue một lần (bulkfetch: key không tồn tại / không có quyền thì bỏ, không làm hỏng cả lô).
func (c *Client) SearchIssues(ctx context.Context, a domain.JiraAuth, keys []string) ([]domain.JiraIssue, error) {
	out := []domain.JiraIssue{}
	for start := 0; start < len(keys); start += bulkMax {
		var res struct {
			Issues []struct {
				Key    string `json:"key"`
				Fields struct {
					Summary  string `json:"summary"`
					Status   status `json:"status"`
					Assignee *user  `json:"assignee"`
					Updated  string `json:"updated"`
				} `json:"fields"`
			} `json:"issues"`
		}
		body := map[string]any{"issueIdsOrKeys": keys[start:min(start+bulkMax, len(keys))],
			"fields": []string{"summary", "status", "assignee", "updated"}}
		if err := c.api(ctx, http.MethodPost, c.rest(a, "/issue/bulkfetch"), a.AccessToken, body, &res); err != nil {
			return nil, err
		}
		for _, b := range res.Issues {
			ji := domain.JiraIssue{Key: b.Key, Summary: b.Fields.Summary, Status: b.Fields.Status.domain(),
				Updated: parseTime(b.Fields.Updated)}
			if b.Fields.Assignee != nil {
				ji.Assignee, ji.AssigneeAccountID = b.Fields.Assignee.DisplayName, b.Fields.Assignee.AccountID
			}
			out = append(out, ji)
		}
	}
	return out, nil
}

type changelogPage struct {
	Total  int `json:"total"`
	Values []struct {
		Author  *user  `json:"author"`
		Created string `json:"created"`
		Items   []struct {
			Field          string `json:"field"`
			FieldID        string `json:"fieldId"`
			To             string `json:"to"`
			TmpToAccountID string `json:"tmpToAccountId"`
		} `json:"items"`
	} `json:"values"`
}

func (c *Client) Changelog(ctx context.Context, a domain.JiraAuth, key string) ([]domain.JiraChange, error) {
	get := func(startAt int) (changelogPage, error) {
		var p changelogPage
		q := url.Values{"maxResults": {"100"}, "startAt": {strconv.Itoa(startAt)}}
		err := issueErr(c.api(ctx, http.MethodGet, c.issuePath(a, key, "/changelog?"+q.Encode()), a.AccessToken, nil, &p))
		return p, err
	}
	page, err := get(0)
	if err != nil {
		return nil, err
	}
	if page.Total > len(page.Values) { // chỉ cần các thay đổi mới nhất
		if page, err = get(page.Total - 100); err != nil {
			return nil, err
		}
	}
	out := []domain.JiraChange{}
	for _, v := range page.Values {
		for _, it := range v.Items {
			field := it.FieldID
			if field == "" {
				field = strings.ToLower(it.Field)
			}
			ch := domain.JiraChange{Created: parseTime(v.Created), Field: field, To: it.To}
			if field == "assignee" && it.TmpToAccountID != "" {
				ch.To = it.TmpToAccountID
			}
			if v.Author != nil {
				ch.AuthorAccountID, ch.AuthorName = v.Author.AccountID, v.Author.DisplayName
			}
			out = append(out, ch)
		}
	}
	return out, nil
}

func (c *Client) Comments(ctx context.Context, a domain.JiraAuth, key string) ([]domain.JiraComment, error) {
	var page struct {
		Comments []struct {
			ID      string          `json:"id"`
			Author  *user           `json:"author"`
			Body    json.RawMessage `json:"body"`
			Created string          `json:"created"`
			Updated string          `json:"updated"`
		} `json:"comments"`
	}
	q := url.Values{"orderBy": {"-created"}, "maxResults": {"100"}}
	if err := issueErr(c.api(ctx, http.MethodGet, c.issuePath(a, key, "/comment?"+q.Encode()), a.AccessToken, nil,
		&page)); err != nil {
		return nil, err
	}
	out := make([]domain.JiraComment, 0, len(page.Comments))
	for i := len(page.Comments) - 1; i >= 0; i-- {
		cm := page.Comments[i]
		jc := domain.JiraComment{ID: cm.ID, Body: adfText(cm.Body), BodyADF: []byte(cm.Body), Created: parseTime(cm.Created),
			Updated: parseTime(cm.Updated)}
		if cm.Author != nil {
			jc.AuthorAccountID, jc.AuthorName = cm.Author.AccountID, cm.Author.DisplayName
		}
		out = append(out, jc)
	}
	return out, nil
}

// adfNode: một nút Atlassian Document Format.
type adfNode struct {
	Type    string    `json:"type"`
	Text    string    `json:"text"`
	Content []adfNode `json:"content"`
	Attrs   struct {
		Text string `json:"text"` // mention, emoji
	} `json:"attrs"`
}

// adfText đổi ADF sang văn bản thường: mỗi khối (đoạn, tiêu đề, mục danh sách...) một dòng.
func adfText(raw json.RawMessage) string {
	var root adfNode
	if json.Unmarshal(raw, &root) != nil {
		var s string
		_ = json.Unmarshal(raw, &s) // API v2 trả chuỗi
		return strings.TrimSpace(s)
	}
	var b strings.Builder
	afterMention := false // Jira vẽ @tên thành nhãn riêng: chữ ngay sau nó không có dấu cách thì thêm một dấu
	var walk func(n adfNode)
	walk = func(n adfNode) {
		switch n.Type {
		case "text":
			if afterMention && n.Text != "" && !unicode.IsSpace([]rune(n.Text)[0]) {
				b.WriteString(" ")
			}
			b.WriteString(n.Text)
		case "hardBreak":
			b.WriteString("\n")
		case "mention", "emoji":
			b.WriteString(n.Attrs.Text)
		}
		afterMention = n.Type == "mention"
		for _, ch := range n.Content {
			walk(ch)
		}
		switch n.Type {
		case "paragraph", "heading", "codeBlock", "blockquote", "rule":
			b.WriteString("\n")
		}
	}
	walk(root)
	return strings.TrimSpace(b.String())
}

func (c *Client) Transitions(ctx context.Context, a domain.JiraAuth, key string) ([]domain.JiraTransition, error) {
	var res struct {
		Transitions []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			To   status `json:"to"`
		} `json:"transitions"`
	}
	if err := issueErr(c.api(ctx, http.MethodGet, c.issuePath(a, key, "/transitions"), a.AccessToken, nil,
		&res)); err != nil {
		return nil, err
	}
	out := make([]domain.JiraTransition, 0, len(res.Transitions))
	for _, t := range res.Transitions {
		out = append(out, domain.JiraTransition{ID: t.ID, Name: t.Name, To: t.To.domain()})
	}
	return out, nil
}

func (c *Client) Transition(ctx context.Context, a domain.JiraAuth, key, transitionID string) error {
	return issueErr(c.api(ctx, http.MethodPost, c.issuePath(a, key, "/transitions"), a.AccessToken,
		map[string]any{"transition": map[string]string{"id": transitionID}}, nil))
}

func (c *Client) Assign(ctx context.Context, a domain.JiraAuth, key, accountID string) error {
	var id any // null = bỏ giao
	if accountID != "" {
		id = accountID
	}
	return issueErr(c.api(ctx, http.MethodPut, c.issuePath(a, key, "/assignee"), a.AccessToken,
		map[string]any{"accountId": id}, nil))
}

// errNotFound: 404 của Jira; hàm theo issue đổi sang domain.ErrJiraIssueNotFound.
var errNotFound = errors.New("jira: not found")

func issueErr(err error) error {
	if errors.Is(err, errNotFound) {
		return domain.ErrJiraIssueNotFound
	}
	return err
}

// api gọi Jira bằng access token và đổi mã HTTP sang lỗi nghiệp vụ.
func (c *Client) api(ctx context.Context, method, u, token string, body, out any) error {
	status, raw, err := c.send(ctx, method, u, token, body)
	switch {
	case err != nil:
		return err
	case status == http.StatusUnauthorized:
		return domain.ErrJiraNotConnected
	case status == http.StatusNotFound:
		return errNotFound
	case status == http.StatusTooManyRequests || status >= 500:
		return fmt.Errorf("%w: %s %d", domain.ErrJiraUnavailable, method, status)
	case status >= 400:
		return domain.JiraRejected(rejectMessage(raw))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%w: decode %s: %w", domain.ErrJiraUnavailable, method, err)
		}
	}
	return nil
}

// maxBody: trần thân response đọc về.
const maxBody = 4 << 20

// send gửi request (token rỗng: không có Bearer); lỗi mạng là domain.ErrJiraUnavailable.
func (c *Client) send(ctx context.Context, method, u, token string, body any) (int, []byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, r)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", domain.ErrJiraUnavailable, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", domain.ErrJiraUnavailable, err)
	}
	return res.StatusCode, raw, nil
}

// rejectMessage ghép errorMessages và errors của Jira thành một câu.
func rejectMessage(raw []byte) string {
	var e struct {
		ErrorMessages []string          `json:"errorMessages"`
		Errors        map[string]string `json:"errors"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	parts := append([]string{}, e.ErrorMessages...)
	for _, k := range slices.Sorted(maps.Keys(e.Errors)) {
		parts = append(parts, k+": "+e.Errors[k])
	}
	msg := []rune(strings.Join(parts, "; "))
	return string(msg[:min(len(msg), 500)])
}

// adf đổi văn bản thường sang Atlassian Document Format: mỗi dòng một đoạn.
func adf(text string) map[string]any {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	content := make([]map[string]any, 0, len(lines))
	for _, l := range lines {
		p := map[string]any{"type": "paragraph"}
		if l != "" {
			p["content"] = []map[string]any{{"type": "text", "text": l}}
		}
		content = append(content, p)
	}
	return map[string]any{"type": "doc", "version": 1, "content": content}
}

// maxReport: số tài khoản tối đa mỗi lần gọi report-accounts.
const maxReport = 90

// ReportAccounts gọi Personal Data Reporting API của Atlassian cho app OAuth 2.0 (3LO):
// POST {api}/app/report-accounts/ với {"accounts":[{"accountId","updatedAt"}]}. 204 = không có gì phải làm;
// 200 = danh sách tài khoản "closed" (xoá dữ liệu) / "updated" (đọc lại hoặc xoá). Header Cycle-Period (nếu có) là
// chu kỳ báo Atlassian yêu cầu; tài liệu không nói đơn vị, ở đây hiểu là giây.
func (c *Client) ReportAccounts(ctx context.Context, accessToken string, accounts []domain.JiraAccountReport) (domain.JiraReportResult, error) {
	if len(accounts) > maxReport {
		return domain.JiraReportResult{}, fmt.Errorf("report-accounts: at most %d accounts", maxReport)
	}
	type item struct {
		AccountID string `json:"accountId"`
		UpdatedAt string `json:"updatedAt"`
	}
	body := struct {
		Accounts []item `json:"accounts"`
	}{Accounts: make([]item, 0, len(accounts))}
	for _, a := range accounts {
		body.Accounts = append(body.Accounts, item{a.AccountID, a.UpdatedAt.UTC().Format("2006-01-02T15:04:05.000Z")})
	}
	b, err := json.Marshal(body)
	if err != nil {
		return domain.JiraReportResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.APIURL+"/app/report-accounts/", bytes.NewReader(b))
	if err != nil {
		return domain.JiraReportResult{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	res, err := c.hc.Do(req)
	if err != nil {
		return domain.JiraReportResult{}, fmt.Errorf("%w: %w", domain.ErrJiraUnavailable, err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return domain.JiraReportResult{}, fmt.Errorf("%w: %w", domain.ErrJiraUnavailable, err)
	}
	out := domain.JiraReportResult{}
	if secs, err := strconv.Atoi(strings.TrimSpace(res.Header.Get("Cycle-Period"))); err == nil && secs > 0 {
		out.Cycle = time.Duration(secs) * time.Second
	}
	switch {
	case res.StatusCode == http.StatusNoContent:
		return out, nil
	case res.StatusCode == http.StatusOK:
		var page struct {
			Accounts []struct {
				AccountID string `json:"accountId"`
				Status    string `json:"status"`
			} `json:"accounts"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return out, fmt.Errorf("%w: decode report-accounts: %w", domain.ErrJiraUnavailable, err)
		}
		for _, a := range page.Accounts {
			switch a.Status {
			case "closed":
				out.Closed = append(out.Closed, a.AccountID)
			case "updated":
				out.Updated = append(out.Updated, a.AccountID)
			}
		}
		return out, nil
	case res.StatusCode == http.StatusUnauthorized:
		return out, domain.ErrJiraNotConnected
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
		return out, fmt.Errorf("%w: report-accounts %d (Retry-After %q)", domain.ErrJiraUnavailable, res.StatusCode,
			res.Header.Get("Retry-After"))
	default:
		return out, fmt.Errorf("report-accounts %d: %s", res.StatusCode, truncateBody(raw))
	}
}

func truncateBody(raw []byte) string {
	r := []rune(string(raw))
	return string(r[:min(len(r), 300)])
}

// ---------- Màn issue Jira (xem, sửa như trên Jira) ----------

// person: tài khoản Jira trong JSON trả về.
func person(u *user) *domain.JiraPerson {
	if u == nil || u.AccountID == "" {
		return nil
	}
	return &domain.JiraPerson{AccountID: u.AccountID, Name: u.DisplayName}
}

type issueRefJSON struct {
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
		Status  status `json:"status"`
	} `json:"fields"`
}

func (r issueRefJSON) domain() domain.JiraIssueRef {
	return domain.JiraIssueRef{Key: r.Key, Summary: r.Fields.Summary, Status: r.Fields.Status.domain()}
}

// IssueDetail đọc issue kèm editmeta (trường nào sửa được, mức ưu tiên chọn được, id trường "Start date").
func (c *Client) IssueDetail(ctx context.Context, a domain.JiraAuth, key string) (domain.JiraIssueDetail, error) {
	var b struct {
		Key      string                     `json:"key"`
		Fields   map[string]json.RawMessage `json:"fields"`
		EditMeta struct {
			Fields map[string]struct {
				Name   string `json:"name"`
				Schema struct {
					Custom string `json:"custom"`
				} `json:"schema"`
				AllowedValues []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"allowedValues"`
			} `json:"fields"`
		} `json:"editmeta"`
	}
	err := c.api(ctx, http.MethodGet, c.issuePath(a, key, "?expand=editmeta&fields=*all"), a.AccessToken, nil, &b)
	if errors.Is(err, errNotFound) {
		return domain.JiraIssueDetail{}, domain.ErrJiraIssueNotFound
	}
	if err != nil {
		return domain.JiraIssueDetail{}, err
	}
	f := b.Fields
	get := func(name string, out any) {
		if raw, ok := f[name]; ok && len(raw) > 0 && string(raw) != "null" {
			_ = json.Unmarshal(raw, out)
		}
	}
	d := domain.JiraIssueDetail{Key: b.Key, Subtasks: []domain.JiraIssueRef{}, Priorities: []domain.JiraPriority{}}
	get("summary", &d.Summary)
	var st status
	get("status", &st)
	d.Status = st.domain()
	var it struct {
		Name    string `json:"name"`
		Subtask bool   `json:"subtask"`
	}
	get("issuetype", &it)
	d.IssueType, d.Subtask = it.Name, it.Subtask
	var pr *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	get("priority", &pr)
	if pr != nil {
		d.Priority = &domain.JiraPriority{ID: pr.ID, Name: pr.Name}
	}
	var assignee, reporter *user
	get("assignee", &assignee)
	get("reporter", &reporter)
	d.Assignee, d.Reporter = person(assignee), person(reporter)
	var created, updated string
	get("created", &created)
	get("updated", &updated)
	d.Created, d.Updated = parseTime(created), parseTime(updated)
	get("duedate", &d.DueDate)
	var tt struct {
		OriginalEstimate string `json:"originalEstimate"`
	}
	get("timetracking", &tt)
	d.OriginalEstimate = tt.OriginalEstimate
	if raw, ok := f["description"]; ok && len(raw) > 0 && string(raw) != "null" {
		d.Description = []byte(raw)
	}
	var parent *issueRefJSON
	get("parent", &parent)
	if parent != nil {
		ref := parent.domain()
		d.Parent = &ref
	}
	var subs []issueRefJSON
	get("subtasks", &subs)
	for _, st := range subs {
		d.Subtasks = append(d.Subtasks, st.domain())
	}
	em := b.EditMeta.Fields
	_, d.Editable.Summary = em["summary"]
	_, d.Editable.Description = em["description"]
	_, d.Editable.Assignee = em["assignee"]
	_, d.Editable.DueDate = em["duedate"]
	_, d.Editable.Estimate = em["timetracking"]
	if p, ok := em["priority"]; ok {
		d.Editable.Priority = true
		for _, v := range p.AllowedValues {
			d.Priorities = append(d.Priorities, domain.JiraPriority{ID: v.ID, Name: v.Name})
		}
	}
	for id, fm := range em {
		if strings.HasPrefix(id, "customfield_") && strings.EqualFold(fm.Name, "Start date") &&
			strings.HasSuffix(fm.Schema.Custom, ":datepicker") {
			d.StartDateField, d.Editable.StartDate = id, true
			get(id, &d.StartDate)
		}
	}
	return d, nil
}

// EditIssue sửa các trường của issue (PUT /issue/{key}); fields theo dạng của Jira.
func (c *Client) EditIssue(ctx context.Context, a domain.JiraAuth, key string, fields map[string]any) error {
	return issueErr(c.api(ctx, http.MethodPut, c.issuePath(a, key, ""), a.AccessToken, map[string]any{"fields": fields}, nil))
}

// AddCommentADF thêm bình luận có định dạng, trả id.
func (c *Client) AddCommentADF(ctx context.Context, a domain.JiraAuth, key string, body []byte) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	if err := issueErr(c.api(ctx, http.MethodPost, c.issuePath(a, key, "/comment"), a.AccessToken,
		map[string]any{"body": json.RawMessage(body)}, &out)); err != nil {
		return "", err
	}
	return out.ID, nil
}

// UpdateCommentADF sửa nội dung bình luận (Jira chỉ cho người viết, hoặc người có quyền sửa mọi bình luận).
func (c *Client) UpdateCommentADF(ctx context.Context, a domain.JiraAuth, key, id string, body []byte) error {
	return issueErr(c.api(ctx, http.MethodPut, c.issuePath(a, key, "/comment/"+url.PathEscape(id)), a.AccessToken,
		map[string]any{"body": json.RawMessage(body)}, nil))
}

// DeleteComment xóa bình luận (Jira chỉ cho người viết, hoặc người có quyền xóa mọi bình luận).
func (c *Client) DeleteComment(ctx context.Context, a domain.JiraAuth, key, id string) error {
	return issueErr(c.api(ctx, http.MethodDelete, c.issuePath(a, key, "/comment/"+url.PathEscape(id)), a.AccessToken, nil, nil))
}

// maxProjectIssues: số issue tối đa đọc cho danh sách của một project.
const maxProjectIssues = 300

// ProjectIssues: issue của project Jira, sửa gần nhất trước (JQL qua /search/jql, phân trang bằng nextPageToken).
func (c *Client) ProjectIssues(ctx context.Context, a domain.JiraAuth, projectKey string) ([]domain.JiraIssueItem, error) {
	return c.searchItems(ctx, a, fmt.Sprintf("project = %q ORDER BY updated DESC", projectKey))
}

// ChildIssues: các subtask của một issue, đủ người nhận / độ ưu tiên để sửa ngay trên dòng như danh sách.
func (c *Client) ChildIssues(ctx context.Context, a domain.JiraAuth, parentKey string) ([]domain.JiraIssueItem, error) {
	return c.searchItems(ctx, a, fmt.Sprintf("parent = %q ORDER BY created ASC", parentKey))
}

func (c *Client) searchItems(ctx context.Context, a domain.JiraAuth, jql string) ([]domain.JiraIssueItem, error) {
	out := []domain.JiraIssueItem{}
	token := ""
	for len(out) < maxProjectIssues {
		var res struct {
			Issues []struct {
				Key    string `json:"key"`
				Fields struct {
					Summary   string `json:"summary"`
					Status    status `json:"status"`
					IssueType *struct {
						Name    string `json:"name"`
						Subtask bool   `json:"subtask"`
					} `json:"issuetype"`
					Priority *named `json:"priority"`
					Assignee *user  `json:"assignee"`
					DueDate  string `json:"duedate"`
					Parent   *struct {
						Key string `json:"key"`
					} `json:"parent"`
					Updated string `json:"updated"`
				} `json:"fields"`
			} `json:"issues"`
			NextPageToken string `json:"nextPageToken"`
			IsLast        bool   `json:"isLast"`
		}
		body := map[string]any{"jql": jql, "maxResults": 100,
			"fields": []string{"summary", "status", "issuetype", "priority", "assignee", "duedate", "parent", "updated"}}
		if token != "" {
			body["nextPageToken"] = token
		}
		err := c.api(ctx, http.MethodPost, c.rest(a, "/search/jql"), a.AccessToken, body, &res)
		if errors.Is(err, errNotFound) {
			return nil, domain.ErrJiraProjectNotFound
		}
		if err != nil {
			return nil, err
		}
		for _, i := range res.Issues {
			f := i.Fields
			it := domain.JiraIssueItem{Key: i.Key, Summary: f.Summary, Status: f.Status.domain(), Assignee: person(f.Assignee),
				DueDate: f.DueDate, Updated: parseTime(f.Updated)}
			if f.IssueType != nil {
				it.IssueType, it.Subtask = f.IssueType.Name, f.IssueType.Subtask
			}
			if f.Priority != nil {
				it.Priority = f.Priority.Name
			}
			if f.Parent != nil {
				it.ParentKey = f.Parent.Key
			}
			out = append(out, it)
		}
		if res.IsLast || res.NextPageToken == "" || len(res.Issues) == 0 {
			break
		}
		token = res.NextPageToken
	}
	return out, nil
}
