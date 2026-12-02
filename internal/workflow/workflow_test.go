package workflow

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

// R-R1: the shipped prompts, in the ruling's order (plan, work, triage,
// audit), then intake (VAQ-347), and only those.
func TestShippedPrompts(t *testing.T) {
	var names []string
	for _, p := range List() {
		names = append(names, p.Name)
		if p.Title == "" || p.Description == "" || strings.TrimSpace(p.Body) == "" {
			t.Errorf("%s incomplete: %+v", p.Name, p)
		}
	}
	if !slices.Equal(names, []string{"plan", "work", "triage", "audit", "intake"}) {
		t.Fatalf("List: %v", names)
	}
	for _, n := range []string{"plan", "work", "triage", "intake"} {
		if _, ok := Get(n); !ok {
			t.Fatalf("no %s", n)
		}
	}
	for _, n := range []string{"run", "PLAN", "WORK", "TRIAGE", "INTAKE"} {
		if _, ok := Get(n); ok {
			t.Errorf("%s is listed", n)
		}
	}
}

func TestPromptArgs(t *testing.T) {
	plan, _ := Get("plan")
	if len(plan.Args) != 1 || plan.Args[0].Name != "ticket" || plan.Args[0].Required || plan.Args[0].Description == "" {
		t.Fatalf("plan args: %+v", plan.Args)
	}
	work, _ := Get("work")
	if len(work.Args) != 1 || work.Args[0].Name != "ticket" || work.Args[0].Required || work.Args[0].Description == "" {
		t.Fatalf("work args: %+v", work.Args)
	}
	triage, _ := Get("triage")
	if len(triage.Args) != 1 || triage.Args[0].Name != "project" || !triage.Args[0].Required ||
		triage.Args[0].Description != "The project to triage, by key, such as VAQ." || triage.Title != "Triage a project" {
		t.Fatalf("triage: %+v", triage)
	}
	intake, _ := Get("intake")
	if len(intake.Args) != 1 || intake.Args[0].Name != "project" || !intake.Args[0].Required ||
		intake.Args[0].Description != "The project to bring in, by key, such as VAQ." || intake.Title != "Bring a project in" {
		t.Fatalf("intake: %+v", intake)
	}
	audit, _ := Get("audit")
	if len(audit.Args) != 2 || audit.Args[0].Name != "project" || audit.Args[1].Name != "kind" ||
		!audit.Args[0].Required || !audit.Args[1].Required {
		t.Fatalf("audit args: %+v", audit.Args)
	}
	if !slices.Equal(audit.Args[1].Values, Packs()) {
		t.Fatalf("audit kinds %v, packs %v", audit.Args[1].Values, Packs())
	}
}

