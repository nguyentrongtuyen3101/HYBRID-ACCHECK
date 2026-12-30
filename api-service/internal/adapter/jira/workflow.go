package jira

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"reqsentinel/api/internal/domain"
)

// Workflow của project (company-managed) được đọc rồi ghi lại bằng API workflow mới của Jira Cloud:
// POST /workflows (đọc), POST /statuses (tạo trạng thái còn thiếu), POST /workflows/update (ghi). Cần quyền quản trị
// Jira và scope manage:jira-configuration.

type wfStatus struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	StatusCategory  string `json:"statusCategory"`
	StatusReference string `json:"statusReference"`
}

type wfStatusRef struct {
	StatusReference string          `json:"statusReference"`
	Layout          json.RawMessage `json:"layout,omitempty"`
	Properties      json.RawMessage `json:"properties,omitempty"`
}

type wfLink struct {
	FromStatusReference string `json:"fromStatusReference"`
}

type wfTransition struct {
	ID                string   `json:"id"`
	Type              string   `json:"type"`
	Name              string   `json:"name"`
	ToStatusReference string   `json:"toStatusReference"`
	Links             []wfLink `json:"links"`
}

type workflow struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	IsEditable  bool              `json:"isEditable"`
	Version     json.RawMessage   `json:"version"`
	Statuses    []wfStatusRef     `json:"statuses"`
	Transitions []json.RawMessage `json:"transitions"`
}

