package jira

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"reqsentinel/api/internal/domain"
)

// fakeAtlassian: máy chủ OAuth + cổng API giả.
func fakeAtlassian(t *testing.T, bodies map[string]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies[r.Method+" "+r.URL.Path] = string(raw)
		switch r.Method + " " + r.URL.Path {
		case "POST /oauth/token":
			var b map[string]string
			_ = json.Unmarshal(raw, &b)
			if b["code"] == "bad" || b["refresh_token"] == "revoked" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, `{"access_token":"A","refresh_token":"R","expires_in":3600}`)
		case "GET /oauth/token/accessible-resources":
			_, _ = io.WriteString(w, `[{"id":"other","url":"https://x.atlassian.net"},{"id":"c1","url":"https://rs.atlassian.net/"}]`)
		case "GET /ex/jira/c1/rest/api/3/myself":
			if r.Header.Get("Authorization") != "Bearer A" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"accountId":"acc1","displayName":"An"}`)
		case "GET /ex/jira/c1/rest/api/3/issue/RS-404":
			w.WriteHeader(http.StatusNotFound)
		case "POST /ex/jira/c1/rest/api/3/issue":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"errorMessages":[],"errors":{"summary":"required"}}`)
		case "PUT /ex/jira/c1/rest/api/3/issue/RS-1/assignee":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
}

func TestClient(t *testing.T) {
	bodies := map[string]string{}
	srv := fakeAtlassian(t, bodies)
	defer srv.Close()
	c := New(Config{SiteURL: "https://rs.atlassian.net", AuthURL: srv.URL, APIURL: srv.URL, ClientID: "id",
		ClientSecret: "secret", RedirectURL: "http://web/jira/callback"})
	ctx := context.Background()

	u, _ := url.Parse(c.AuthorizeURL("st"))
	q := u.Query()
	if q.Get("state") != "st" || q.Get("scope") != Scopes || q.Get("redirect_uri") != "http://web/jira/callback" ||
		strings.Contains(u.RawQuery, "+") {
		t.Fatalf("authorize url = %s", u)
	}

	tok, err := c.Exchange(ctx, "good")
	if err != nil || tok.Access != "A" || tok.Refresh != "R" {
		t.Fatalf("exchange = %+v %v", tok, err)
	}
	if !strings.Contains(bodies["POST /oauth/token"], `"client_secret":"secret"`) {
		t.Fatalf("token body = %s", bodies["POST /oauth/token"])
	}
	if _, err := c.Exchange(ctx, "bad"); !errors.Is(err, domain.ErrJiraConnectInvalid) {
		t.Fatalf("bad code err = %v", err)
	}
	if _, err := c.Refresh(ctx, "revoked"); !errors.Is(err, domain.ErrJiraNotConnected) {
		t.Fatalf("revoked refresh err = %v", err)
	}

	cloud, err := c.CloudID(ctx, "A")
	if err != nil || cloud != "c1" {
		t.Fatalf("cloud = %q %v", cloud, err)
	}
	a := domain.JiraAuth{CloudID: "c1", AccessToken: "A"}
	if me, err := c.Myself(ctx, a); err != nil || me.AccountID != "acc1" {
		t.Fatalf("myself = %+v %v", me, err)
	}
	if _, err := c.Myself(ctx, domain.JiraAuth{CloudID: "c1", AccessToken: "old"}); !errors.Is(err, domain.ErrJiraNotConnected) {
		t.Fatalf("401 err = %v", err)
	}
	if _, err := c.Issue(ctx, a, "RS-404"); !errors.Is(err, domain.ErrJiraIssueNotFound) {
		t.Fatalf("404 err = %v", err)
	}
	_, err = c.CreateIssue(ctx, a, domain.JiraNewIssue{ProjectKey: "RS"})
	var de *domain.Error
	if !errors.As(err, &de) || de.Code != "jira_rejected" || de.Params["message"] != "summary: required" {
		t.Fatalf("rejected err = %v", err)
	}
	if err := c.Assign(ctx, a, "RS-1", ""); err != nil || bodies["PUT /ex/jira/c1/rest/api/3/issue/RS-1/assignee"] != `{"accountId":null}` {
		t.Fatalf("unassign: %v %s", err, bodies["PUT /ex/jira/c1/rest/api/3/issue/RS-1/assignee"])
	}
}