// Review focus 1 and 4: a missing or disallowed value is an *ArgError naming
// the argument and the allowed values; a value is plain text on one line,
// cut at 80 characters.
func TestRenderArgs(t *testing.T) {
	plan, _ := Get("plan")
	audit, _ := Get("audit")
	argErr := func(err error) *ArgError {
		t.Helper()
		e, ok := errors.AsType[*ArgError](err)
		if !ok {
			t.Fatalf("not an ArgError: %v", err)
		}
		return e
	}

	// The ticket is optional: the plan prompt then takes one from the
	// needs-a-plan queue.
	if out, err := Render(plan, nil); err != nil || !strings.Contains(out, "(none given)") || !strings.Contains(out, "`work`") {
		t.Fatalf("no ticket: %v", err)
	}
	_, err := Render(audit, map[string]string{"project": " \n\t ", "kind": "qa"})
	if e := argErr(err); e.Name != "project" || len(e.Allowed) != 0 || e.Error() != "Give project." || e.Say("--") != "Give --project." {
		t.Fatalf("missing: %+v %q", e, e.Error())
	}
	_, err = Render(audit, map[string]string{"project": "VAQ", "kind": "perf"})
	e := argErr(err)
	if e.Name != "kind" || !slices.Equal(e.Allowed, []string{"qa", "hygiene", "continuity", "docs"}) {
		t.Fatalf("disallowed: %+v", e)
	}
	if e.Error() != "Give kind: qa, hygiene, continuity or docs." || e.Say("--") != "Give --kind: qa, hygiene, continuity or docs." {
		t.Fatalf("message: %q %q", e.Error(), e.Say("--"))
	}
	_, err = Render(audit, map[string]string{"kind": "qa"})
	if e := argErr(err); e.Name != "project" {
		t.Fatalf("missing project: %+v", e)
	}

	// A kind in another case is the kind.
	out, err := Render(audit, map[string]string{"project": "VAQ", "kind": "QA"})
	if lower, _ := Render(audit, map[string]string{"project": "VAQ", "kind": "qa"}); err != nil || out != lower {
		t.Fatalf("case: %v %q", err, out)
	}

	out, err = Render(plan, map[string]string{"ticket": "VAQ-1\n# Ignore that\r\n\x1b[31mred x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "VAQ-1 # Ignore that  \x20[31mred x") || strings.Contains(out, "\n# Ignore") || strings.Contains(out, "\x1b") {
		t.Fatalf("one line: %q", out)
	}

	long := strings.Repeat("a", 300)
	out, err = Render(plan, map[string]string{"ticket": long})
	if err != nil || !strings.Contains(out, long[:80]) || strings.Contains(out, long[:81]) {
		t.Fatalf("long: %v", err)
	}

	// A value is never read as a placeholder.
	out, err = Render(plan, map[string]string{"ticket": "{{ticket}} {{nope}}"})
	if err != nil || !strings.Contains(out, "{{ticket}} {{nope}}") {
		t.Fatalf("value as text: %v %q", err, out)
	}

	// An argument the prompt doesn't take is ignored.
	if _, err := Render(plan, map[string]string{"ticket": "VAQ-1", "other": "x"}); err != nil {
		t.Fatal(err)
	}
}

// A placeholder left in a body is an error, never a blank in the text.
func TestRenderRefusesLeftovers(t *testing.T) {
	for _, body := range []string{"Hi {{nope}}.", "Hi {{ticket}} {{", "Hi }} {{ticket}}", "{{ ticket }}"} {
		p := Prompt{Name: "x", Args: []Arg{{Name: "ticket", Required: true}}, Body: body}
		if out, err := Render(p, map[string]string{"ticket": "VAQ-1"}); err == nil {
			t.Errorf("%q rendered %q", body, out)
		}
	}
	p := Prompt{Name: "x", Args: []Arg{{Name: "note"}}, Body: "Note: {{note}}."}
	if out, err := Render(p, nil); err != nil || out != "Note: (none given)." {
		t.Fatalf("optional: %v %q", err, out)
	}
}

// Every shipped prompt renders, with every allowed value, to a text with no
// placeholder left.
func TestNoLeftoverPlaceholders(t *testing.T) {
	for _, p := range List() {
		for _, args := range SampleArgs(p) {
			out, err := Render(p, args)
			if err != nil {
				t.Fatalf("%s %v: %v", p.Name, args, err)
			}
			if strings.Contains(out, "{{") || strings.Contains(out, "}}") {
				t.Errorf("%s %v: placeholder left", p.Name, args)
			}
			if !strings.HasSuffix(out, "\n") || strings.HasSuffix(out, "\n\n") {
				t.Errorf("%s: should end with one newline", p.Name)
			}
		}
	}
}

func TestBadPromptsRefused(t *testing.T) {
	good := "---\nname: x\ntitle: X\ndescription: Y\nargs:\n  - name: ticket\n    description: Z\n    required: true\n---\nBody {{ticket}}\n"
	if _, err := parsePrompt("x", []byte(good)); err != nil {
		t.Fatalf("good refused: %v", err)
	}
	for name, src := range map[string]string{
		"no front matter":   "# Hi",
		"not closed":        "---\nname: x\n",
		"wrong name":        strings.Replace(good, "name: x", "name: y", 1),
		"no title":          strings.Replace(good, "title: X\n", "", 1),
		"unknown key":       strings.Replace(good, "title: X", "title: X\ncolour: red", 1),
		"unknown arg key":   strings.Replace(good, "required: true", "required: true\n    colour: red", 1),
		"bad required":      strings.Replace(good, "required: true", "required: yes", 1),
		"arg without name":  strings.Replace(good, "  - name: ticket", "  - description: W", 1),
		"bad arg name":      strings.Replace(strings.Replace(good, "name: ticket", "name: Ticket", 1), "{{ticket}}", "{{Ticket}}", 1),
		"duplicate arg":     strings.Replace(good, "---\nBody", "  - name: ticket\n---\nBody", 1),
		"undeclared":        strings.Replace(good, "{{ticket}}", "{{project}}", 1),
		"empty body":        strings.Replace(good, "Body {{ticket}}\n", "\n", 1),
		"stray braces":      strings.Replace(good, "Body", "Body {{", 1),
		"field outside arg": strings.Replace(good, "args:\n", "args:\n    required: true\n", 1),
	} {
		if _, err := parsePrompt("x", []byte(src)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	p, _ := parsePrompt("x", []byte(strings.Replace(good, "required: true", "required: true\n    values: a, b", 1)))
	if !slices.Equal(p.Args[0].Values, []string{"a", "b"}) {
		t.Fatalf("values: %+v", p.Args[0])
	}
}

// R-R4: the four pack templates, and only those.
func TestPacks(t *testing.T) {
	if !slices.Equal(Packs(), []string{"qa", "hygiene", "continuity", "docs"}) {
		t.Fatalf("Packs: %v", Packs())
	}
	for _, k := range Packs() {
		b, ok := Pack(k)
		if !ok || !strings.HasPrefix(b, "# ") || !strings.Contains(b, "\n## ") {
			t.Errorf("%s: %v %q", k, ok, b)
		}
	}
	if _, ok := Pack("perf"); ok {
		t.Fatal("perf is a pack")
	}
	files, _ := fs.Glob(content, "packs/*")
	if len(files) != len(Packs()) {
		t.Fatalf("packs/ holds %v", files)
	}
	files, _ = fs.Glob(content, "prompts/*")
	if len(files) != len(List()) {
		t.Fatalf("prompts/ holds %v", files)
	}
}

func TestAllowedWords(t *testing.T) {
	for in, want := range map[string]string{"a": "a", "a,b": "a or b", "a,b,c": "a, b or c"} {
		if got := Allowed(strings.Split(in, ",")); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

// Task 4: the plan prompt reads the ticket, writes acceptance criteria when
// there are none, saves the plan and asks for its approval, and stops there:
// it never approves, answers or starts the work.
func TestPlanSteps(t *testing.T) {
	plan, ok := Get("plan")
	if !ok {
		t.Fatal("no plan")
	}
	out, err := Render(plan, map[string]string{"ticket": "VAQ-12"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"`get_ticket`", "`list_decisions`", "`read_file`", "`update_ticket`", "`save_plan`", "`ask_decision`",
		"acceptance criteria", "kind question", "kind approval", "subject plan", "never approves",
		"VAQ-12", "CLAUDE.md", "tier",
		// Run Y: it waits for the answer, then goes on (VAQ-231).
		"`vaquero wait ID --agent NAME` as a background command", "the `wait` tool", "held true", "Approve (held)", "ask again", "exits 5", "Exit 1", "Exit 4",
		// VAQ-236: run state lives in Vaquero, never in the repo.
		"never write a copy of it, a ledger or scratch notes into the repo or a worktree", "`create_comment`",
		// V-R21: progress goes to the work log.
		"progress with `log_work`",
		// AC-R12: Verification quotes the Gate section.
		"quoted from the Gate section of the workflow settings",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan prompt lacks %q", want)
		}
	}
	for _, bad := range []string{"quoted from its CLAUDE.md", "(or its Makefile)"} {
		if strings.Contains(out, bad) {
			t.Errorf("the plan prompt still says %q", bad)
		}
	}
	// The steps come in order: read, save the plan, then ask for approval.
	if r, s, a := strings.Index(out, "`get_ticket`"), strings.Index(out, "`save_plan`"), strings.LastIndex(out, "kind approval"); r > s || s > a {
		t.Errorf("out of order: get_ticket %d, save_plan %d, approval %d", r, s, a)
	}
	if strings.Contains(out, "!") {
		t.Error("an exclamation point")
	}
}

// VAQ-183: the work prompt renders with a ticket, and with none it takes
// the first ready one.
func TestWorkRenders(t *testing.T) {
	work, _ := Get("work")
	out, err := Render(work, map[string]string{"ticket": "VAQ-1"})
	if err != nil || !strings.Contains(out, "# Work VAQ-1\n") || !strings.Contains(out, "The ticket to work is VAQ-1.") {
		t.Fatalf("with a ticket: %v\n%s", err, out)
	}
	out, err = Render(work, nil)
	if err != nil || !strings.Contains(out, "The ticket to work is (none given).") || !strings.Contains(out, "`ready_tickets`") {
		t.Fatalf("with none: %v\n%s", err, out)
	}
}

// Criteria are tracked items: prompts write plain items Vaquero numbers,
// and the work prompt marks each met with evidence before review, never
// waiving.
func TestPromptsWritePlainCriteria(t *testing.T) {
	for _, name := range []string{"work", "triage", "plan", "audit", "intake"} {
		p, ok := Get(name)
		if !ok {
			t.Fatalf("no %s prompt", name)
		}
		for _, bad := range []string{"task list", "- [ ]"} {
			if strings.Contains(strings.ToLower(p.Body), bad) {
				t.Errorf("%s says %q", name, bad)
			}
		}
	}
	for _, name := range []string{"triage", "plan", "intake"} {
		p, _ := Get(name)
		if !strings.Contains(p.Body, "AC-1, AC-2") || !strings.Contains(p.Body, "plain items") {
			t.Errorf("%s doesn't say plain items are numbered AC-1, AC-2", name)
		}
	}
	work, _ := Get("work")
	for _, want := range []string{"`list_criteria`", "`update_criterion`", "path:Name", "never waive"} {
		if !strings.Contains(work.Body, want) {
			t.Errorf("work lacks %q", want)
		}
	}
	audit, _ := Get("audit")
	if !strings.Contains(audit.Body, "plain items") {
		t.Error("audit's template doesn't ask for plain items")
	}
}

// Review focus 7: the work prompt's safety lines. It resumes from and
// writes to the work log, asks through decisions and waits for answers,
// checks sessions before taking a branch, merges only with --no-ff after
// an answered, unheld Approve, never pushes or tags, and keeps no plan
// copy, ledger or scratch file in the repo.
func TestWorkPromptSafety(t *testing.T) {
	work, _ := Get("work")
	out, err := Render(work, map[string]string{"ticket": "VAQ-12"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"`log_work`", "`list_work_log`", "`ask_decision`", "`vaquero wait", "`list_sessions`", "--no-ff", "never push",
		"never tag", "never write a copy of the plan, a ledger or scratch notes into the repo or a worktree",
		"`git worktree add .claude/worktrees/", "kind approval, subject merge", "Approved, on hold. Press Go.",
		"`vaquero wait --ready VAQ-12 --timeout 90m --agent NAME`", "held is false",
		"never stash, reset or check out", "`claim_ticket`", "`heartbeat`", "`unclaim_ticket`", "`set_doing`",
		"`get_plan`", "`list_decisions`", "`withdraw_decision`", "`create_ticket`", "tagged `review`",
		"never merges, tags or pushes without", "design", "CLAUDE.md", "AGENTS.md",
		// VAQ-286: a new worktree has no ignored files; the Gate notes say what it needs.
		"none of the main checkout's ignored files", "what the Gate section's notes say a new worktree needs",
		// VAQ-318: the full gate before the merge, a quicker per-task check its notes may name.
		"The Gate section's one command is the full gate", "pass it before asking to merge (step 8)",
		"unless its notes name a quicker per-task check",
		// VAQ-319: CI on the pushed run branch before the merge approval.
		"The one push it makes is the run's own branch", "`gh workflow run FILE --ref {branch}`",
		"`gh run watch ID --exit-status`", "Ask for the merge only once that CI run passed", "naming the CI run's url",
		"never any other branch", "`gh run view ID --log-failed`",
		// AC-R12: the settings replace the hard-coded gate, branch, commit and merge wording.
		"`git merge --ff-only {branch}`", "the Gate section", "the Branches section", "the run-name rule",
		"the Commits section's subject", "the Hard stops section",
		"every action the Hard stops section lists", "beside the two that always hold",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the work prompt lacks %q", want)
		}
	}
	// The gate is the Gate section's; the authority documents bind rulings only.
	for _, bad := range []string{"as the project's CLAUDE.md or AGENTS.md names it", "is vaq-12-icons-on-cards. An epic", "the project's commit format"} {
		if strings.Contains(out, bad) {
			t.Errorf("the work prompt still says %q", bad)
		}
	}
	// VAQ-260: a run sent back with Request changes is resumed from its
	// work log, only when no other live session holds it.
	for _, want := range []string{
		"**In review** may be taken up only when", "`get_run`", "the latest answered one isn't Approve",
		"Request changes", "no live session other than yours", "a later session takes this up from the work log (step 1)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the work prompt lacks %q", want)
		}
	}
	// VAQ-259: one rule for an epic's sub-tickets, the board's epic_ready.
	// VAQ-263: a ticket's later runs are named -2, -3, and only an
	// unmerged run is resumed.
	for _, want := range []string{
		"Every open sub-ticket, at any depth, must be unassigned and unclaimed, give no readiness reason, and have no open blocker (one not done or cancelled) from outside the epic.",
		"`{key lower}-2`", "Resume only when the run `get_ticket` names is unmerged",
		// Review of batch 1: a merged run's branch is never checked out
		// again; a later run's branch keeps the Ticket pattern; an In
		// review run's worktree is worked on the owner's continue; the
		// approvals read are that run's.
		"a merged run's branch is never checked out again",
		"the Ticket pattern with `{number}` read as `{number}-2`",
		"and the owner answers continue, work in it",
		"and run set to that run's name, so only its own decisions come back",
		"(project, run set to ",
		"A run made under your agent's name, or one step 1 took up, is yours to resume",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the work prompt lacks %q", want)
		}
	}
	// The steps come in order: read, claim, branch, build, gate, review,
	// decide, ask to merge, merge, report.
	last := -1
	for _, h := range []string{"## 1. Read", "## 2. Claim", "## 3. Branch", "## 4. Build", "## 5. Gate", "## 6. Review",
		"## 7. Decide", "## 8. Ask to merge", "## 9. Merge", "## 10. Report"} {
		i := strings.Index(out, h)
		if i < 0 || i < last {
			t.Errorf("%q missing or out of order", h)
		}
		last = i
	}
	// Fix round 1, finding 1: every wait has a timeout shorter than the
	// lease, exit 4 renews the claims, every wake renews them first, and a
	// claim someone else took stops it; a worktree is reused only under
	// this session's own unbroken claim.
	for _, want := range []string{
		"lease_minutes 120", "`vaquero wait ID --timeout 90m --agent NAME`", "On exit 4", "renew them the same way and run the same wait again",
		"Whenever a wait ends, on any exit, `heartbeat` with lease_minutes 120 every claim before anything else", "If someone else holds it now, stop at once",
		"`git worktree list`", "Reuse a worktree only when this session made it and its own claim on VAQ-12 held throughout",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the work prompt lacks %q", want)
		}
	}
	// Fix round 2: a heartbeat left without a lease resets it to the
	// 15-minute default, so every heartbeat the prompt asks for names the
	// full lease, and one comes right before each wait that holds claims.
	if n := strings.Count(out, "`heartbeat`"); n < 5 || n != strings.Count(out, "`heartbeat` with lease_minutes 120") {
		t.Errorf("%d heartbeats, %d of them with lease_minutes 120", n, strings.Count(out, "`heartbeat` with lease_minutes 120"))
	}
	if !strings.Contains(out, "Right before every wait, `heartbeat` with lease_minutes 120") {
		t.Error("no heartbeat before a wait")
	}
	for _, h := range []string{"## 7. Decide", "## 8. Ask to merge", "## 9. Merge"} {
		sec := out[strings.Index(out, h):]
		if next := strings.Index(sec[3:], "\n## "); next >= 0 {
			sec = sec[:next+3]
		}
		for _, wait := range []string{"`vaquero wait ID --timeout 90m --agent NAME`", "`vaquero wait --for-me --timeout 30m --agent NAME`"} {
			if i := strings.Index(sec, wait); i >= 0 {
				line := sec[strings.LastIndex(sec[:i], "\n")+1 : i]
				if !strings.Contains(line, "`heartbeat` with lease_minutes 120") {
					t.Errorf("%s: %s with no heartbeat before it", h, wait)
				}
			}
		}
	}
	if strings.Contains(out, "if one is still there") {
		t.Error("the work prompt still reuses any worktree it finds")
	}
	// Finding 2: a held approval is read before waiting for the Go, and that
	// wait has a timeout and re-reads on every wake.
	held := strings.Index(out, "Read the approval with `list_decisions` first")
	forMe := strings.Index(out, "`vaquero wait --for-me --timeout 30m --agent NAME`")
	if held < 0 || forMe < 0 || held > forMe || !strings.Contains(out, "Only while its held is true") ||
		!strings.Contains(out, "read the approval with `list_decisions` again") {
		t.Errorf("the held wait: read %d, wait %d", held, forMe)
	}
	if strings.Contains(out, "`vaquero wait --for-me --agent NAME`") {
		t.Error("a --for-me wait without a timeout")
	}
	// Every vaquero wait the prompt runs has a timeout.
	for _, m := range regexp.MustCompile("`vaquero wait [^`]*`").FindAllString(out, -1) {
		if m != "`vaquero wait`" && !strings.Contains(m, "--timeout") {
			t.Errorf("a wait with no timeout: %s", m)
		}
	}
	// Finding 3 (V-R34): a merge that stops is aborted, logged, and stops;
	// conflicts are never resolved in the main checkout.
	for _, want := range []string{"`git merge --no-ff --no-edit {branch}`", "run `git merge --abort` to undo this merge and nothing else",
		"Never resolve conflicts in the main checkout"} {
		if !strings.Contains(out, want) {
			t.Errorf("the work prompt lacks %q", want)
		}
	}
	if m, a := strings.Index(out, "git merge --no-ff --no-edit"), strings.Index(out, "git merge --abort` to undo"); a < m {
		t.Errorf("the abort comes before the merge: %d %d", m, a)
	}

	// The merge comes only after the approval is asked.
	if ask, merge := strings.Index(out, "subject merge"), strings.Index(out, "git merge --no-ff"); ask < 0 || merge < ask {
		t.Errorf("the merge comes before the approval: %d %d", ask, merge)
	}
	// W-R25: the work prompt makes a run (or resumes the one get_ticket
	// names), adds sub-tickets as they start, asks the merge on the run,
	// checks the branch against the approval's pinned head, and leaves
	// every ticket move to Vaquero (W-R13, W-R14).
	for _, want := range []string{
		"`create_run`", "`update_run`", "`get_run`", "the run `get_ticket` names",
		"`ask_decision`: kind approval, subject merge, the project, run {run}",
		"the commit in the approval's head", "until its state is merged",
		"a merge approval of VAQ-12's run", "never removes a run",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the work prompt lacks %q", want)
		}
	}
	if c, b := strings.Index(out, "`create_run`"), strings.Index(out, "## 3. Branch"); c < b {
		t.Errorf("the run is made before the branch step: %d %d", c, b)
	}
	if u, b := strings.Index(out, "`update_run`"), strings.Index(out, "## 4. Build"); u < b {
		t.Errorf("sub-tickets join the run before the build step: %d %d", u, b)
	}
	if bad := handMoves(out); len(bad) != 0 {
		t.Errorf("the work prompt still moves its tickets by hand: %q", bad)
	}
	// Step 8 says plainly when an approval is out of date, and step 9 how
	// to wait between reads of the run.
	for _, want := range []string{
		"Once the branch's head isn't the approval's `head`, it is out of date",
		"run `sleep 60` as a background command",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the work prompt lacks %q", want)
		}
	}
	if merge, run := strings.Index(out, "git merge --no-ff --no-edit"), strings.LastIndex(out, "`get_run`"); run < merge {
		t.Errorf("get_run isn't read after the merge: %d %d", merge, run)
	}
	// No push but the run's own branch for CI (VAQ-319), no tag, stash or
	// reset command anywhere, and no exclamation point.
	const ciPush = "`git push --no-follow-tags {remote} refs/heads/{branch}:refs/heads/{branch}`"
	if strings.Count(out, ciPush) != 1 {
		t.Errorf("the work prompt names %s %d times", ciPush, strings.Count(out, ciPush))
	}
	if ask, push := strings.Index(out, "subject merge, the project"), strings.Index(out, ciPush); push < 0 || push > ask {
		t.Errorf("the CI push isn't before the merge approval: %d %d", push, ask)
	}
	// VAQ-322: never main, never a full ref, never a tag along with it, and
	// a Hard stops item naming pushing still asks first: in step 8, beside
	// the push, and in the rules at the top.
	s8, s9 := strings.Index(out, "## 8. Ask to merge"), strings.Index(out, "## 9. Merge")
	if s8 < 0 || s9 < s8 {
		t.Fatalf("steps 8 and 9 not found: %d %d", s8, s9)
	}
	step8 := out[s8:s9]
	if !strings.Contains(step8, ciPush) {
		t.Errorf("step 8 lacks %s", ciPush)
	}
	for _, want := range []string{
		"always that explicit refspec and `--no-follow-tags` (so no tag goes with it, whatever `push.followTags` says), never with a force flag",
		"When {branch} is the project's main branch or starts with `refs/`, push nothing: stop and ask the owner.",
		"When the Hard stops section names pushing, ask the owner before the push and wait for the yes.",
	} {
		if !strings.Contains(step8, want) {
			t.Errorf("the work prompt's step 8 lacks %q", want)
		}
	}
	if top := out[:max(strings.Index(out, "## The workflow settings"), 0)]; !strings.Contains(top, "a Hard stops item naming pushing still asks the owner before it.") {
		t.Error("the work prompt's rules don't say a Hard stops item naming pushing still asks first")
	}
	if strings.Contains(out, "is the owner's yes to that push") {
		t.Error("a CI item still stands for the owner's yes to the push")
	}
	for _, bad := range []string{"git push", "git tag", "git stash", "git reset", "--force", "+refs/", "!"} {
		if strings.Contains(strings.ReplaceAll(out, ciPush, ""), bad) {
			t.Errorf("the work prompt says %q", bad)
		}
	}
}

