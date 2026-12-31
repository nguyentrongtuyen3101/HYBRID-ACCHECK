package jira

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"reqsentinel/api/internal/domain"
)

// Project kanban đơn giản: 2 screen scheme dùng chung screen 10 (đã có timetracking ở tab 2) và screen 11 (chưa có)
// → chỉ thêm vào tab đầu của screen 11, chạy lại lần nữa thì không đổi gì.
func TestEnsureScreenField(t *testing.T) {
	added := map[string]bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		path := strings.TrimPrefix(r.URL.Path, "/ex/jira/c1/rest/api/3")
		switch r.Method + " " + path {
		case "GET /project/DATVS":
			_, _ = io.WriteString(w, `{"id":"10005"}`)
		case "GET /issuetypescreenscheme/project":
			if r.URL.Query().Get("projectId") != "10005" {
				t.Errorf("projectId = %s", r.URL.Query().Get("projectId"))
			}
			_, _ = io.WriteString(w, `{"isLast":true,"values":[{"issueTypeScreenScheme":{"id":"20"},"projectIds":["10005"]}]}`)
		case "GET /issuetypescreenscheme/mapping":
			_, _ = io.WriteString(w, `{"isLast":true,"values":[{"issueTypeId":"default","screenSchemeId":"30"},{"issueTypeId":"10010","screenSchemeId":"31"},{"issueTypeId":"10007","screenSchemeId":"30"}]}`)
		case "GET /screenscheme":
			if ids := r.URL.Query()["id"]; strings.Join(ids, ",") != "30,31" {
				t.Errorf("screen scheme ids = %v", ids)
			}
			_, _ = io.WriteString(w, `{"isLast":true,"values":[{"id":30,"screens":{"default":10}},{"id":31,"screens":{"default":10,"create":11,"edit":11}}]}`)
		case "GET /screens/10/tabs":
			_, _ = io.WriteString(w, `[{"id":100,"name":"Field Tab"},{"id":101,"name":"More"}]`)
		case "GET /screens/10/tabs/100/fields":
			_, _ = io.WriteString(w, `[{"id":"summary"}]`)
		case "GET /screens/10/tabs/101/fields":
			_, _ = io.WriteString(w, `[{"id":"timetracking"}]`)
		case "GET /screens/11/tabs":
			_, _ = io.WriteString(w, `[{"id":110,"name":"Field Tab"}]`)
		case "GET /screens/11/tabs/110/fields":
			if added["11"] {
				_, _ = io.WriteString(w, `[{"id":"summary"},{"id":"timetracking"}]`)
				return
			}
			_, _ = io.WriteString(w, `[{"id":"summary"}]`)
		case "POST /screens/11/tabs/110/fields":
			if string(raw) != `{"fieldId":"timetracking"}` {
				t.Errorf("add body = %s", raw)
			}
			added["11"] = true
			_, _ = io.WriteString(w, `{"id":"timetracking","name":"Time tracking"}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	c := New(Config{SiteURL: "https://rs.atlassian.net", AuthURL: srv.URL, APIURL: srv.URL})
	a := domain.JiraAuth{CloudID: "c1", AccessToken: "A"}

	changed, err := c.EnsureScreenField(context.Background(), a, "DATVS", "timetracking")
	if err != nil || !changed || !added["11"] {
		t.Fatalf("first run: changed=%v err=%v added=%v", changed, err, added)
	}
	changed, err = c.EnsureScreenField(context.Background(), a, "DATVS", "timetracking")
	if err != nil || changed {
		t.Fatalf("second run should be a no-op: changed=%v err=%v", changed, err)
	}
}
