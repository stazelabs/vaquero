package workflow

// Workflow settings (VAQ-186, AC-R10): a repository's .vaquero/workflow.md,
// beside .vaquero/audits/, tells the prompts its gate, branch patterns,
// commit subject, merge style (and the CI workflow run before a merge),
// hard stops and audit cadence. It is fixed Markdown: six ## sections
// (SettingsSections), found in any order, each required; text before the
// first, a ### heading and any other ## section are context. A section still holding a template placeholder (<the …>)
// is unfilled. The file is repository text, so it is untrusted: the reader
// is bounded (MaxSettings, MaxSettingsLines, maxSettingsLine), refuses
// control characters, and every problem names its section and line.

import (
	_ "embed"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/stazelabs/vaquero/internal/units"
)

//go:embed settings.md
var settingsTemplate string

// templateHolders are the template's placeholders.
var templateHolders = unfilledRE.FindAllString(settingsTemplate, -1)

// SettingsTemplate is the workflow settings template, as written:
// `vaquero workflow settings` prints it; `vaquero connect` proposes a
// filled-in file instead (ProposeSettings, VAQ-349).
func SettingsTemplate() string { return settingsTemplate }

// SettingsPath is where a repository keeps its workflow settings.
const SettingsPath = ".vaquero/workflow.md"

// SettingsSections are the settings file's ## sections, in order.
var SettingsSections = []string{"Gate", "Branches", "Commits", "Merge", "Hard stops", "Audits"}

// Bounds on the settings file.
const (
	MaxSettings      = 64 << 10
	MaxSettingsLines = 2000
	maxSettingsLine  = 1000
	maxGate          = 500
	maxPattern       = 200
)

// Settings is a parsed settings file. A section with a problem leaves its
// fields zero; HardStops is empty, not nil, for none.
type Settings struct {
	Gate           string
	GateNotes      string
	TicketBranch   string
	EpicBranch     string
	CommitSubject  string
	CommitTrailers []string
	Merge          string
	MergeCI        string
	HardStops      []string
	Audits         map[string]Cadence
}

// Cadence is when an audit is due: every Runs merged runs or Days days,
// whichever first; 0 turns that part off.
type Cadence struct{ Runs, Days int }

// SettingsProblem is why a section can't be used. Say is "missing or
// unfilled", or the sentence a prompt quotes after "can't be read:".
// Section is "" for the file as a whole; Line is 1-based, 0 for a missing
// section.
type SettingsProblem struct {
	Section string
	Line    int
	Say     string
}

// Unfilled is the Say of a missing or unfilled section.
const Unfilled = "missing or unfilled"