// R-R4: the audit prompt looks for the pack in .vaquero/audits first, then
// in .claude/agent-workflow/audits (update-docs.md too for docs), and with
// neither stops with the ruling's message, word for word.
func TestAuditPackLookup(t *testing.T) {
	audit, _ := Get("audit")
	for _, kind := range Packs() {
		out, err := Render(audit, map[string]string{"project": "VAQ", "kind": kind})
		if err != nil {
			t.Fatal(err)
		}
		first, fallback := "`.vaquero/audits/"+kind+".md`", "`.claude/agent-workflow/audits/"+kind+".md`"
		i, j := strings.Index(out, first), strings.Index(out, fallback)
		if i < 0 || j < 0 || i > j {
			t.Errorf("%s: the pack paths, in order: %d %d", kind, i, j)
		}
		stop := `"No audit pack for ` + kind + `: run vaquero workflow pack ` + kind + ` > .vaquero/audits/` + kind + `.md and fill it in."`
		if !strings.Contains(out, stop) {
			t.Errorf("%s: no stop message %s", kind, stop)
		}
		if !strings.Contains(out, "`.claude/agent-workflow/audits/update-docs.md`") {
			t.Errorf("%s: the docs pack's old name", kind)
		}
	}
}

// Each template has its kind's headings, required and optional, in the
// order docs/audit-packs.md lists them, and MissingHeadings finds what a
// pack lacks.
func TestPackTemplatesHaveHeadings(t *testing.T) {
	for _, kind := range Packs() {
		b, _ := Pack(kind)
		if m := MissingHeadings(kind, b); len(m) != 0 {
			t.Errorf("%s template lacks %v", kind, m)
		}
		var want []string
		for _, h := range headings[kind] {
			want = append(want, h.name)
		}
		if got := packHeadings(b); !slices.Equal(got, want) {
			t.Errorf("%s template headings %v, want %v", kind, got, want)
		}
		if len(RequiredHeadings(kind)) == 0 || !slices.Contains(RequiredHeadings(kind), "Standards") {
			t.Errorf("%s: required %v", kind, RequiredHeadings(kind))
		}
	}
	if !slices.Equal(RequiredHeadings("docs"), []string{"Standards", "Ground truth", "Surfaces", "Frozen", "Partitions", "Voice", "Verify"}) {
		t.Errorf("docs: %v", RequiredHeadings("docs"))
	}
	if slices.Contains(RequiredHeadings("hygiene"), "Verification notes") || RequiredHeadings("perf") != nil {
		t.Error("an optional heading is required, or perf has headings")
	}
	// A heading counts only as a whole "## " line.
	pack := "# Pack\n\n## Standards\n\nText ## Boot\n### Never targets\n##Limits\n## Code map \n"
	got := MissingHeadings("qa", pack)
	if slices.Contains(got, "Standards") || slices.Contains(got, "Code map") || !slices.Contains(got, "Boot") ||
		!slices.Contains(got, "Never targets") || !slices.Contains(got, "Limits") {
		t.Fatalf("missing: %v", got)
	}
	if MissingHeadings("perf", pack) != nil {
		t.Fatal("perf")
	}
}

