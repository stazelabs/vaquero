package middleware

import (
	"io"
	"net/http"
	"time"
)

// UploadReadTime and UploadWriteTime are an upload route's deadlines
// (VAQ-114), in place of the server's ReadTimeout (30 s) and WriteTimeout
// (60 s), which a 10 MB file on a slow link can't meet: over a tunnel at
// 250 KB/s the read ran out at 30 s. 5 minutes carries MaxUpload (about
// 10.06 MB, 80.5 Mbit) at about 270 Kbit/s: 80.5 Mbit / 300 s ≈ 268 Kbit/s.
// The write deadline is a minute longer, for the blob store's put
// (blobs.PutTimeout is 50 s for 10 MB) and the answer.
//
// The cost: a slow client holds its connection (and up to MaxUpload of
// body) for up to 6 minutes rather than 1. The body stays bounded by the
// route's limit, so the longer deadline lets no one send more, only more
// slowly.
const (
	UploadReadTime  = 5 * time.Minute
	UploadWriteTime = 6 * time.Minute
)

// UploadDeadline gives an upload route (IsUpload) read and write
// deadlines of read and write from the first read of its body, through
// http.ResponseController; every other request keeps the server's.
//
// The deadlines move only when a handler first reads the body, never
// before, so a request the sign-in gate or the API token refuses (which
// answer without reading it) keeps the server's deadlines, including
// for the server's own discard of the unread body after that answer.
// Tests pass short durations; the router passes UploadReadTime and
// UploadWriteTime.
func UploadDeadline(read, write time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if IsUpload(r) && r.Body != nil && r.Body != http.NoBody {
				r.Body = &deadlineBody{ReadCloser: r.Body, rc: http.NewResponseController(w), read: read, write: write}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// deadlineBody sets its request's deadlines on the first Read. A request
// body is read from one goroutine, so a plain flag will do.
type deadlineBody struct {
	io.ReadCloser
	rc          *http.ResponseController
	read, write time.Duration
	set         bool
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	if !b.set {
		b.set = true
		now := time.Now()
		// A writer that can't take deadlines (a test recorder) has none
		// to extend; the read then simply runs under the server's.
		_ = b.rc.SetReadDeadline(now.Add(b.read))
		_ = b.rc.SetWriteDeadline(now.Add(b.write))
	}
	return b.ReadCloser.Read(p)
}
