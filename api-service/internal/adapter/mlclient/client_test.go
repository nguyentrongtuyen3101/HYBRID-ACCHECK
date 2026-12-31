package mlclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWithBearerAddsAuthorizationHeader(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "internal-1", time.Second).WithBearer("hf_test")
	if _, err := c.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer hf_test" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
}

func TestWithBearerEmptyLeavesClientAlone(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "", time.Second).WithBearer("").Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "" {
		t.Fatalf("unexpected Authorization %q", gotAuth)
	}
}