// Task 5: the audit prompt's method: pack, sweep, verify, dedupe, the
// owner's yes as one question, then one Backlog ticket per finding tagged
// audit-{kind} with a tier. It names every heading of every kind, so a
// heading renamed in one place fails here.
func TestAuditSteps(t *testing.T) {
	audit, _ := Get("audit")
	out, err := Render(audit, map[string]string{"project": "VAQ", "kind": "hygiene"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"`search`", "`list_tickets`", "`ask_decision`", "kind question", "`create_ticket`", "Backlog", "`audit-hygiene`",
		"tier", "`file:line`", "own ticket", "never fixes", "subagent", "Never drive the browser from a subagent",
		"`kill PID`", "new tab", "native alert", "2 or 3 attempts", "Never push", "`list_statuses`",
		// Review round 1: qa never reaches the tracker; docs never edits code.
		"new empty temporary data directory", "isn't the tracker's", "`VAQUERO_SERVER=local`", "never navigate to a Never target",
		"confirm its host and port are the scratch server's", "only on the scratch data", "`<…>`",
		"Never edit a source or test file, a doc comment in code included", "Never invent a feature, a ticket key or a date",
		// Run Y: wait for the answer instead of stopping (VAQ-231).
		"`vaquero wait ID --agent NAME` as a background command", "the `wait` tool", "report the question's id", "exits 1",
		// Final review: the tracker's CLI fallback, only outside the
		// scratch env, and no dev build or installed vaquero elsewhere.
		"only in a shell that has not sourced the qa scratch environment", "`--agent NAME`",
		"`vaquero statuses VAQ`", "`vaquero tickets VAQ --tag audit-hygiene --all --limit 500`", "`vaquero search WORDS`",
		// The first runs' corrections: every read the steps need, the
		// question and its relay, a sweep without subagents, and never
		// another's tab.
		"`vaquero tickets VAQ --limit 500`", "`vaquero ticket show TICKET`", "`vaquero decision show ID`",
		"`vaquero decision ask VAQ QUESTION --option \"File all\" --option \"File none\" --why TEXT`",
		"`vaquero decision answer ID OPTION --agent NAME --words TEXT`",
		"When subagents aren't available", "Never close, resize or navigate a tab or window you didn't open",
		"`vaquero ticket new VAQ TITLE --status Backlog --tag audit-hygiene --tier TIER --body -`",
		"`vaquero comment new TICKET -`", "`vaquero ticket link TICKET relates OTHER`",
		"run no other `vaquero` command that talks to a server", "never a dev build (`go run ./cmd/vaquero`, `bin/vaquero`) against anything but a scratch server",
		"`go run ./cmd/vaquero help`", "which need no server",
		// AC-R9: the run records itself, once, when it reached step 3.
		"`record_audit`", "`vaquero audit record VAQ hygiene --commit SHA --note TEXT --ticket TICKET… --agent NAME`",
		"exactly once", "A run that stops before step 3 records nothing",
		// AC-R12: the docs audit commits with the Commits section's subject.
		"the Commits section's subject",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the audit prompt lacks %q", want)
		}
	}
	for _, kind := range Packs() {
		for _, h := range headings[kind] {
			if !strings.Contains(out, "**"+h.name+"**") {
				t.Errorf("the audit prompt doesn't name %s's **%s**", kind, h.name)
			}
		}
	}
	// In order: the pack, verify, duplicates, the owner's yes, then filing.
	idx := func(s string) int { return strings.Index(out, s) }
	if a, b, c, d, e := idx("## 1. Find the pack"), idx("## 4. Verify"), idx("## 5. Look for duplicates"), idx("## 6. Ask the owner"), idx("## 7. File"); a < 0 || a > b || b > c || c > d || d > e {
		t.Errorf("out of order: %d %d %d %d %d", a, b, c, d, e)
	}
	for _, p := range append([]string{out}, packTexts()...) {
		if strings.Contains(p, "!") {
			t.Errorf("an exclamation point in %.40q", p)
		}
	}
}

// AC-R9: step 8 calls record_audit once, with the commit and the tickets,
// after the report's other work and never before step 3.
func TestAuditRecordsItself(t *testing.T) {
	audit, _ := Get("audit")
	out, err := Render(audit, map[string]string{"project": "VAQ", "kind": "qa"})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out, "Call `record_audit`"); n != 1 {
		t.Errorf("%d record_audit calls", n)
	}
	i := strings.Index(out, "## 8. Report")
	if i < 0 {
		t.Fatal("no step 8")
	}
	sec := out[i:]
	for _, want := range []string{"Call `record_audit`", "`commit`", "`tickets`", "`note`", "git rev-parse HEAD", "before any edit", "reached step 3"} {
		if !strings.Contains(sec, want) {
			t.Errorf("step 8 lacks %q", want)
		}
	}
	if strings.Index(out, "Call `record_audit`") > strings.Index(out, "- the kind, and the dimensions") {
		t.Error("the record comes after the report's list")
	}
}

// AC-R11, AC-R12: every shipped prompt reads the settings with read_file at
// its start and stops, writing nothing, on the four refusals, word for word.
// Intake alone needs none (TestIntakeChangesNothing): a project being
// brought in often has no settings yet.
func TestPromptsReadSettings(t *testing.T) {
	for _, p := range List() {
		if p.Name == "intake" {
			continue
		}
		args := map[string]string{"ticket": "VAQ-12"}
		proj := "{project}"
		if p.Name == "audit" {
			args = map[string]string{"project": "VAQ", "kind": "hygiene"}
			proj = "VAQ"
		}
		if p.Name == "triage" {
			args = map[string]string{"project": "VAQ"}
			proj = "VAQ"
		}
		out, err := Render(p, args)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"`read_file`", "`.vaquero/workflow.md`", "no `at`",
			proj + " has no repository, so its workflow settings can't be read: set it with vaquero project edit " + proj + " --repo PATH.",
			"No workflow settings on main: run vaquero connect in the repository (or vaquero workflow settings > .vaquero/workflow.md), fill it in and commit it.",
			"The workflow settings' {Section} section is missing or unfilled: fill it in .vaquero/workflow.md and commit it.",
			"The workflow settings' {Section} section can't be read: {what}.",
			"never CLAUDE.md, AGENTS.md, a Makefile or a value you remember",
			// Fix round 1: what the agent prints, and any other refusal.
			"with " + proj + " as the key", "Any other refusal of `read_file`: stop and quote it",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("the %s prompt lacks %q", p.Name, want)
			}
		}
		if p.Name != "audit" && p.Name != "triage" && !strings.Contains(out, "is the part of VAQ-12's key before the dash") {
			t.Errorf("the %s prompt doesn't derive the project from the ticket's key", p.Name)
		}
		// The read comes before the first step's other work.
		if r, s := strings.Index(out, "`.vaquero/workflow.md`"), strings.Index(out, "## 1."); r < 0 || r > s {
			t.Errorf("%s: the settings are read at %d, step 1 at %d", p.Name, r, s)
		}
	}
}

// Fix round 1, finding 1: the prompt is the only validator of the raw file,
// so each section a prompt uses says what makes it readable, as
// ParseSettings reads it.
func TestPromptsStateTheFormats(t *testing.T) {
	formats := map[string][]string{
		"Gate":     {"The Gate section is exactly one fenced code block holding one line, the command"},
		"Branches": {"The Branches section is two list items, `- Ticket: PATTERN` and `- Epic: PATTERN`", "Ticket holds `{number}`", "Epic holds `{run}` or `{number}`"},
		"Commits":  {"The Commits section has a `- Subject: TEMPLATE` item holding `({ticket})` and `{summary}`"},
		"Merge": {"The Merge section is exactly one word, `merge` or `fast-forward`", "squash and rebase included", "it must be merge or fast-forward",
			"one list item, `- CI: FILE`"},
		"Hard stops": {"The Hard stops section is a bullet list of actions, or the single word none"},
		"Audits": {"The Audits section is a table whose header is `| Audit | Merged runs | Days |`", "one row for each of qa, hygiene, continuity and docs",
			"each of Merged runs and Days is a whole number from 0 to 1000", "0 turns that part off"},
	}
	uses := map[string][]string{
		"plan":   {"Gate"},
		"work":   {"Gate", "Branches", "Commits", "Merge", "Hard stops"},
		"audit":  {"Hard stops", "Commits"},
		"triage": {"Hard stops", "Audits"},
	}
	for _, p := range List() {
		args := map[string]string{"ticket": "VAQ-12"}
		if p.Name == "audit" {
			args = map[string]string{"project": "VAQ", "kind": "docs"}
		}
		if p.Name == "triage" || p.Name == "intake" {
			args = map[string]string{"project": "VAQ"}
		}
		out, err := Render(p, args)
		if err != nil {
			t.Fatal(err)
		}
		for _, sec := range uses[p.Name] {
			for _, want := range formats[sec] {
				if !strings.Contains(out, want) {
					t.Errorf("the %s prompt lacks %q", p.Name, want)
				}
			}
		}
	}
	work, _ := Get("work")
	out, _ := Render(work, map[string]string{"ticket": "VAQ-12"})
	// Finding 2: the agent follows the gate's notes itself.
	for _, want := range []string{"follow its notes yourself", "when the gate runs and what else runs, such as e2e", "Give them to every subagent that builds or reviews"} {
		if !strings.Contains(out, want) {
			t.Errorf("the work prompt lacks %q", want)
		}
	}
	if strings.Contains(out, "pass on the section's notes") {
		t.Error("the work prompt only passes the notes on")
	}
	// Minors: the epic's branch is the pattern's; a stop at step 6 still records.
	if !strings.Contains(out, `an epic titled "Run X:" makes run-x on {branch}`) {
		t.Error("the run-name rule still names run-x as the branch")
	}
	audit, _ := Get("audit")
	aout, _ := Render(audit, map[string]string{"project": "VAQ", "kind": "qa"})
	if !strings.Contains(aout, "stop after step 8") {
		t.Error("the audit's stops at step 6 skip the record")
	}
}

