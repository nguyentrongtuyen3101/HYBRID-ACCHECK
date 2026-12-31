package jira

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"

	"reqsentinel/api/internal/domain"
)

// Project company-managed tạo từ mẫu kanban đơn giản không có trường Time tracking trên màn hình tạo / sửa issue,
// nên Jira không cho đặt Original Estimate. EnsureScreenField lần theo project → issue type screen scheme → screen
// scheme → các screen, rồi thêm trường vào tab đầu của screen nào còn thiếu. Cần quyền quản trị Jira
// (scope manage:jira-configuration).

type page[T any] struct {
	IsLast bool `json:"isLast"`
	Values []T  `json:"values"`
}

func (c *Client) EnsureScreenField(ctx context.Context, a domain.JiraAuth, projectKey, fieldID string) (bool, error) {
	var proj struct {
		ID json.Number `json:"id"`
	}
	if err := c.api(ctx, http.MethodGet, c.rest(a, "/project/"+url.PathEscape(projectKey)), a.AccessToken, nil, &proj); err != nil {
		return false, err
	}
	var schemes page[struct {
		IssueTypeScreenScheme struct {
			ID string `json:"id"`
		} `json:"issueTypeScreenScheme"`
	}]
	q := url.Values{"projectId": {proj.ID.String()}}
	if err := c.api(ctx, http.MethodGet, c.rest(a, "/issuetypescreenscheme/project?"+q.Encode()), a.AccessToken, nil, &schemes); err != nil {
		return false, err
	}
	if len(schemes.Values) == 0 {
		return false, domain.JiraRejected("project has no issue type screen scheme (team-managed project?)")
	}
	var mapping page[struct {
		ScreenSchemeID string `json:"screenSchemeId"`
	}]
	q = url.Values{"issueTypeScreenSchemeId": {schemes.Values[0].IssueTypeScreenScheme.ID}, "maxResults": {"100"}}
	if err := c.api(ctx, http.MethodGet, c.rest(a, "/issuetypescreenscheme/mapping?"+q.Encode()), a.AccessToken, nil, &mapping); err != nil {
		return false, err
	}
	q = url.Values{"maxResults": {"100"}}
	for _, m := range mapping.Values {
		if !slices.Contains(q["id"], m.ScreenSchemeID) {
			q.Add("id", m.ScreenSchemeID)
		}
	}
	var screenSchemes page[struct {
		Screens map[string]json.Number `json:"screens"` // default / create / edit / view → screen id
	}]
	if err := c.api(ctx, http.MethodGet, c.rest(a, "/screenscheme?"+q.Encode()), a.AccessToken, nil, &screenSchemes); err != nil {
		return false, err
	}
	var screens []string
	for _, s := range screenSchemes.Values {
		for _, id := range s.Screens {
			if id != "" && !slices.Contains(screens, id.String()) {
				screens = append(screens, id.String())
			}
		}
	}
	slices.Sort(screens)

	changed := false
	for _, sid := range screens {
		added, err := c.ensureOnScreen(ctx, a, sid, fieldID)
		if err != nil {
			return changed, err
		}
		changed = changed || added
	}
	return changed, nil
}

// ensureOnScreen thêm fieldID vào tab đầu của screen sid nếu chưa tab nào có.
func (c *Client) ensureOnScreen(ctx context.Context, a domain.JiraAuth, sid, fieldID string) (bool, error) {
	base := "/screens/" + url.PathEscape(sid) + "/tabs"
	var tabs []struct {
		ID json.Number `json:"id"`
	}
	if err := c.api(ctx, http.MethodGet, c.rest(a, base), a.AccessToken, nil, &tabs); err != nil {
		return false, err
	}
	if len(tabs) == 0 {
		return false, nil
	}
	for _, t := range tabs {
		var fields []struct {
			ID string `json:"id"`
		}
		if err := c.api(ctx, http.MethodGet, c.rest(a, base+"/"+t.ID.String()+"/fields"), a.AccessToken, nil, &fields); err != nil {
			return false, err
		}
		if slices.ContainsFunc(fields, func(f struct {
			ID string `json:"id"`
		}) bool {
			return f.ID == fieldID
		}) {
			return false, nil
		}
	}
	body := map[string]string{"fieldId": fieldID}
	if err := c.api(ctx, http.MethodPost, c.rest(a, base+"/"+tabs[0].ID.String()+"/fields"), a.AccessToken, body, nil); err != nil {
		return false, err
	}
	return true, nil
}
