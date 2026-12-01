package api

// Session is an agent session (run Y, VAQ-234): one harness at work,
// registered by its vaquero mcp bridge. Project is the project whose repo
// is the session's repo, or null; Claims are the keys of the tickets
// claimed in it; SharedWith names the other live sessions in its worktree
// or on its branch of the same repo (ruling Y-R9), twins under one harness
// apart; Current marks the caller's own session. The harness's process id
// is never in it.
type Session struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Actor      string   `json:"actor"`
	Harness    string   `json:"harness"`
	Model      string   `json:"model"`
	Worktree   string   `json:"worktree"`
	Branch     string   `json:"branch"`
	Project    *string  `json:"project"`
	StartedAt  string   `json:"started_at"`
	SeenAt     string   `json:"seen_at"`
	EndedAt    *string  `json:"ended_at"`
	Waiting    string   `json:"waiting"`
	WaitingOn  []string `json:"waiting_on"`
	Doing      string   `json:"doing"`
	Claims     []string `json:"claims"`
	SharedWith []string `json:"shared_with"`
	// Current marks the caller's own session in a list.
	Current bool `json:"current"`
}

// SharedSession is another live session a new one shares its worktree or
// branch with.
// Holds says what that session holds: its claims, its doing line and its
// recent commits, "coordinating, no claims" (no commits either) or "no claims" (commits not counted: no repo, or the main branch) (VAQ-285).
type SharedSession struct {
	Session  string `json:"session"`
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
	Holds    string `json:"holds"`
}

// SessionStarted is POST /api/v1/sessions' answer.
type SessionStarted struct {
	Session Session         `json:"session"`
	Shared  []SharedSession `json:"shared"`
}

// HookAnswer is POST /api/v1/sessions/hook's answer: whether the hook's
// session was found, and for SessionStart the text the harness adds to the
// agent's context when another live session shares its work.
type HookAnswer struct {
	Matched bool   `json:"matched"`
	Context string `json:"context,omitempty"`
}