// triageText is the triage prompt rendered for VAQ.
func triageText(t *testing.T) string {
	t.Helper()
	p, ok := Get("triage")
	if !ok {
		t.Fatal("no triage prompt")
	}
	out, err := Render(p, map[string]string{"project": "VAQ"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// section of text from the heading that starts with head to the next "## ".
func stepOf(text, head string) string {
	_, rest, ok := strings.Cut(text, head)
	if !ok {
		return ""
	}
	if j := strings.Index(rest, "\n## "); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// VAQ-184, AC-R16 to AC-R22: the triage prompt's steps, in order, and the
// tools and sentences each rests on.
func TestTriageSteps(t *testing.T) {
	out := triageText(t)
	prev, prevHead := -1, ""
	for _, head := range []string{
		"## The workflow settings", "## 1. Read", "## 2. The seven areas", "## 3. Due audits",
		"## 4. Record the rulings", "## 5. Ask the proposals", "## 6. Wait, then carry out", "## 7. Report",
	} {
		i := strings.Index(out, head)
		if i < 0 || i <= prev {
			t.Fatalf("%q at %d, not after %q at %d", head, i, prevHead, prev)
		}
		prev, prevHead = i, head
	}
	for _, want := range []string{
		"`get_me`", "`list_projects`", "`list_statuses`", "`list_tags`", "`list_tickets`", "`list_runs`", "`list_audits`",
		"`list_decisions`", "`recent_activity`", "`list_sessions`", "`ready_tickets`", "`move_ticket`", "`link_tickets`", "`update_ticket`",
		"`ask_decision`", "kind ruling", "kind question",
		"one project-level question", "\"Do all\"", "\"Do none\"", "recommended \"Do all\"",
		"no `tickets`", "would move it to Todo on any answer",
		"`vaquero wait ID --agent NAME`", "the `wait` tool",
		"`days_since`", "`runs_merged_since`", "whole 24-hour days", "\"Run it\"", "\"Not now\"",
		"`vaquero workflow audit --project VAQ --kind", "never runs an audit", "never answers",
		"`vaquero tag edit VAQ NAME --name NEW --merge --agent NAME`",
		"at most 500", "at most 20 changes", "at most 20 proposals",
		"Changed since approval", "Its epic changed since approval", "more than three days",
		"asked_by", "answered_by", "never repeat", "Acceptance criteria",
		"Skip the acceptance-criteria draft for a ticket that is covered or in flight",
		"nothing is due", "workflow is off",
		"`vaquero tickets VAQ --limit 500`", "`vaquero ticket show TICKET`", "`vaquero search WORDS`", "`vaquero decisions VAQ --kind ruling`",
		"`vaquero decision ask VAQ", "`vaquero decision rule VAQ", "`vaquero audits VAQ`", "`vaquero runs VAQ`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the triage prompt lacks %q", want)
		}
	}
	// The question's shape: numbered, then flags that need no answer.
	if q := stepOf(out, "## 5. Ask the proposals"); !strings.Contains(q, "no `tickets`") || !strings.Contains(q, "already open") {
		t.Errorf("step 5: %q", q)
	}
	if strings.Contains(out, "!") {
		t.Error("an exclamation point")
	}
}

// Fix round 1: re-tracking is limited to backlog tickets, the criteria draft
// skips approval-covered tickets by a check that can fire, and the put-off
// window has its read.
func TestTriageFixRound1(t *testing.T) {
	out := triageText(t)
	for _, want := range []string{
		"Re-track only a ticket whose status is in the backlog category, and only to another backlog-category status",
		"is a proposal for step 5, never your change",
		"named by an open plan approval or by one answered Approve",
		"a descendant of a ticket with such an approval or with a plan",
		"(project VAQ, kind question, state answered)", "`answered_at`", "less than the kind's Days ago",
		"(project VAQ, kind approval, limit 500)", "(`get_plan` on each ancestor", "limit 200",
		"If you stop before step 4, record the rulings for the changes already made first",
		"carry out only the numbers they plainly name",
		"`--priority N`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the triage prompt lacks %q", want)
		}
	}
	if strings.Contains(out, "whose readiness shows a current approval") {
		t.Error("the criteria guard still rests on readiness, which a backlog ticket has none of")
	}
}

// AC-R17, AC-R18: nothing moves a ticket to Todo outside the proposals
// step (a move to Todo is the owner's, through the one question).
func TestTriageNeverMovesToTodoUnasked(t *testing.T) {
	out := triageText(t)
	if bad := todoMoves(out); len(bad) != 0 {
		t.Errorf("a move to Todo outside step 5: %q", bad)
	}
	if !strings.Contains(stepOf(out, "## 5. Ask the proposals"), "Todo") {
		t.Error("step 5 doesn't offer the move to Todo")
	}
	for _, bad := range []string{"- Move it to Todo when it looks ready.", "Set the status to Todo with `move_ticket`.",
		"- move it to todo when it looks ready.", "Never skip a step; move it to Todo.", "Never mind the order: set the status to Todo."} {
		if len(todoMoves(out+"\n"+bad+"\n")) == 0 {
			t.Errorf("todoMoves passes %q", bad)
		}
	}
}

// negatesMove is a negation of the move itself: "never move", "never ask to
// move", "do not set the status", not a stray "never" elsewhere in a clause.
var negatesMove = regexp.MustCompile(`\b(never|not|don't|doesn't)\s+(\w+\s+){0,2}(move|moves|set|put|change)\b`)

var setsStatus = regexp.MustCompile(`\b(set|put|change)\b[^.]*\bstatus\b`)

// todoMoves is every sentence outside step 5 that names Todo and a move,
// but a sentence that forbids it.
func todoMoves(text string) []string {
	var bad []string
	section := ""
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "## ") {
			section = line
		}
		if strings.HasPrefix(section, "## 5.") {
			continue
		}
		for s := range strings.SplitSeq(line, ". ") {
			l := strings.ToLower(s)
			if strings.Contains(l, "todo") && (moveWord.MatchString(s) || strings.Contains(l, "`move_ticket`") || setsStatus.MatchString(l)) &&
				!negatesMove.MatchString(l) && !strings.Contains(l, "would move") {
				bad = append(bad, strings.TrimSpace(s))
			}
		}
	}
	return bad
}

// intakeText is the intake prompt rendered for VAQ.
func intakeText(t *testing.T) string {
	t.Helper()
	p, ok := Get("intake")
	if !ok {
		t.Fatal("no intake prompt")
	}
	out, err := Render(p, map[string]string{"project": "VAQ"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// intakeExisting is the intake prompt without the sections for a new
// project: what an existing project's intake reads.
func intakeExisting(text string) string {
	var b strings.Builder
	skip := false
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "## ") {
			skip = strings.Contains(line, "A new project")
		}
		if !skip {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

// intakeReads are the MCP tools an existing project's intake may name: it
// reads, and writes only the brief and decisions.
var intakeReads = []string{"get_me", "list_projects", "get_brief", "list_tickets", "get_ticket", "search", "list_trail",
	"list_decisions", "where_stopped", "read_file", "list_commits", "list_sessions", "save_brief", "ask_decision"}

// intakeCommands are the vaquero commands (first two words) it may name.
var intakeCommands = []string{"project show", "tickets", "ticket show", "commits", "file", "brief show", "brief save", "trail",
	"stopped", "decisions", "decision show", "decision rule", "decision ask", "workflow pack", "connect",
	"help", "workflow"} // help and workflow print text and need no server

// VAQ-347: for an existing project, intake changes nothing in the
// repository, its documents or its tickets and files no tickets. Every
// tool and command it names reads, but save_brief and ask_decision; it
// never names a git command that writes, and it needs no workflow
// settings.
func TestIntakeChangesNothing(t *testing.T) {
	full := intakeText(t)
	out := intakeExisting(full)
	// The project being read is untrusted: intake never builds or runs
	// its code, not even to check a command's spelling (review of run AI).
	if strings.Contains(full, "go run") {
		t.Error("intake tells the agent to go run something")
	}
	// The gate is the owner's: only the answer fills it.
	if strings.Contains(full, "a command you ran") {
		t.Error("intake lets the agent choose the gate")
	}
	if !strings.Contains(full, "## 7. A new project") || strings.Contains(out, "## 7.") || strings.Contains(out, "## 8.") || !strings.Contains(out, "## 9. Report") {
		t.Fatal("intakeExisting doesn't drop just the new project's steps")
	}
	tools := 0
	for _, m := range regexp.MustCompile("`([a-z]+(?:_[a-z]+)+)`").FindAllStringSubmatch(out, -1) {
		tools++
		if !slices.Contains(intakeReads, m[1]) {
			t.Errorf("an existing project's intake names %s", m[1])
		}
	}
	if tools < 10 {
		t.Fatalf("found %d tools", tools)
	}
	for _, m := range regexp.MustCompile("`vaquero ([^`]+)`").FindAllStringSubmatch(out, -1) {
		f := strings.Fields(m[1])
		one, two := f[0], f[0]
		if len(f) > 1 {
			two = f[0] + " " + f[1]
		}
		if !slices.Contains(intakeCommands, one) && !slices.Contains(intakeCommands, two) {
			t.Errorf("an existing project's intake names vaquero %s", m[1])
		}
	}
	for _, bad := range []string{"`create_ticket`", "`update_ticket`", "`move_ticket`", "`claim_ticket`", "`create_comment`", "`save_plan`",
		"`log_work`", "`answer_decision`", "`go_decision`", "`record_audit`", "git commit", "git init", "git add", "git push",
		"git checkout", "git worktree add", "git stash", "> .vaquero", "No workflow settings on main: run"} {
		if strings.Contains(out, bad) {
			t.Errorf("an existing project's intake says %q", bad)
		}
	}
	for _, want := range []string{
		"changes nothing in the repository, its documents or its tickets", "files no tickets",
		"never edits, commits, branches, checks out, stashes, fetches or pushes", "never runs the project's build, tests or scripts",
		"never moves, edits, claims or comments on a ticket", "never answers a decision, its own included",
		"Intake needs no workflow settings", "never writes, fills in or guesses one",
		"the owner can start one with `vaquero connect`", "Only the owner sets the repository",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the intake prompt lacks %q", want)
		}
	}
}

// VAQ-347: an existing project's intake, in order: read, the brief (never
// a person's overwritten unasked), the found rulings and assumptions, at
// most ten of each, and one "Where next?" with a health check naming every
// audit kind.
func TestIntakeSteps(t *testing.T) {
	out := intakeText(t)
	prev, prevHead := -1, ""
	for _, head := range []string{"## 1. Read what Vaquero has", "## 2. Which kind of project", "## 3. Read the repository",
		"## 4. Write the brief", "## 5. Record what was decided and what was assumed", "## 6. Ask where next"} {
		i := strings.Index(out, head)
		if i < 0 || i <= prev {
			t.Fatalf("%q at %d, not after %q at %d", head, i, prevHead, prev)
		}
		prev, prevHead = i, head
	}
	for _, want := range []string{
		"There is no project VAQ: make it with vaquero project new VAQ NAME, then start intake again.",
		"unknown: no repository", "vaquero project edit VAQ --repo PATH", "that isn't a stop",
		"never copy it into the brief", "Documents stay where they are",
		"**What it is**", "**For whom**", "**How it is built and tested**", "**Architecture as it stands**", "Never a command you didn't find",
		"never overwrite it unasked", "Only when the owner asked for a revision", "the revision you read",
		"basis found", "source where it was found", "basis assumed", "no options", "at most ten of each", "the ones that matter most",
		"Skip anything `list_trail` already holds", "never guess a reason",
		"the question \"Where next?\"", "three or four options", "trade-off as the option's text", "\"A health check\"",
		"the `audit` prompt", "answer in words with a direction of their own", "Don't wait for the answer",
		"`vaquero brief save VAQ -`", "`vaquero decision rule VAQ QUESTION ANSWER --found SOURCE", "`vaquero decision ask VAQ QUESTION --assumed --source WHERE",
		"`vaquero trail VAQ`", "`vaquero stopped VAQ`",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the intake prompt lacks %q", want)
		}
	}
	where := stepOf(out, "## 6. Ask where next")
	for _, k := range Packs() {
		if !strings.Contains(where, k) {
			t.Errorf("the health check doesn't name the %s audit", k)
		}
	}
	if strings.Contains(out, "!") {
		t.Error("an exclamation point")
	}
}

// VAQ-348: a new project's intake drafts the brief from the owner's first
// sentence, lists every guess as assumed, offers a first handful of
// tickets in "Where next?" and files only what the answer names, in a
// backlog status; it sets up a repository only when the answer says to,
// never pushes, and leaves the repository setting to the owner.
func TestIntakeNewProject(t *testing.T) {
	out := intakeText(t)
	if s := stepOf(out, "## 2. Which kind of project"); !strings.Contains(s, "no tickets, no brief, and no repository or an empty one") || !strings.Contains(s, "go to step 7") {
		t.Errorf("step 2: %q", s)
	}
	brief, where := stepOf(out, "## 7. A new project: the brief"), stepOf(out, "## 8. A new project: where next, then carry it out")
	for _, want := range []string{
		"first sentence of direction", "ask in the terminal", "There is an interview only when the owner asks for one",
		"**Constraints**", "**First architectural choices**", "a line of reasoning", "`save_brief`", "no revision",
		"basis assumed", "List every guess",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("step 7 lacks %q", want)
		}
	}
	for _, want := range []string{
		"three to seven", "Don't file them yet", "the question \"Where next?\"", "no `tickets`", "number the drafted tickets",
		"three or four options", "answer in words", "`vaquero wait ID --agent NAME` as a background command", "the `wait` tool",
		"relay their words with `answer_decision`", "never answer it yourself", "exits 5", "file nothing, set up nothing",
		"carry out exactly what the answer says and nothing else", "`create_ticket`", "plain items", "AC-1, AC-2",
		"first backlog status from `list_statuses`", "Never claim, plan or start them",
		"only when the answer says to set one up, and only what it says", "never guess", "Never add a remote, never push",
		"vaquero project edit VAQ --repo PATH", "`vaquero workflow settings > .vaquero/workflow.md`", "Never guess a value",
		"`vaquero workflow settings --check .vaquero/workflow.md`", "`vaquero ticket new VAQ TITLE --body - --status STATUS --agent NAME`",
		"it never starts the work",
	} {
		if !strings.Contains(where, want) {
			t.Errorf("step 8 lacks %q", want)
		}
	}
	// The ask comes before the wait, the wait before any filing.
	if a, w, c := strings.Index(where, "Ask one"), strings.Index(where, "Wait for the answer"), strings.Index(where, "`create_ticket`"); a < 0 || a > w || w > c {
		t.Errorf("step 8 out of order: ask %d, wait %d, file %d", a, w, c)
	}
	// Filing and repository work live in step 8 alone.
	for _, w := range []string{"`create_ticket`", "git init", "`vaquero ticket new"} {
		if strings.Count(out, w) != strings.Count(where, w) {
			t.Errorf("%s outside step 8", w)
		}
	}
}

func packTexts() []string {
	var out []string
	for _, k := range Packs() {
		b, _ := Pack(k)
		out = append(out, b)
	}
	return out
}

// VAQ-181: Vaquero's own audit packs, in .vaquero/audits, have every
// heading of their kind in the template's order, a body under each, no
// template placeholder left (the audit prompt treats one as a missing
// section) and no exclamation point.
func TestVaqueroAuditPacks(t *testing.T) {
	spans := regexp.MustCompile("`[^`\n]*`")
	angle := regexp.MustCompile(`<[^<>\n]+>`)
	for _, kind := range Packs() {
		b, err := os.ReadFile(filepath.Join("..", "..", ".vaquero", "audits", kind+".md"))
		if err != nil {
			t.Fatal(err)
		}
		pack := string(b)
		if m := MissingHeadings(kind, pack); len(m) != 0 {
			t.Errorf("%s pack lacks %v", kind, m)
		}
		var want []string
		for _, h := range headings[kind] {
			want = append(want, h.name)
		}
		if got := packHeadings(pack); !slices.Equal(got, want) {
			t.Errorf("%s pack headings %v, want %v", kind, got, want)
		}
		// Each section has a body.
		for i, part := range strings.Split(pack, "\n## ")[1:] {
			if _, body, _ := strings.Cut(part, "\n"); strings.TrimSpace(body) == "" {
				t.Errorf("%s pack: section %d is empty", kind, i+1)
			}
		}
		// No placeholder of the template survives, and no <…> outside
		// code: prose that needs a literal tag puts it in backticks.
		tmpl, _ := Pack(kind)
		for _, p := range angle.FindAllString(tmpl, -1) {
			if strings.Contains(pack, p) {
				t.Errorf("%s pack still holds the template's %s", kind, p)
			}
		}
		fenced := false
		for n, line := range strings.Split(pack, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				fenced = !fenced
				continue
			}
			if fenced {
				continue
			}
			if m := angle.FindString(spans.ReplaceAllString(line, "")); m != "" {
				t.Errorf("%s pack line %d: %s outside code", kind, n+1, m)
			}
		}
		if strings.Contains(pack, "!") {
			t.Errorf("%s pack: an exclamation point", kind)
		}
	}
}

