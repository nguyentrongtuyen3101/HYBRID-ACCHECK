package jira

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"reqsentinel/api/internal/domain"
)

// Workflow kanban đơn giản của Jira (Backlog, Selected for Development, In Progress, Done; transition GLOBAL) được
// đổi sang 7 trạng thái ReqSentinel: tạo trạng thái còn thiếu, bỏ Backlog / Selected (dời issue sang To Do).
func TestEnsureWorkflow(t *testing.T) {
	var updates []map[string]any
	validated := 0
	var created string
	wfJSON := `{"workflows":[{"id":"wf1","name":"Software Simplified Workflow for Project RS","isEditable":true,
		"version":{"id":"v1","versionNumber":3},
		"statuses":[{"statusReference":"r-backlog","layout":{"x":1,"y":2},"properties":{}},
			{"statusReference":"r-sel","properties":{}},{"statusReference":"r-ip","properties":{"a":"b"}},
			{"statusReference":"r-done","properties":{}}],
		"transitions":[{"id":"1","type":"INITIAL","name":"Create","toStatusReference":"r-backlog","links":[],"properties":{"x":"y"}},
			{"id":"11","type":"GLOBAL","name":"Backlog","toStatusReference":"r-backlog","links":[],
				"actions":[{"ruleKey":"system:update-field","parameters":{"field":"resolution","value":""},"id":"a1"}]},
			{"id":"21","type":"GLOBAL","name":"Done","toStatusReference":"r-done","links":[],
				"actions":[{"ruleKey":"system:update-field","parameters":{"field":"resolution","value":"10000"},"id":"a2"}]}]}],
		"statuses":[{"id":"10000","name":"Backlog","statusCategory":"TODO","statusReference":"r-backlog"},
			{"id":"10001","name":"Selected for Development","statusCategory":"TODO","statusReference":"r-sel"},
			{"id":"3","name":"In Progress","statusCategory":"IN_PROGRESS","statusReference":"r-ip"},
			{"id":"10002","name":"Done","statusCategory":"DONE","statusReference":"r-done"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		base := "/ex/jira/c1/rest/api/3"
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, base) {
		case "GET /project/RS":
			_, _ = io.WriteString(w, `{"id":"10050","issueTypes":[{"id":"1"},{"id":"2"}]}`)
		case "GET /statuses/search":
			if r.URL.Query().Get("startAt") == "0" {
				_, _ = io.WriteString(w, `{"isLast":false,"values":[{"id":"10000","name":"Backlog","statusCategory":"TODO","scope":{"type":"GLOBAL"}},
				{"id":"10001","name":"Selected for Development","statusCategory":"TODO","scope":{"type":"GLOBAL"}},
				{"id":"3","name":"In Progress","statusCategory":"IN_PROGRESS","scope":{"type":"GLOBAL"}},
				{"id":"10002","name":"Done","statusCategory":"DONE","scope":{"type":"GLOBAL"}}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"isLast":true,"values":[{"id":"10003","name":"To Do","statusCategory":"TODO","scope":{"type":"GLOBAL"}},
				{"id":"10009","name":"Pending","statusCategory":"IN_PROGRESS","scope":{"type":"PROJECT","project":{"id":"9"}}},
				{"id":"10004","name":"IN REVIEW","statusCategory":"IN_PROGRESS"},
				{"id":"10005","name":"Reopened","statusCategory":"TODO","scope":{"type":"GLOBAL"}}]}`)
		case "POST /statuses":
			created = string(raw)
			_, _ = io.WriteString(w, `[{"id":"20001","name":"Pending"},{"id":"20003","name":"Cancel"}]`)
		case "POST /workflows":
			if !strings.Contains(string(raw), `"issueTypeId":"2"`) || !strings.Contains(string(raw), `"projectId":"10050"`) {
				t.Errorf("read body = %s", raw)
			}
			_, _ = io.WriteString(w, wfJSON)
		case "POST /workflows/update/validation":
			validated++
			_, _ = io.WriteString(w, `{"errors":[{"level":"WARNING","message":"unreachable"}]}`)
		case "POST /workflows/update":
			var b map[string]any
			_ = json.Unmarshal(raw, &b)
			updates = append(updates, b)
			_, _ = io.WriteString(w, `{}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	c := New(Config{SiteURL: "https://rs.atlassian.net", AuthURL: srv.URL, APIURL: srv.URL})
	a := domain.JiraAuth{CloudID: "c1", AccessToken: "A"}
	changed, err := c.EnsureWorkflow(context.Background(), a, "RS", domain.JiraWorkflow())
	if err != nil || !changed || len(updates) != 1 || validated != 1 {
		t.Fatalf("changed=%v err=%v updates=%d", changed, err, len(updates))
	}
	// Pending riêng của project khác không dùng; In Review dùng cho Review
	for _, want := range []string{`"name":"Pending"`, `"name":"Cancel"`, `"type":"GLOBAL"`} {
		if !strings.Contains(created, want) {
			t.Errorf("created %s missing %s", created, want)
		}
	}
	if strings.Contains(created, "Review") || strings.Contains(created, "To Do") || strings.Contains(created, "Reopened") {
		t.Errorf("must reuse existing statuses: %s", created)
	}

	u := updates[0]
	statuses := u["statuses"].([]any)
	names := []string{}
	for _, s := range statuses {
		names = append(names, s.(map[string]any)["name"].(string))
	}
	// 7 trạng thái, sau đó là 2 trạng thái bị bỏ (Jira cần để hiểu khai báo dời issue)
	if strings.Join(names, ",") != "To Do,In Progress,Pending,IN REVIEW,Reopened,Done,Cancel,Backlog,Selected for Development" {
		t.Fatalf("statuses = %v", names)
	}
	wf := u["workflows"].([]any)[0].(map[string]any)
	if wf["id"] != "wf1" || wf["version"].(map[string]any)["id"] != "v1" {
		t.Fatalf("workflow id/version = %v %v", wf["id"], wf["version"])
	}
	// In Progress giữ statusReference + thuộc tính cũ
	ip := wf["statuses"].([]any)[1].(map[string]any)
	if ip["statusReference"] != "r-ip" || ip["properties"].(map[string]any)["a"] != "b" {
		t.Fatalf("in progress = %v", ip)
	}
	maps, _ := json.Marshal(wf["defaultStatusMappings"])
	if string(maps) != `[{"newStatusReference":"10003","oldStatusReference":"r-backlog"},{"newStatusReference":"10003","oldStatusReference":"r-sel"}]` {
		t.Fatalf("mappings = %s", maps)
	}
	tr := wf["transitions"].([]any)
	if len(tr) != 8 {
		t.Fatalf("transitions = %d", len(tr))
	}
	init := tr[0].(map[string]any)
	if init["type"] != "INITIAL" || init["toStatusReference"] != "10003" || init["properties"].(map[string]any)["x"] != "y" {
		t.Fatalf("initial = %v", init)
	}
	reopen := tr[5].(map[string]any) // Reopened: từ mọi trạng thái khác (cả Done, Cancel)
	if reopen["name"] != "Reopened" || reopen["toStatusReference"] != "10005" || len(reopen["links"].([]any)) != 6 {
		t.Fatalf("reopened = %v", reopen)
	}
	acts, _ := json.Marshal([]any{tr[1].(map[string]any)["actions"], tr[6].(map[string]any)["actions"], tr[7].(map[string]any)["actions"]})
	if string(acts) != `[[{"parameters":{"field":"resolution","value":""},"ruleKey":"system:update-field"}],`+
		`[{"parameters":{"field":"resolution","value":"10000"},"ruleKey":"system:update-field"}],`+
		`[{"parameters":{"field":"resolution","value":"10000"},"ruleKey":"system:update-field"}]]` {
		t.Fatalf("actions (To Do, Done, Cancel) = %s", acts)
	}
	done := tr[6].(map[string]any) // Done: chỉ từ 5 trạng thái đang xử lý
	links, _ := json.Marshal(done["links"])
	if done["toStatusReference"] != "r-done" || !strings.Contains(string(links), `"r-ip"`) || strings.Contains(string(links), "20003") ||
		len(done["links"].([]any)) != 5 {
		t.Fatalf("done = %v", done)
	}

	// Workflow đã đúng (lấy đúng kết quả vừa gửi) thì không ghi lại.
	refStatus := map[string]wfStatus{}
	for _, s := range statuses[:7] {
		m := s.(map[string]any)
		refStatus[m["statusReference"].(string)] = wfStatus{ID: m["id"].(string), StatusReference: m["statusReference"].(string)}
	}
	var after workflow
	b, _ := json.Marshal(wf)
	_ = json.Unmarshal(b, &after)
	after.IsEditable = false
	ids := map[domain.IssueStatus]string{}
	for i, sp := range domain.JiraWorkflow() {
		ids[sp.Status] = statuses[i].(map[string]any)["id"].(string)
	}
	if _, ok, err := planWorkflow(after, refStatus, domain.JiraWorkflow(), ids, nil, nil); ok || err != nil {
		t.Fatalf("conforming workflow must be left alone: ok=%v err=%v", ok, err)
	}
}
