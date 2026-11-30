package middleware

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// slowServer is a real server whose ReadTimeout is readTimeout, every
// request passing through UploadDeadline(read, write) to a handler that
// reads the whole body: 200 with the byte count, else 500 naming whether
// the read ran past its deadline.
func slowServer(t *testing.T, readTimeout, read, write time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(UploadDeadline(read, write)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		switch {
		case errors.Is(err, os.ErrDeadlineExceeded):
			http.Error(w, "deadline", http.StatusInternalServerError)
		case err != nil:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		default:
			_, _ = io.WriteString(w, strings.Repeat("x", int(n)))
		}
	})))
	srv.Config.ReadTimeout = readTimeout
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

// slowPost posts six 10-byte chunks 100 ms apart (about 600 ms in all)
// and returns the status, or an error when the connection failed.
func slowPost(t *testing.T, url string) (int, string, error) {
	t.Helper()
	pr, pw := io.Pipe()
	go func() {
		for range 6 {
			time.Sleep(100 * time.Millisecond)
			if _, err := pw.Write([]byte("0123456789")); err != nil {
				return
			}
		}
		_ = pw.Close()
	}()
	req, err := http.NewRequest(http.MethodPost, url, pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		_ = pr.CloseWithError(err)
		return 0, "", err
	}
	defer func() { _ = res.Body.Close() }()
	_ = pr.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), nil
}

// TestUploadDeadlineExtended: with a 200 ms ReadTimeout, an upload route's
// body that takes about 600 ms to arrive is read whole, while the same
// slow body to any other route runs out of time (VAQ-114).
func TestUploadDeadlineExtended(t *testing.T) {
	srv := slowServer(t, 200*time.Millisecond, 5*time.Second, 6*time.Second)
	for _, p := range []string{"/api/v1/tickets/VAQ-1/attachments", "/t/VAQ-1/attachments", "/p/VAQ/drafts/D1/attachments"} {
		status, body, err := slowPost(t, srv.URL+p)
		if err != nil || status != http.StatusOK || len(body) != 60 {
			t.Errorf("%s: %d %q %v", p, status, body, err)
		}
	}
	status, body, err := slowPost(t, srv.URL+"/api/v1/tickets")
	if err == nil && status == http.StatusOK {
		t.Fatalf("a slow body to a non-upload route was read: %d %q", status, body)
	}
}

// TestUploadDeadlinePasses: an upload whose body is slower than the
// upload deadline fails with os.ErrDeadlineExceeded, the error the
// handlers answer with 408.
func TestUploadDeadlinePasses(t *testing.T) {
	srv := slowServer(t, 0, 250*time.Millisecond, 5*time.Second)
	status, body, err := slowPost(t, srv.URL+"/api/v1/tickets/VAQ-1/attachments")
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusInternalServerError || !strings.HasPrefix(body, "deadline") {
		t.Fatalf("%d %q", status, body)
	}
}

// TestUploadDeadlineOnlyOnRead: a handler that answers without reading the
// body (the token check, the sign-in gate) never moves the deadlines; a
// recorder, which takes none, still serves.
func TestUploadDeadlineOnlyOnRead(t *testing.T) {
	var body io.Reader
	h := UploadDeadline(time.Hour, time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = r.Body
		w.WriteHeader(http.StatusUnauthorized)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/tickets/VAQ-1/attachments", strings.NewReader("x")))
	db, ok := body.(*deadlineBody)
	if !ok || db.set || rec.Code != http.StatusUnauthorized {
		t.Fatalf("%T %v %d", body, ok && db.set, rec.Code)
	}
	if b, err := io.ReadAll(db); err != nil || string(b) != "x" || !db.set {
		t.Fatalf("read %q %v set %v", b, err, db.set)
	}
	// Not an upload route: the body is left as it was.
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/tickets", strings.NewReader("x")))
	if _, ok := body.(*deadlineBody); ok {
		t.Fatal("a non-upload body was wrapped")
	}
}