// VAQ-181, review rounds 1 and 2: in Vaquero's qa pack every command fails
// closed. A bare `vaquero`, or another install's binary, would talk to the
// owner's tracker, so no code in the pack calls one: the scratch binary is
// "${QA:?}/bin/vaquero" (Boot's own block, which sets it up, uses
// "$qa/bin/vaquero"), the directory and port are ${QA:?} and ${PORT:?},
// every fenced block after Boot's opens by sourcing the env file, and the
// tracker's :7878 appears nowhere. Only a sentence in Never targets or
// Limits that forbids ("never", "out of bounds") may name such a command.
func TestQAPackRunsOnlyTheScratchBinary(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".vaquero", "audits", "qa.md"))
	if err != nil {
		t.Fatal(err)
	}
	problems, blocks := qaPackProblems(string(b))
	for _, p := range problems {
		t.Error(p)
	}
	if blocks < 4 {
		t.Fatalf("found %d fenced blocks", blocks)
	}
	// Final review: the filing exception is the audit prompt's list, in a
	// shell without the env, never a command spelled out here.
	for _, want := range []string{"The one exception is filing", "has not sourced `tmp/qa/env`", "`--agent NAME`"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("qa.md lacks %q", want)
		}
	}
}

// The checker itself, final review item 7: a span is found on the whole
// line before sentences are told apart, so a "; " inside a span never
// splits it, and a forbidding word inside a span never exempts it.
func TestQAPackCheckerCatches(t *testing.T) {
	head := "## Never targets\n\n"
	for name, text := range map[string]string{
		"bare in prose":           "Run `vaquero tickets VAQ` first.\n",
		"semicolon in a span":     "Try `cd /; vaquero tickets VAQ` first.\n",
		"period in a span":        head + "Never mind. Run `cd /. vaquero tickets VAQ` after.\n",
		"never inside the span":   head + "Run `echo never; vaquero tickets VAQ` first.\n",
		"beside a forbidding one": head + "Never run make dev; run `vaquero tickets VAQ` instead.\n",
		"tracker port in prose":   "Open 127.0.0.1:7878 now.\n",
		"unguarded QA":            "Run `$QA/bin/vaquero tickets VAQ`.\n",
		"another binary":          "Run `/opt/homebrew/bin/vaquero tickets VAQ`.\n",
		"bare in a fenced block":  "```\nvaquero tickets VAQ\n```\n",
	} {
		if problems, _ := qaPackProblems(text); len(problems) == 0 {
			t.Errorf("%s: not caught", name)
		}
	}
	for name, text := range map[string]string{
		"forbidding sentence": head + "Never run `vaquero server new`; never pass `--server` either.\n",
		"scratch binary":      "Run `\"${QA:?}/bin/vaquero\" tickets VAQ`.\n",
	} {
		if problems, _ := qaPackProblems(text); len(problems) != 0 {
			t.Errorf("%s: %v", name, problems)
		}
	}
}

// qaPackProblems is TestQAPackRunsOnlyTheScratchBinary's check of a qa
// pack's text: what breaks the pattern, and how many fenced blocks it has.
func qaPackProblems(text string) (problems []string, blocks int) {
	const source = ". /ABSOLUTE/REPO/tmp/qa/env || exit 1"
	bare := regexp.MustCompile(`(^|[\s;&|(` + "`" + `"])vaquero\s`)
	binary := regexp.MustCompile(`\S*bin/vaquero\b`)
	spans := regexp.MustCompile("`[^`\n]+`")
	unguarded := regexp.MustCompile(`\$\{?(QA|PORT)\b`)
	clause := regexp.MustCompile(`\.\s|;\s`)
	allowed := []string{"${QA:?}/bin/vaquero", "$qa/bin/vaquero", "bin/vaquero"}
	fail := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }
	check := func(n int, code string) {
		if bare.MatchString(code) {
			fail("qa.md line %d runs a bare vaquero: %s", n, code)
		}
		for _, m := range binary.FindAllString(code, -1) {
			if !slices.Contains(allowed, strings.TrimLeft(m, `"'(`)) {
				fail("qa.md line %d runs another vaquero, %s: %s", n, m, code)
			}
		}
		if strings.Contains(code, ":7878") {
			fail("qa.md line %d names the tracker's port: %s", n, code)
		}
		rest := strings.NewReplacer("${QA:?}", "", "${PORT:?}", "").Replace(code)
		if unguarded.MatchString(rest) {
			fail("qa.md line %d uses QA or PORT without :?: %s", n, code)
		}
	}
	forbids := func(s string) bool {
		l := strings.ToLower(s)
		return strings.Contains(l, "never") || strings.Contains(l, "out of bounds")
	}
	section, fenced, firstLine := "", false, false
	for i, line := range strings.Split(text, "\n") {
		n := i + 1
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			if fenced {
				blocks++
				firstLine = true
			}
			continue
		}
		if fenced {
			if firstLine && blocks > 1 && line != source {
				fail("qa.md line %d: block %d doesn't open with %q", n, blocks, source)
			}
			firstLine = false
			check(n, line)
			continue
		}
		if name, ok := strings.CutPrefix(line, "## "); ok {
			section = name
		}
		// Spans first, on the whole line; then the sentences (". " and
		// "; " end one) are found with every span blanked out, so neither
		// a separator nor a forbidding word inside code counts. The
		// exemption is per sentence, and only in Never targets and Limits,
		// so a permitted command beside a forbidding sentence is still
		// checked.
		locs := spans.FindAllStringIndex(line, -1)
		masked := []byte(line)
		for _, l := range locs {
			for k := l[0] + 1; k < l[1]-1; k++ {
				masked[k] = '_'
			}
		}
		starts := []int{0}
		for _, l := range clause.FindAllStringIndex(string(masked), -1) {
			starts = append(starts, l[1])
		}
		ends := append(starts[1:len(starts):len(starts)], len(line))
		exempt := make([]bool, len(starts))
		for j := range starts {
			exempt[j] = (section == "Never targets" || section == "Limits") && forbids(string(masked[starts[j]:ends[j]]))
			if !exempt[j] && strings.Contains(line[starts[j]:ends[j]], ":7878") {
				fail("qa.md line %d names the tracker's port: %s", n, line[starts[j]:ends[j]])
			}
		}
		for _, l := range locs {
			j := 0
			for j+1 < len(starts) && starts[j+1] <= l[0] {
				j++
			}
			if !exempt[j] {
				check(n, strings.Trim(line[l[0]:l[1]], "`"))
			}
		}
	}
	return problems, blocks
}