var (
	// unfilledRE is a template placeholder: <, a lower-case letter, then
	// words with at least one space, then >. A section is unfilled only
	// while it holds one of the template's own (templateHolders), so a
	// filled-in `<script nonce>` reads as written.
	unfilledRE    = regexp.MustCompile(`<[a-z][^<>\n]* [^<>\n]*>`)
	trailerRE     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*: \S`)
	braceRE       = regexp.MustCompile(`\{[^{}]*\}`)
	branchCharsRE = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	separatorRE   = regexp.MustCompile(`^:?-+:?$`)
	digitsRE      = regexp.MustCompile(`^[0-9]{1,4}$`)
	ciFileRE      = regexp.MustCompile(`^[A-Za-z0-9._-]+\.ya?ml$`)
)

type line struct {
	n    int
	text string
}

type settingsSection struct {
	head int
	body []line
}

// ParseSettings reads a settings file. Every section in SettingsSections
// order with a problem gives one, the first found in it.
func ParseSettings(src string) (Settings, []SettingsProblem) {
	if len(src) > MaxSettings {
		return Settings{}, []SettingsProblem{{Say: "the file is over 64 KiB"}}
	}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	raw := strings.Split(src, "\n")
	if strings.Count(strings.TrimSuffix(src, "\n"), "\n") >= MaxSettingsLines {
		return Settings{}, []SettingsProblem{{Say: "the file has more than 2,000 lines"}}
	}
	sections := map[string]*settingsSection{}
	var problems []SettingsProblem
	twice := map[string]int{}
	unclosed := map[string]int{}
	var cur *settingsSection
	curName, fenced, fenceLine := "", false, 0
	for i, text := range raw {
		n := i + 1
		trimmed := strings.TrimRight(text, " \t")
		name, isHead := strings.CutPrefix(trimmed, "## ")
		name = strings.TrimSpace(name)
		known := isHead && slices.Contains(SettingsSections, name)
		// A known heading closes a fence left open, so one unclosed block
		// can't hide the sections after it.
		if fenced && known {
			if curName != "" {
				unclosed[curName] = fenceLine
			}
			fenced = false
		}
		if !fenced && isHead {
			cur, curName = nil, ""
			if known {
				if sections[name] != nil {
					if twice[name] == 0 {
						twice[name] = n
					}
				} else {
					cur = &settingsSection{head: n}
					sections[name] = cur
					curName = name
				}
			}
			continue
		}
		if isFence(text) {
			if !fenced {
				fenceLine = n
			}
			fenced = !fenced
		}
		if cur != nil {
			cur.body = append(cur.body, line{n, text})
		}
	}
	if fenced && curName != "" {
		unclosed[curName] = fenceLine
	}

	var s Settings
	for _, name := range SettingsSections {
		sec := sections[name]
		fail := func(n int, say string) { problems = append(problems, SettingsProblem{name, n, say}) }
		if sec == nil {
			fail(0, Unfilled)
			continue
		}
		if n := twice[name]; n != 0 {
			fail(n, "the section appears twice")
			continue
		}
		if n, say := plainProblem(sec); say != "" {
			fail(n, say)
			continue
		}
		if len(saying(sec.body)) == 0 || slices.ContainsFunc(sec.body, func(l line) bool {
			return slices.ContainsFunc(templateHolders, func(h string) bool { return strings.Contains(l.text, h) })
		}) {
			fail(sec.head, Unfilled)
			continue
		}
		if n := unclosed[name]; n != 0 {
			fail(n, "a fenced code block isn't closed")
			continue
		}
		var n int
		var say string
		switch name {
		case "Gate":
			n, say = parseGate(sec, &s)
		case "Branches":
			n, say = parseBranches(sec, &s)
		case "Commits":
			n, say = parseCommits(sec, &s)
		case "Merge":
			n, say = parseMerge(sec, &s)
		case "Hard stops":
			n, say = parseHardStops(sec, &s)
		case "Audits":
			n, say = parseAudits(sec, &s)
		}
		if say != "" {
			fail(n, say)
		}
	}
	return s, problems
}

func isFence(text string) bool {
	t := strings.TrimSpace(text)
	return strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")
}

// plainProblem refuses a control character (tab aside) or an over-long
// line, so nothing a prompt quotes from the file can steer a terminal.
func plainProblem(sec *settingsSection) (int, string) {
	for _, l := range sec.body {
		if strings.ContainsFunc(l.text, func(r rune) bool {
			return r != '\t' && (unicode.IsControl(r) || r == '\u2028' || r == '\u2029')
		}) {
			return l.n, "a line holds a control character"
		}
		if len([]rune(l.text)) > maxSettingsLine {
			return l.n, "a line is over 1,000 characters"
		}
	}
	return 0, ""
}

// saying is a body's lines that say something: not blank, not a ###
// heading.
func saying(body []line) []line {
	var out []line
	for _, l := range body {
		t := strings.TrimSpace(l.text)
		if t == "" || strings.HasPrefix(t, "###") {
			continue
		}
		out = append(out, l)
	}
	return out
}

// first is the section's first line that says something.
func first(sec *settingsSection) int {
	if c := saying(sec.body); len(c) > 0 {
		return c[0].n
	}
	return sec.head + 1
}

// quoted is untrusted text cut short for a message.
func quoted(s string) string { return units.Clip(strings.TrimSpace(s), 40) }

// and lists values in words: "a, b and c".
func and(values []string) string {
	if len(values) <= 1 {
		return strings.Join(values, "")
	}
	return strings.Join(values[:len(values)-1], ", ") + " and " + values[len(values)-1]
}

func parseGate(sec *settingsSection, s *Settings) (int, string) {
	var blocks [][]line
	var opens []int
	var notes []string
	in := false
	for _, l := range sec.body {
		if isFence(l.text) {
			if !in {
				blocks = append(blocks, nil)
				opens = append(opens, l.n)
			}
			in = !in
			continue
		}
		if in {
			blocks[len(blocks)-1] = append(blocks[len(blocks)-1], l)
			continue
		}
		if t := strings.TrimSpace(l.text); !strings.HasPrefix(t, "###") {
			notes = append(notes, strings.TrimRight(l.text, " \t"))
		}
	}
	switch {
	case len(blocks) == 0:
		return first(sec), "there is no fenced code block holding the command"
	case len(blocks) > 1:
		return opens[1], "there are " + strconv.Itoa(len(blocks)) + " fenced code blocks; keep one, holding the command"
	}
	cmd := saying(blocks[0])
	switch {
	case len(cmd) == 0:
		return opens[0], "the code block is empty"
	case len(cmd) > 1:
		return cmd[1].n, "the code block holds more than one line; put the command on one line"
	case len([]rune(strings.TrimSpace(cmd[0].text))) > maxGate:
		return cmd[0].n, "the command is over 500 characters"
	}
	s.Gate = strings.TrimSpace(cmd[0].text)
	s.GateNotes = strings.TrimSpace(strings.Join(notes, "\n"))
	return 0, ""
}

// item is a list item: a line at the margin starting "- " or "* ".
func item(text string) (string, bool) {
	for _, p := range []string{"- ", "* "} {
		if rest, ok := strings.CutPrefix(text, p); ok {
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}

// unticked is v without one pair of enclosing backticks.
func unticked(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '`' && v[len(v)-1] == '`' {
		return strings.TrimSpace(v[1 : len(v)-1])
	}
	return v
}

// field is an item's "Name: value", value unticked.
func field(it string) (string, string) {
	k, v, ok := strings.Cut(it, ":")
	if !ok {
		return strings.TrimSpace(it), ""
	}
	return strings.TrimSpace(k), unticked(v)
}

var (
	ticketHolders = []string{"{key}", "{number}", "{slug}"}
	epicHolders   = []string{"{key}", "{number}", "{slug}", "{run}"}
	subjectHolder = []string{"{Area}", "{summary}", "{ticket}"}
)

func parseBranches(sec *settingsSection, s *Settings) (int, string) {
	got := map[string]string{}
	for _, l := range saying(sec.body) {
		it, ok := item(l.text)
		if !ok {
			continue
		}
		k, v := field(it)
		var name string
		switch {
		case strings.EqualFold(k, "Ticket"):
			name = "Ticket"
		case strings.EqualFold(k, "Epic"):
			name = "Epic"
		default:
			return l.n, quoted(k) + " isn't an item here; use Ticket and Epic"
		}
		if _, dup := got[name]; dup {
			return l.n, name + " is listed twice"
		}
		holders, need := ticketHolders, []string{"{number}"}
		if name == "Epic" {
			holders, need = epicHolders, []string{"{run}", "{number}"}
		}
		if say := checkPattern(name, v, holders, need); say != "" {
			return l.n, say
		}
		got[name] = v
	}
	for _, name := range []string{"Ticket", "Epic"} {
		if _, ok := got[name]; !ok {
			return first(sec), "there is no " + name + " item"
		}
	}
	s.TicketBranch, s.EpicBranch = got["Ticket"], got["Epic"]
	return 0, ""
}

// checkPattern refuses a branch pattern with an unknown placeholder, a
// character a branch can't hold, or none of need.
func checkPattern(name, v string, holders, need []string) string {
	what := "the " + name + " pattern"
	if v == "" {
		return what + " is empty"
	}
	if len(v) > maxPattern {
		return what + " is over 200 characters"
	}
	for _, m := range braceRE.FindAllString(v, -1) {
		if !slices.Contains(holders, m) {
			return quoted(m) + " isn't a placeholder of " + what + "; use " + and(holders)
		}
	}
	if rest := braceRE.ReplaceAllString(v, "x"); !branchCharsRE.MatchString(rest) || strings.ContainsAny(rest, "{}") ||
		strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, "/") || strings.Contains(rest, "..") ||
		strings.Contains(rest, "//") || strings.HasSuffix(rest, "/") || strings.HasSuffix(rest, ".") || strings.HasSuffix(rest, ".lock") {
		return what + " holds a character a branch name can't: use letters, digits, ., _, / and -"
	}
	if !slices.ContainsFunc(need, func(h string) bool { return strings.Contains(v, h) }) {
		if name == "Ticket" {
			return what + " needs {number}, so each ticket gets its own branch"
		}
		return what + " needs {run} or {number}, so each epic gets its own branch"
	}
	return ""
}

func parseCommits(sec *settingsSection, s *Settings) (int, string) {
	subject, trailers := "", []string{}
	found := false
	for _, l := range saying(sec.body) {
		it, ok := item(l.text)
		if !ok {
			continue
		}
		k, v := field(it)
		if !strings.EqualFold(k, "Subject") {
			if !trailerRE.MatchString(unticked(it)) {
				return l.n, quoted(it) + " isn't a trailer; write each as Name: value"
			}
			trailers = append(trailers, unticked(it))
			continue
		}
		if found {
			return l.n, "Subject is listed twice"
		}
		found = true
		switch {
		case v == "":
			return l.n, "the subject is empty"
		case len(v) > maxPattern:
			return l.n, "the subject is over 200 characters"
		}
		for _, m := range braceRE.FindAllString(v, -1) {
			if !slices.Contains(subjectHolder, m) {
				return l.n, quoted(m) + " isn't a placeholder of the subject; use " + and(subjectHolder)
			}
		}
		if !strings.Contains(v, "({ticket})") {
			return l.n, "the subject needs ({ticket}), so a ticket's commits can be found by its key"
		}
		if !strings.Contains(v, "{summary}") {
			return l.n, "the subject needs {summary}"
		}
		subject = v
	}
	if !found {
		return first(sec), "there is no Subject item"
	}
	s.CommitSubject, s.CommitTrailers = subject, trailers
	return 0, ""
}

// parseMerge reads the merge style, the section's text outside list items,
// and its one optional item, `- CI: FILE`: the GitHub Actions workflow run
// on the run's pushed branch before its merge approval is asked (VAQ-319).
func parseMerge(sec *settingsSection, s *Settings) (int, string) {
	c := saying(sec.body)
	var words []line
	ci, ciLine := "", 0
	for _, l := range c {
		it, ok := item(l.text)
		if !ok {
			words = append(words, l)
			continue
		}
		k, v := field(it)
		if !strings.EqualFold(k, "CI") {
			return l.n, quoted(k) + " isn't an item here; the one item is CI"
		}
		if ciLine != 0 {
			return l.n, "CI is listed twice"
		}
		if !ciFileRE.MatchString(v) {
			return l.n, "the CI workflow is " + quoted(v) + "; name a workflow file such as ci.yml (letters, digits, ., _ and -, ending .yml or .yaml)"
		}
		ci, ciLine = v, l.n
	}
	if len(words) == 0 {
		return c[0].n, "there is no merge style; write merge or fast-forward"
	}
	var text []string
	for _, l := range words {
		text = append(text, strings.TrimSpace(l.text))
	}
	v := unticked(strings.Join(text, " "))
	switch w := strings.ToLower(v); w {
	case "merge", "fast-forward":
		s.Merge, s.MergeCI = w, ci
		return 0, ""
	case "squash", "rebase":
		return words[0].n, w + " isn't allowed: Vaquero records a run's merge only when its approved head reaches main; use merge or fast-forward"
	}
	return words[0].n, "use merge or fast-forward, not " + quoted(v)
}

func parseHardStops(sec *settingsSection, s *Settings) (int, string) {
	c := saying(sec.body)
	if len(c) == 1 && strings.EqualFold(strings.TrimRight(unticked(c[0].text), "."), "none") {
		s.HardStops = []string{}
		return 0, ""
	}
	var stops []string
	for _, l := range c {
		if it, ok := item(l.text); ok {
			if it != "" {
				stops = append(stops, it)
			}
			continue
		}
		// An indented line continues the item above it; any other line is
		// prose.
		if len(stops) > 0 && (strings.HasPrefix(l.text, " ") || strings.HasPrefix(l.text, "\t")) {
			stops[len(stops)-1] += " " + strings.TrimSpace(l.text)
		}
	}
	if len(stops) == 0 {
		return first(sec), "list the hard stops, or write none"
	}
	s.HardStops = stops
	return 0, ""
}

// cells is a table row's cells, trimmed, without the outer pipes.
func cells(text string) []string {
	t := strings.TrimSpace(text)
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	var out []string
	for c := range strings.SplitSeq(t, "|") {
		out = append(out, strings.TrimSpace(c))
	}
	return out
}

var auditHeader = []string{"Audit", "Merged runs", "Days"}

const auditHeaderWords = "| Audit | Merged runs | Days |"

func parseAudits(sec *settingsSection, s *Settings) (int, string) {
	c := saying(sec.body)
	start := slices.IndexFunc(c, func(l line) bool { return strings.HasPrefix(strings.TrimSpace(l.text), "|") })
	if start < 0 {
		return first(sec), "there is no table with the header " + auditHeaderWords
	}
	head := c[start]
	if h := cells(head.text); !slices.EqualFunc(h, auditHeader, strings.EqualFold) {
		return head.n, "the table's header isn't " + auditHeaderWords
	}
	if start+1 >= len(c) || len(cells(c[start+1].text)) != 3 || slices.ContainsFunc(cells(c[start+1].text), func(x string) bool { return !separatorRE.MatchString(x) }) {
		return head.n, "the table has no line of dashes under its header"
	}
	out := map[string]Cadence{}
	for _, l := range c[start+2:] {
		if !strings.HasPrefix(strings.TrimSpace(l.text), "|") {
			break
		}
		row := cells(l.text)
		if len(row) != 3 {
			return l.n, "a row has " + strconv.Itoa(len(row)) + " cells, not 3"
		}
		kind := strings.ToLower(unticked(row[0]))
		if !slices.Contains(packKinds, kind) {
			return l.n, quoted(row[0]) + " isn't an audit kind; use " + and(packKinds)
		}
		if _, dup := out[kind]; dup {
			return l.n, kind + " has two rows"
		}
		var cad Cadence
		for i, col := range []*int{&cad.Runs, &cad.Days} {
			v := unticked(row[i+1])
			n, err := strconv.Atoi(v)
			if err != nil || !digitsRE.MatchString(v) || n > 1000 {
				return l.n, kind + "'s " + auditHeader[i+1] + " is " + quoted(v) + "; use a whole number from 0 to 1000"
			}
			*col = n
		}
		out[kind] = cad
	}
	for _, k := range packKinds {
		if _, ok := out[k]; !ok {
			return head.n, "there is no row for " + k
		}
	}
	s.Audits = out
	return 0, ""
}
