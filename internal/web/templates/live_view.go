package templates

import (
	"net/url"
	"strings"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// StreamShown is how many folded lines Live's stream shows (X-R2).
const StreamShown = 30

// LiveView is the Live page (VAQ-176): the counts, who is working, what
// waits on the owner and the stream, for every project or one.
type LiveView struct {
	Live board.Live
	// Stream is the folded stream, at most StreamShown lines.
	Stream []StreamLine
	// Project is set on a project's own Live.
	Project *gen.Project
	// Wall is wall mode (?wall=1).
	Wall bool
	// FullHistory is the Activity address the stream links.
	FullHistory string
}

// Fragment is the address #live refreshes from.
func (v LiveView) Fragment() string {
	base := "/live/fragment"
	if v.Project != nil {
		base = "/p/" + url.PathEscape(v.Project.Key) + "/live/fragment"
	}
	if v.Wall {
		base += "?wall=1"
	}
	return base
}

// scopeHref is a scope chip's address.
func scopeHref(key string) string {
	if key == "" {
		return "/live"
	}
	return "/p/" + url.PathEscape(key) + "/live"
}

// inboxHref is Waiting on you's link to the inbox, narrowed to the
// project on a project's Live.
func (v LiveView) inboxHref() string {
	if v.Project != nil {
		return "/inbox?project=" + url.QueryEscape(v.Project.Key)
	}
	return "/inbox"
}

// sessionKey is the project key a session's last line loads under, "" for
// a session with no project.
func sessionKey(s board.NowSession) string {
	if len(s.ProjectKeys) > 0 {
		return s.ProjectKeys[0]
	}
	return ""
}

// projectOfKey is the project part of a ticket key.
func projectOfKey(key string) string {
	if i := strings.LastIndex(key, "-"); i > 0 {
		return key[:i]
	}
	return key
}

func joinParts(parts []string) string { return strings.Join(parts, " · ") }