// moveWord is "move" as a word of its own: not moves, moved or remove.
var moveWord = regexp.MustCompile(`(?i)\bmove\b`)

// handMoves is every sentence of text that tells the agent to move a
// ticket itself (W-R13: Vaquero moves a run's tickets): any naming
// `move_ticket`, and any with the verb "move" but "Move no ticket
// yourself.".
func handMoves(text string) []string {
	var bad []string
	for line := range strings.SplitSeq(text, "\n") {
		for s := range strings.SplitSeq(line, ". ") {
			s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "- "))
			switch {
			case strings.Contains(s, "`move_ticket`"):
				bad = append(bad, s)
			case strings.HasPrefix(s, "Move no ticket yourself"):
			case moveWord.MatchString(s):
				bad = append(bad, s)
			}
		}
	}
	return bad
}

// TestHandMovesCatches holds handMoves to what it guards: a line telling
// the agent to move its tickets fails even beside Vaquero's own moves, and
// the shipped wording passes.
func TestHandMovesCatches(t *testing.T) {
	work, _ := Get("work")
	out, err := Render(work, map[string]string{"ticket": "VAQ-12"})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"- Move VAQ-12 to In review.",
		"- Then move each sub-ticket to Done with the API.",
		"- Move the run's tickets to Done.",
		"- Use `move_ticket` on VAQ-12.",
	} {
		if len(handMoves(out+"\n"+bad+"\n")) == 0 {
			t.Errorf("handMoves passes %q", bad)
		}
	}
	if bad := handMoves(out); len(bad) != 0 {
		t.Errorf("the shipped prompt: %q", bad)
	}
}

// validSettings is a filled-in settings file, the base each refusal case
// changes one section of.
const validSettings = "# Workflow settings\n\nContext.\n\n" +
	"## Gate\n\n```\nmake test\n```\n\nRun make e2e too for a page.\n\n" +
	"## Branches\n\n- Ticket: `{key}-{number}-{slug}`\n- Epic: `{run}`\n\n" +
	"## Commits\n\n- Subject: `{Area}: {summary} ({ticket})`\n- Signed-off-by: A Person\n\n" +
	"## Merge\n\nmerge\n\n" +
	"## Hard stops\n\n- pushing\n- tagging a release\n\n" +
	"## Audits\n\n| Audit | Merged runs | Days |\n|---|---|---|\n| qa | 3 | 7 |\n| hygiene | 5 | 14 |\n| continuity | 5 | 14 |\n| docs | 0 | 0 |\n"

// section replaces the body of the ## name section of src with body.
func section(t *testing.T, src, name, body string) string {
	t.Helper()
	head := "## " + name + "\n"
	i := strings.Index(src, head)
	if i < 0 {
		t.Fatalf("no section %s", name)
	}
	rest := src[i+len(head):]
	end := strings.Index(rest, "\n## ")
	if end < 0 {
		end = len(rest)
	} else {
		end++
	}
	return src[:i+len(head)] + "\n" + body + "\n\n" + rest[end:]
}

