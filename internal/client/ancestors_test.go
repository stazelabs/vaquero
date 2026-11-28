package client_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/client"
)

// Run Y: every request names this process's ancestors, nearest first, so
// the server can find the agent session a command runs in.
func TestRequestsSendAncestors(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Vaquero-Ancestors")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := &client.Client{BaseURL: srv.URL, Token: "tok"}
	if err := c.Do(context.Background(), "GET", "/api/v1/me", nil, nil); err != nil {
		t.Fatal(err)
	}
	if got == "" || got != client.Ancestors() {
		t.Fatalf("Vaquero-Ancestors %q, want %q", got, client.Ancestors())
	}
	if first, _, _ := strings.Cut(got, ","); first != strconv.Itoa(os.Getppid()) {
		t.Fatalf("nearest %s, want the parent %d", first, os.Getppid())
	}
}