func TestCloudIDRejectsOtherSite(t *testing.T) {
	srv := fakeAtlassian(t, map[string]string{})
	defer srv.Close()
	c := New(Config{SiteURL: "https://nvit.atlassian.net", AuthURL: srv.URL, APIURL: srv.URL})
	if _, err := c.CloudID(context.Background(), "A"); !errors.Is(err, domain.ErrJiraSiteNotAllowed) {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateProjectAndReportAccounts(t *testing.T) {
	var got map[string]any
	var reportBody string
	reportStatus := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch r.Method + " " + r.URL.Path {
		case "POST /ex/jira/c1/rest/api/3/project":
			_ = json.Unmarshal(raw, &got)
			if got["key"] == "DUP" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"errors":{"projectKey":"A project with that project key already exists."}}`)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"self":"x","id":10010,"key":"QLTV"}`)
		case "GET /ex/jira/c1/rest/api/3/project/search":
			if r.URL.Query().Get("expand") != "lead" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"isLast":true,"values":[{"id":"10000","key":"RS","name":"ReqSentinel","lead":{"accountId":"acc1"}}]}`)
		case "POST /app/report-accounts/":
			reportBody = string(raw)
			w.Header().Set("Cycle-Period", "86400")
			w.WriteHeader(reportStatus)
			if reportStatus == http.StatusOK {
				_, _ = io.WriteString(w, `{"accounts":[{"accountId":"acc2","status":"closed"},{"accountId":"acc3","status":"updated"}]}`)
			}
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	c := New(Config{SiteURL: "https://rs.atlassian.net", AuthURL: srv.URL, APIURL: srv.URL})
	ctx := context.Background()
	a := domain.JiraAuth{CloudID: "c1", AccessToken: "A"}

	p, err := c.CreateProject(ctx, a, domain.JiraNewProject{Key: "QLTV", Name: "Quản lý thư viện", LeadAccountID: "acc1"})
	if err != nil || p.ID != "10010" || p.Key != "QLTV" {
		t.Fatalf("create = %+v %v", p, err)
	}
	if got["projectTypeKey"] != "software" || got["leadAccountId"] != "acc1" || got["projectTemplateKey"] != projectTemplate {
		t.Fatalf("create body = %v", got)
	}
	_, err = c.CreateProject(ctx, a, domain.JiraNewProject{Key: "DUP", Name: "x", LeadAccountID: "acc1"})
	var de *domain.Error
	if !errors.As(err, &de) || !strings.Contains(de.Params["message"].(string), "projectKey") {
		t.Fatalf("dup err = %v", err)
	}

	ps, err := c.Projects(ctx, a)
	if err != nil || len(ps) != 1 || ps[0].ID != "10000" || ps[0].LeadAccountID != "acc1" {
		t.Fatalf("projects = %+v %v", ps, err)
	}

	at := time.Date(2026, 12, 29, 1, 2, 3, 4_000_000, time.FixedZone("ICT", 7*3600))
	res, err := c.ReportAccounts(ctx, "A", []domain.JiraAccountReport{{AccountID: "acc2", UpdatedAt: at}})
	if err != nil || len(res.Closed) != 1 || res.Closed[0] != "acc2" || len(res.Updated) != 1 || res.Cycle != 24*time.Hour {
		t.Fatalf("report = %+v %v", res, err)
	}
	if reportBody != `{"accounts":[{"accountId":"acc2","updatedAt":"2026-12-28T18:02:03.004Z"}]}` {
		t.Fatalf("report body = %s", reportBody)
	}
	reportStatus = http.StatusNoContent
	if res, err := c.ReportAccounts(ctx, "A", nil); err != nil || len(res.Closed)+len(res.Updated) != 0 {
		t.Fatalf("204 report = %+v %v", res, err)
	}
	reportStatus = http.StatusTooManyRequests
	if _, err := c.ReportAccounts(ctx, "A", nil); !errors.Is(err, domain.ErrJiraUnavailable) {
		t.Fatalf("429 err = %v", err)
	}
}

func TestProjectRoles(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+string(raw))
		base := "/ex/jira/c1/rest/api/3/project/RS/role"
		switch r.Method + " " + r.URL.Path {
		case "GET " + base:
			_, _ = io.WriteString(w, `{"Administrators":"https://x/rest/api/3/project/RS/role/10002",
				"Member":"https://x/rest/api/3/project/RS/role/10000"}`)
		case "GET " + base + "/10002":
			_, _ = io.WriteString(w, `{"id":10002,"name":"Administrators","actors":[
				{"type":"atlassian-user-role-actor","actorUser":{"accountId":"acc1"}},
				{"type":"atlassian-group-role-actor","actorGroup":{"name":"jira-admins"}}]}`)
		case "GET " + base + "/10000":
			_, _ = io.WriteString(w, `{"id":10000,"name":"Member","actors":[]}`)
		case "POST " + base + "/10000":
			_, _ = io.WriteString(w, `{}`)
		case "DELETE " + base + "/10002":
			if r.URL.Query().Get("user") == "gone" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	c := New(Config{SiteURL: "https://rs.atlassian.net", AuthURL: srv.URL, APIURL: srv.URL})
	ctx := context.Background()
	a := domain.JiraAuth{CloudID: "c1", AccessToken: "A"}

	roles, err := c.ProjectRoles(ctx, a, "RS")
	if err != nil || len(roles) != 2 || roles[0].ID != "10002" || roles[0].Name != "Administrators" ||
		len(roles[0].Accounts) != 1 || roles[0].Accounts[0] != "acc1" || roles[1].ID != "10000" || len(roles[1].Accounts) != 0 {
		t.Fatalf("roles = %+v %v", roles, err)
	}
	calls = nil
	if err := c.AddRoleActor(ctx, a, "RS", "10000", "acc2"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveRoleActor(ctx, a, "RS", "10002", "acc1"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemoveRoleActor(ctx, a, "RS", "10002", "gone"); err != nil {
		t.Fatalf("404 on remove must be ignored: %v", err)
	}
	if !strings.Contains(calls[0], `POST /ex/jira/c1/rest/api/3/project/RS/role/10000? {"user":["acc2"]}`) ||
		!strings.Contains(calls[1], "DELETE /ex/jira/c1/rest/api/3/project/RS/role/10002?user=acc1") {
		t.Fatalf("calls = %q", calls)
	}
}