func (c *Client) EnsureWorkflow(ctx context.Context, a domain.JiraAuth, projectKey string, spec []domain.JiraStatusSpec) (bool, error) {
	var proj struct {
		ID         json.Number `json:"id"`
		IssueTypes []struct {
			ID string `json:"id"`
		} `json:"issueTypes"`
	}
	if err := c.api(ctx, http.MethodGet, c.rest(a, "/project/"+url.PathEscape(projectKey)), a.AccessToken, nil, &proj); err != nil {
		return false, err
	}
	ids, names, cats, err := c.statusIDs(ctx, a, spec)
	if err != nil {
		return false, err
	}

	pairs := make([]map[string]string, 0, len(proj.IssueTypes))
	for _, it := range proj.IssueTypes {
		pairs = append(pairs, map[string]string{"projectId": proj.ID.String(), "issueTypeId": it.ID})
	}
	if len(pairs) == 0 {
		return false, domain.JiraRejected("project " + projectKey + " has no issue types")
	}
	var read struct {
		Workflows []workflow `json:"workflows"`
		Statuses  []wfStatus `json:"statuses"`
	}
	if err := c.api(ctx, http.MethodPost, c.rest(a, "/workflows"), a.AccessToken,
		map[string]any{"projectAndIssueTypes": pairs}, &read); err != nil {
		return false, err
	}
	refStatus := map[string]wfStatus{} // statusReference → trạng thái
	for _, st := range read.Statuses {
		refStatus[st.StatusReference] = st
	}

	changed := false
	done := map[string]bool{}
	for _, wf := range read.Workflows {
		if done[wf.ID] {
			continue
		}
		done[wf.ID] = true
		body, ok, err := planWorkflow(wf, refStatus, spec, ids, names, cats)
		if err != nil {
			return changed, err
		}
		if !ok {
			continue // đã đúng
		}
		// Cho Jira kiểm tra trước: có lỗi thì không ghi, trả lỗi kèm lý do.
		var check struct {
			Errors []struct {
				Message string `json:"message"`
				Level   string `json:"level"`
			} `json:"errors"`
		}
		if err := c.api(ctx, http.MethodPost, c.rest(a, "/workflows/update/validation"), a.AccessToken,
			map[string]any{"payload": body, "validationOptions": map[string]any{"levels": []string{"ERROR"}}}, &check); err != nil {
			return changed, err
		}
		var problems []string
		for _, e := range check.Errors {
			if e.Level == "ERROR" {
				problems = append(problems, e.Message)
			}
		}
		if len(problems) > 0 {
			return changed, domain.JiraRejected("workflow '" + wf.Name + "': " + strings.Join(problems, "; "))
		}
		if err := c.api(ctx, http.MethodPost, c.rest(a, "/workflows/update"), a.AccessToken, body, nil); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// statusIDs: id trạng thái Jira (dùng chung toàn site) cho từng trạng thái trong spec, tạo mới cái còn thiếu.
func (c *Client) statusIDs(ctx context.Context, a domain.JiraAuth, spec []domain.JiraStatusSpec) (
	ids map[domain.IssueStatus]string, names, cats map[string]string, err error) {
	// /statuses/search trả cả trạng thái chưa dùng trong workflow nào (/status thì không, nhưng tên vẫn bị chiếm).
	type found struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		StatusCategory string `json:"statusCategory"`
		Scope          *struct {
			Type string `json:"type"`
		} `json:"scope"`
	}
	var all []found
	for start := 0; start < 5000; {
		var page struct {
			IsLast bool    `json:"isLast"`
			Values []found `json:"values"`
		}
		q := url.Values{"startAt": {strconv.Itoa(start)}, "maxResults": {"200"}}
		if err := c.api(ctx, http.MethodGet, c.rest(a, "/statuses/search?"+q.Encode()), a.AccessToken, nil, &page); err != nil {
			return nil, nil, nil, err
		}
		all = append(all, page.Values...)
		if page.IsLast || len(page.Values) == 0 {
			break
		}
		start += len(page.Values)
	}
	ids, names, cats = map[domain.IssueStatus]string{}, map[string]string{}, map[string]string{}
	for _, sp := range spec {
		// tên chuẩn trước, rồi tới các tên khác
		for _, n := range sp.Names {
			for _, st := range all {
				if st.Scope != nil && st.Scope.Type != "" && st.Scope.Type != "GLOBAL" {
					continue // trạng thái riêng của project team-managed
				}
				if strings.EqualFold(strings.TrimSpace(st.Name), n) {
					ids[sp.Status], names[st.ID], cats[st.ID] = st.ID, st.Name, st.StatusCategory
					break
				}
			}
			if ids[sp.Status] != "" {
				break
			}
		}
	}
	var missing []map[string]string
	var missingSpec []domain.JiraStatusSpec
	for _, sp := range spec {
		if ids[sp.Status] == "" {
			missing = append(missing, map[string]string{"name": sp.Names[0], "statusCategory": sp.Category,
				"description": "Created by ReqSentinel"})
			missingSpec = append(missingSpec, sp)
		}
	}
	if len(missing) > 0 {
		var created []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := c.api(ctx, http.MethodPost, c.rest(a, "/statuses"), a.AccessToken,
			map[string]any{"scope": map[string]string{"type": "GLOBAL"}, "statuses": missing}, &created); err != nil {
			return nil, nil, nil, err
		}
		for _, sp := range missingSpec {
			for _, cr := range created {
				if strings.EqualFold(cr.Name, sp.Names[0]) {
					ids[sp.Status], names[cr.ID], cats[cr.ID] = cr.ID, cr.Name, sp.Category
				}
			}
			if ids[sp.Status] == "" {
				return nil, nil, nil, domain.JiraRejected("status " + sp.Names[0] + " was not created")
			}
		}
	}
	return ids, names, cats, nil
}

// planWorkflow: thân request /workflows/update để workflow wf có đúng các trạng thái và luật chuyển trong spec;
// ok=false nếu wf đã đúng.
func planWorkflow(wf workflow, refStatus map[string]wfStatus, spec []domain.JiraStatusSpec,
	ids map[domain.IssueStatus]string, names, cats map[string]string) (body map[string]any, ok bool, err error) {
	// statusReference đang dùng trong wf của từng id trạng thái
	refOf := map[string]string{}
	for _, sr := range wf.Statuses {
		if st, found := refStatus[sr.StatusReference]; found {
			refOf[st.ID] = sr.StatusReference
		}
	}
	ref := func(s domain.IssueStatus) string {
		id := ids[s]
		if r := refOf[id]; r != "" {
			return r
		}
		return id
	}

	// So với hiện trạng: tập trạng thái và (đích → các nguồn) của transition không phải INITIAL.
	var initial map[string]any
	current := map[string]string{}
	// Hành động của transition cũ (vd điền / xoá trường resolution) chép sang transition mới cùng nhóm Done / chưa Done.
	var doneActions, openActions []any
	for _, raw := range wf.Transitions {
		var t wfTransition
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, false, err
		}
		if t.Type == "INITIAL" {
			if initial == nil {
				_ = json.Unmarshal(raw, &initial)
			}
			continue
		}
		var full struct {
			Actions []map[string]any `json:"actions"`
		}
		_ = json.Unmarshal(raw, &full)
		acts := make([]any, 0, len(full.Actions))
		for _, ac := range full.Actions {
			delete(ac, "id")
			acts = append(acts, ac)
		}
		if refStatus[t.ToStatusReference].StatusCategory == "DONE" {
			if doneActions == nil {
				doneActions = acts
			}
		} else if openActions == nil {
			openActions = acts
		}
		key := refStatus[t.ToStatusReference].ID
		if key == "" {
			key = t.ToStatusReference
		}
		current[key] += "|" + sources(t, refStatus)
	}
	want := map[string]string{}
	wantIDs := map[string]bool{}
	for _, sp := range spec {
		wantIDs[ids[sp.Status]] = true
		from := make([]string, 0, len(sp.From))
		for _, f := range sp.From {
			from = append(from, ids[f])
		}
		sort.Strings(from)
		want[ids[sp.Status]] = "|" + strings.Join(from, ",")
	}
	sameStatuses := len(refOf) == len(wantIDs)
	for id := range refOf {
		sameStatuses = sameStatuses && wantIDs[id]
	}
	initialOK := initial != nil && refStatus[str(initial["toStatusReference"])].ID == ids[domain.IssueTodo]
	if sameStatuses && initialOK && equalMaps(current, want) {
		return nil, false, nil
	}
	if !wf.IsEditable {
		return nil, false, domain.JiraRejected("workflow '" + wf.Name + "' is not editable")
	}

	// Trạng thái: giữ bố cục của trạng thái có sẵn, thêm trạng thái mới; bỏ trạng thái thừa (issue dời sang trạng
	// thái cùng nhóm).
	layout := map[string]wfStatusRef{}
	for _, sr := range wf.Statuses {
		layout[sr.StatusReference] = sr
	}
	statuses := []map[string]string{}
	wfStatuses := []map[string]any{}
	for i, sp := range spec {
		id, r := ids[sp.Status], ref(sp.Status)
		statuses = append(statuses, map[string]string{"id": id, "name": names[id], "statusCategory": cats[id],
			"statusReference": r})
		entry := map[string]any{"statusReference": r, "properties": map[string]any{},
			"layout": map[string]any{"x": 220 * i, "y": 0}}
		if old, found := layout[r]; found {
			if len(old.Properties) > 0 && string(old.Properties) != "null" {
				entry["properties"] = old.Properties
			}
			if len(old.Layout) > 0 && string(old.Layout) != "null" {
				entry["layout"] = old.Layout
			}
		}
		wfStatuses = append(wfStatuses, entry)
	}
	byCategory := map[string]domain.IssueStatus{"TODO": domain.IssueTodo, "IN_PROGRESS": domain.IssueInProgress,
		"DONE": domain.IssueDone}
	mappings := []map[string]string{}
	for id, r := range refOf {
		if wantIDs[id] {
			continue
		}
		// trạng thái bị bỏ vẫn phải có trong danh sách trạng thái của request để Jira hiểu tham chiếu của nó
		old := refStatus[r]
		statuses = append(statuses, map[string]string{"id": old.ID, "name": old.Name, "statusCategory": old.StatusCategory,
			"statusReference": r})
		to, found := byCategory[refStatus[r].StatusCategory]
		if !found {
			to = domain.IssueTodo
		}
		mappings = append(mappings, map[string]string{"oldStatusReference": r, "newStatusReference": ref(to)})
	}
	sort.Slice(mappings, func(i, j int) bool { return mappings[i]["oldStatusReference"] < mappings[j]["oldStatusReference"] })

	// Transition: giữ transition tạo issue (trỏ về To Do), thay các transition khác bằng một transition cho mỗi
	// trạng thái đích, nối từ các trạng thái được phép.
	if initial == nil {
		initial = map[string]any{"id": "1", "type": "INITIAL", "name": "Create", "links": []any{}}
	}
	initial["toStatusReference"] = ref(domain.IssueTodo)
	transitions := []any{initial}
	for i, sp := range spec {
		links := []map[string]string{}
		for _, f := range sp.From {
			links = append(links, map[string]string{"fromStatusReference": ref(f)})
		}
		tr := map[string]any{
			"id": strconv.Itoa(101 + 10*i), "type": "DIRECTED", "name": names[ids[sp.Status]],
			"toStatusReference": ref(sp.Status), "links": links, "properties": map[string]any{},
		}
		if acts := openActions; sp.Category == "DONE" {
			if doneActions != nil {
				tr["actions"] = doneActions
			}
		} else if acts != nil {
			tr["actions"] = acts
		}
		transitions = append(transitions, tr)
	}
	update := map[string]any{"id": wf.ID, "version": wf.Version, "statuses": wfStatuses, "transitions": transitions,
		"changeSummary": "ReqSentinel statuses"}
	if len(mappings) > 0 {
		update["defaultStatusMappings"] = mappings
	}
	return map[string]any{"statuses": statuses, "workflows": []any{update}}, true, nil
}

// sources: danh sách id trạng thái nguồn (đã sắp xếp) của transition; "*" nếu là transition GLOBAL (từ mọi trạng thái).
func sources(t wfTransition, refStatus map[string]wfStatus) string {
	if t.Type == "GLOBAL" {
		return "*"
	}
	from := make([]string, 0, len(t.Links))
	for _, l := range t.Links {
		id := refStatus[l.FromStatusReference].ID
		if id == "" {
			id = l.FromStatusReference
		}
		from = append(from, id)
	}
	sort.Strings(from)
	return strings.Join(from, ",")
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func str(v any) string {
	s, _ := v.(string)
	return s
}
