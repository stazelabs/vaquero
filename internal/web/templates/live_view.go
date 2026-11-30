package templates

import (
	"net/url"
	"strings"
	"time"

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

// Wall mode's recipes (X-R11): the counts' type, a row and a heading, in
// the text-wall tokens.
const wallHeading = "mb-2 text-wall font-semibold uppercase tracking-wider text-muted"

// wallStreamClass is the stream's section (VAQ-264): below xl it keeps its
// heading and three rows whatever Working now takes, and fills the height
// left from xl side by side.
func wallStreamClass() string {
	return "min-w-0 flex-1 overflow-hidden max-xl:min-h-wall-stream xl:min-h-0"
}

func wallNum(accent bool) string {
	if accent {
		return "font-mono text-wall-num font-semibold text-accent"
	}
	return "font-mono text-wall-num font-semibold text-ink"
}

// wallRow is a row in wall mode, tinted by tone: warn for what has gone
// quiet or lapsed, accent for what waits on the owner.
func wallRow(tone string) string {
	base := "flex h-wall-row min-w-0 items-center gap-3 border-b border-line "
	switch tone {
	case "warn":
		return base + "text-warn"
	case "accent":
		return base + "text-accent"
	}
	return base
}

// wallSessionTone is a session row's tone: accent when it waits on the
// owner, warn when quiet.
func wallSessionTone(s board.NowSession) string {
	switch s.State {
	case board.NowDecision, board.NowTerminal:
		return "accent"
	case board.NowQuietState:
		return "warn"
	}
	return ""
}

func wallWarn(warn bool) string {
	if warn {
		return "warn"
	}
	return ""
}

// wallSessionText is a session's one line in wall mode: what it is doing
// or waiting on.
func wallSessionText(s board.NowSession, now time.Time) string {
	switch s.State {
	case board.NowDecision:
		return "Waiting on you: " + sessionWaitWhat(s)
	case board.NowTerminal:
		return "Waiting on you in the terminal"
	}
	return sessionDetail(s, now)
}

// wallLineText is a stream line without its actor, as plain text.
func wallLineText(l StreamLine) string {
	if len(l.Parts) > 0 {
		return "· " + joinParts(l.Parts)
	}
	var b strings.Builder
	for _, p := range l.Sentence {
		b.WriteString(p.Text)
	}
	return b.String()
}