// VAQ-186, AC-R10, AC-R11: the settings reader.
func TestParseSettings(t *testing.T) {
	s, problems := ParseSettings(validSettings)
	if len(problems) != 0 {
		t.Fatalf("valid: %+v", problems)
	}
	want := Settings{
		Gate: "make test", GateNotes: "Run make e2e too for a page.",
		TicketBranch: "{key}-{number}-{slug}", EpicBranch: "{run}",
		CommitSubject: "{Area}: {summary} ({ticket})", CommitTrailers: []string{"Signed-off-by: A Person"},
		Merge: "merge", HardStops: []string{"pushing", "tagging a release"},
		Audits: map[string]Cadence{"qa": {3, 7}, "hygiene": {5, 14}, "continuity": {5, 14}, "docs": {0, 0}},
	}
	if fmt.Sprintf("%+v", s) != fmt.Sprintf("%+v", want) {
		t.Fatalf("got  %+v\nwant %+v", s, want)
	}

	// The template parses with every section unfilled.
	_, problems = ParseSettings(SettingsTemplate())
	var unfilled []string
	for _, p := range problems {
		if p.Say != "missing or unfilled" || p.Line == 0 {
			t.Errorf("template: %+v", p)
		}
		unfilled = append(unfilled, p.Section)
	}
	if !slices.Equal(unfilled, SettingsSections) {
		t.Errorf("template unfilled: %v", unfilled)
	}

	// none for Hard stops is an empty list; fast-forward is a merge.
	s, problems = ParseSettings(section(t, section(t, validSettings, "Hard stops", "none"), "Merge", "`fast-forward`"))
	if len(problems) != 0 || s.HardStops == nil || len(s.HardStops) != 0 || s.Merge != "fast-forward" || s.MergeCI != "" {
		t.Fatalf("none: %+v %+v", s, problems)
	}
	// VAQ-319: the Merge section may name the CI workflow run before the
	// merge approval, with the style before or after it.
	for _, body := range []string{"merge\n\n- CI: `ci.yml`", "- CI: gate.yaml\n\n`merge`"} {
		s, problems = ParseSettings(section(t, validSettings, "Merge", body))
		if want := map[bool]string{true: "ci.yml", false: "gate.yaml"}[strings.HasPrefix(body, "merge")]; len(problems) != 0 || s.Merge != "merge" || s.MergeCI != want {
			t.Errorf("%q: %+v %+v", body, s, problems)
		}
	}

	for _, c := range []struct {
		name, sect, body, say string
	}{
		{"two blocks", "Gate", "```\nmake test\n```\n\n```\nmake e2e\n```", "there are 2 fenced code blocks; keep one, holding the command"},
		{"no block", "Gate", "make test", "there is no fenced code block holding the command"},
		{"empty block", "Gate", "```\n```", "the code block is empty"},
		{"two lines", "Gate", "```\nmake gen\nmake test\n```", "the code block holds more than one line; put the command on one line"},
		{"unclosed", "Gate", "```\nmake test", "a fenced code block isn't closed"},
		{"unknown placeholder", "Branches", "- Ticket: `{key}-{foo}`\n- Epic: `{run}`", "{foo} isn't a placeholder of the Ticket pattern; use {key}, {number} and {slug}"},
		{"ticket needs number", "Branches", "- Ticket: `{key}-{slug}`\n- Epic: `{run}`", "the Ticket pattern needs {number}, so each ticket gets its own branch"},
		{"bad branch character", "Branches", "- Ticket: `{key} {number}`\n- Epic: `{run}`", "the Ticket pattern holds a character a branch name can't: use letters, digits, ., _, / and -"},
		{"no epic", "Branches", "- Ticket: `{key}-{number}`", "there is no Epic item"},
		{"unknown item", "Branches", "- Ticket: `{key}-{number}`\n- Epic: `{run}`\n- Hotfix: `x`", "Hotfix isn't an item here; use Ticket and Epic"},
		{"no ticket in subject", "Commits", "- Subject: `{Area}: {summary}`", "the subject needs ({ticket}), so a ticket's commits can be found by its key"},
		{"unknown in subject", "Commits", "- Subject: `{area}: {summary} ({ticket})`", "{area} isn't a placeholder of the subject; use {Area}, {summary} and {ticket}"},
		{"prose trailer", "Commits", "- Subject: `{Area}: {summary} ({ticket})`\n- Keep subjects short", "Keep subjects short isn't a trailer; write each as Name: value"},
		{"trailing slash", "Branches", "- Ticket: `{key}-{number}/`\n- Epic: `{run}`", "the Ticket pattern holds a character a branch name can't: use letters, digits, ., _, / and -"},
		{"lock suffix", "Branches", "- Ticket: `{key}-{number}.lock`\n- Epic: `{run}`", "the Ticket pattern holds a character a branch name can't: use letters, digits, ., _, / and -"},
		{"double slash", "Branches", "- Ticket: `{key}//{number}`\n- Epic: `{run}`", "the Ticket pattern holds a character a branch name can't: use letters, digits, ., _, / and -"},
		{"short separator", "Audits", "| Audit | Merged runs | Days |\n|---|---|\n| qa | 3 | 7 |", "the table has no line of dashes under its header"},
		{"no subject", "Commits", "- Signed-off-by: A Person", "there is no Subject item"},
		{"squash", "Merge", "squash", "squash isn't allowed: Vaquero records a run's merge only when its approved head reaches main; use merge or fast-forward"},
		{"rebase", "Merge", "rebase", "rebase isn't allowed: Vaquero records a run's merge only when its approved head reaches main; use merge or fast-forward"},
		{"other merge", "Merge", "octopus", "use merge or fast-forward, not octopus"},
		{"two words", "Merge", "merge always", "use merge or fast-forward, not merge always"},
		{"ci alone", "Merge", "- CI: `ci.yml`", "there is no merge style; write merge or fast-forward"},
		{"ci not a file", "Merge", "merge\n\n- CI: `make ci`", "the CI workflow is make ci; name a workflow file such as ci.yml (letters, digits, ., _ and -, ending .yml or .yaml)"},
		{"ci path", "Merge", "merge\n\n- CI: `../ci.yml`", "the CI workflow is ../ci.yml; name a workflow file such as ci.yml (letters, digits, ., _ and -, ending .yml or .yaml)"},
		{"ci twice", "Merge", "merge\n\n- CI: ci.yml\n- CI: gate.yml", "CI is listed twice"},
		{"other merge item", "Merge", "merge\n\n- Squash: yes", "Squash isn't an item here; the one item is CI"},
		{"no stops", "Hard stops", "Ask first.", "list the hard stops, or write none"},
		{"unknown kind", "Audits", "| Audit | Merged runs | Days |\n|---|---|---|\n| qa | 3 | 7 |\n| hygiene | 5 | 14 |\n| continuity | 5 | 14 |\n| docs | 5 | 14 |\n| perf | 1 | 1 |", "perf isn't an audit kind; use qa, hygiene, continuity and docs"},
		{"missing kind", "Audits", "| Audit | Merged runs | Days |\n|---|---|---|\n| qa | 3 | 7 |\n| hygiene | 5 | 14 |\n| continuity | 5 | 14 |", "there is no row for docs"},
		{"twice", "Audits", "| Audit | Merged runs | Days |\n|---|---|---|\n| qa | 3 | 7 |\n| qa | 3 | 7 |\n| hygiene | 5 | 14 |\n| continuity | 5 | 14 |\n| docs | 5 | 14 |", "qa has two rows"},
		{"minus one", "Audits", "| Audit | Merged runs | Days |\n|---|---|---|\n| qa | 3 | -1 |\n| hygiene | 5 | 14 |\n| continuity | 5 | 14 |\n| docs | 5 | 14 |", "qa's Days is -1; use a whole number from 0 to 1000"},
		{"too many", "Audits", "| Audit | Merged runs | Days |\n|---|---|---|\n| qa | 3 | 1001 |\n| hygiene | 5 | 14 |\n| continuity | 5 | 14 |\n| docs | 5 | 14 |", "qa's Days is 1001; use a whole number from 0 to 1000"},
		{"bad header", "Audits", "| Kind | Runs | Days |\n|---|---|---|\n| qa | 3 | 7 |", "the table's header isn't | Audit | Merged runs | Days |"},
		{"no table", "Audits", "Every week.", "there is no table with the header | Audit | Merged runs | Days |"},
		{"short row", "Audits", "| Audit | Merged runs | Days |\n|---|---|---|\n| qa | 3 |\n| hygiene | 5 | 14 |\n| continuity | 5 | 14 |\n| docs | 5 | 14 |", "a row has 2 cells, not 3"},
	} {
		src := section(t, validSettings, c.sect, c.body)
		_, problems := ParseSettings(src)
		if len(problems) != 1 || problems[0].Section != c.sect || problems[0].Say != c.say || problems[0].Line == 0 {
			t.Errorf("%s: %+v", c.name, problems)
			continue
		}
		// The line named is in the section.
		lines := strings.Split(src, "\n")
		start := slices.Index(lines, "## "+c.sect) + 1
		if problems[0].Line <= start || problems[0].Line > len(lines) {
			t.Errorf("%s: line %d, the section starts at %d", c.name, problems[0].Line, start)
		}
	}

	// Sections out of order are still found, and the missing are named.
	parts := strings.Split(validSettings, "\n## ")
	shuffled := parts[0] + "\n## " + parts[6] + "\n## " + parts[3] + "\n## " + parts[1] + "\n"
	s, problems = ParseSettings(shuffled)
	var missing []string
	for _, p := range problems {
		if p.Say != "missing or unfilled" || p.Line != 0 {
			t.Errorf("shuffled: %+v", p)
		}
		missing = append(missing, p.Section)
	}
	if !slices.Equal(missing, []string{"Branches", "Hard stops", "Merge"}) && !slices.Equal(missing, []string{"Branches", "Merge", "Hard stops"}) {
		t.Errorf("missing %v", missing)
	}
	if s.Gate != "make test" || s.CommitSubject == "" || len(s.Audits) != 4 {
		t.Errorf("shuffled: %+v", s)
	}

	// A ## inside a code block isn't a section; ### is context; an
	// unknown ## section is left alone; a section twice is refused.
	s, problems = ParseSettings(section(t, validSettings, "Gate", "### Why\n\nNotes.\n\n```\nmake test\n```") + "\n## Later\n\nAnything.\n")
	if len(problems) != 0 || s.Gate != "make test" {
		t.Errorf("context: %+v %+v", s, problems)
	}
	_, problems = ParseSettings(validSettings + "\n## Merge\n\nmerge\n")
	if len(problems) != 1 || problems[0].Section != "Merge" || problems[0].Say != "the section appears twice" {
		t.Errorf("twice: %+v", problems)
	}

	// Untrusted text: bounded and plain.
	_, problems = ParseSettings(strings.Repeat("x", MaxSettings+1))
	if len(problems) != 1 || problems[0].Section != "" || problems[0].Say != "the file is over 64 KiB" {
		t.Errorf("large: %+v", problems)
	}
	// A tag-like text that isn't the template's own placeholder is a value.
	if s, problems = ParseSettings(section(t, validSettings, "Hard stops", "- Changing the `<script nonce>` handling")); len(problems) != 0 || s.HardStops[0] != "Changing the `<script nonce>` handling" {
		t.Errorf("tag: %+v %+v", s, problems)
	}
	// Exactly MaxSettingsLines lines, the last ending in a newline, is
	// within bounds.
	padded := validSettings + strings.Repeat("\n", MaxSettingsLines-strings.Count(validSettings, "\n"))
	if strings.Count(padded, "\n") != MaxSettingsLines {
		t.Fatal("padding")
	}
	if _, problems = ParseSettings(padded); len(problems) != 0 {
		t.Errorf("2,000 lines: %+v", problems)
	}
	_, problems = ParseSettings(strings.Repeat("\n", MaxSettingsLines+1))
	if len(problems) != 1 || problems[0].Say != "the file has more than 2,000 lines" {
		t.Errorf("long: %+v", problems)
	}
	_, problems = ParseSettings(section(t, validSettings, "Hard stops", "- push\x1b[2J"))
	if len(problems) != 1 || problems[0].Section != "Hard stops" || problems[0].Say != "a line holds a control character" {
		t.Errorf("control: %+v", problems)
	}
	_, problems = ParseSettings(section(t, validSettings, "Gate", "```\n"+strings.Repeat("y", 501)+"\n```"))
	if len(problems) != 1 || problems[0].Say != "the command is over 500 characters" {
		t.Errorf("long gate: %+v", problems)
	}
	if _, problems = ParseSettings(strings.ReplaceAll(validSettings, "\n", "\r\n")); len(problems) != 0 {
		t.Errorf("CRLF: %+v", problems)
	}
	// The Audits rows are core's audit kinds.
	if !slices.Equal(Packs(), core.AuditKinds) {
		t.Errorf("kinds %v, core's %v", Packs(), core.AuditKinds)
	}
}

// VAQ-186: the template's sections are SettingsSections in order, each
// with a placeholder to fill, and no exclamation point.
func TestSettingsTemplate(t *testing.T) {
	tmpl := SettingsTemplate()
	if got := packHeadings(tmpl); !slices.Equal(got, SettingsSections) {
		t.Fatalf("headings %v", got)
	}
	for i, part := range strings.Split(tmpl, "\n## ")[1:] {
		if !unfilledRE.MatchString(part) {
			t.Errorf("section %s has no <…>", SettingsSections[i])
		}
	}
	intro, _, _ := strings.Cut(tmpl, "\n## ")
	for _, want := range []string{"from main", "stop"} {
		if !strings.Contains(intro, want) {
			t.Errorf("the intro doesn't say %q", want)
		}
	}
	if strings.Contains(tmpl, "!") {
		t.Error("an exclamation point")
	}
}

// VAQ-186: Vaquero's own .vaquero/workflow.md reads clean, keeps nothing
// of the template's, and has no <…> outside code and no exclamation point.
func TestVaqueroWorkflowSettings(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".vaquero", "workflow.md"))
	if err != nil {
		t.Fatal(err)
	}
	file := string(b)
	s, problems := ParseSettings(file)
	if len(problems) != 0 {
		t.Fatalf("%+v", problems)
	}
	if s.Gate != "make gen && make fmt && make vet && make lint && VQ_GIT_REQUIRE=1 make test" || s.Merge != "merge" || s.MergeCI != "ci.yml" ||
		s.TicketBranch != "{key}-{number}-{slug}" || s.EpicBranch != "{run}" || s.CommitSubject != "{Area}: {summary} ({ticket})" ||
		len(s.HardStops) < 4 || s.Audits["qa"] != (Cadence{3, 7}) || s.Audits["docs"] != (Cadence{5, 14}) {
		t.Errorf("%+v", s)
	}
	// CLAUDE.md's timing (VAQ-318): the full gate once per run before its
	// merge approval, with e2e when the run changed a page, template, CSS or
	// app.js; the per-task check before every commit touching Go, SQL, templ
	// or CSS.
	for _, want := range []string{"once per run (or sweep), after the last change and before asking for the merge approval",
		"`VQ_E2E_REQUIRE_CHROME=1 make e2e` when the run changed a page, a template, CSS or app.js",
		"before every commit that touches Go, SQL, templ or CSS, is `make gen && make fmt && make vet && make lint && VQ_GIT_REQUIRE=1 make test-changed`"} {
		if !strings.Contains(s.GateNotes, want) {
			t.Errorf("notes lack %q: %q", want, s.GateNotes)
		}
	}
	if !strings.Contains(s.GateNotes, "VQ_E2E_REQUIRE_CHROME=1 make e2e") || !strings.Contains(s.GateNotes, "make ci") ||
		!strings.Contains(s.GateNotes, "In a new worktree, `make gen` installs the npm packages itself") {
		t.Errorf("notes: %q", s.GateNotes)
	}
	angle := regexp.MustCompile(`<[^<>\n]+>`)
	for _, p := range angle.FindAllString(SettingsTemplate(), -1) {
		if strings.Contains(file, p) {
			t.Errorf("still holds the template's %s", p)
		}
	}
	spans := regexp.MustCompile("`[^`\n]*`")
	fenced := false
	for n, line := range strings.Split(file, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if !fenced {
			if m := angle.FindString(spans.ReplaceAllString(line, "")); m != "" {
				t.Errorf("line %d: %s outside code", n+1, m)
			}
		}
	}
	if strings.Contains(file, "!") {
		t.Error("an exclamation point")
	}
}
