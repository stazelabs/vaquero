package templates

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// themeBlocks reads input.css's @theme block (the light tokens) and the
// dark-mode override block, each as token name → value.
func themeBlocks(t *testing.T) (light, dark map[string]string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "static", "css", "input.css"))
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	block := func(start string) string {
		i := strings.Index(css, start)
		if i < 0 {
			t.Fatalf("input.css has no %q", start)
		}
		depth, open := 0, strings.Index(css[i:], "{")+i
		for j := open; j < len(css); j++ {
			switch css[j] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					return css[open+1 : j]
				}
			}
		}
		t.Fatalf("%q isn't closed", start)
		return ""
	}
	decl := regexp.MustCompile(`(--[a-z0-9-]+)\s*:\s*([^;]+);`)
	read := func(s string) map[string]string {
		m := map[string]string{}
		for _, d := range decl.FindAllStringSubmatch(s, -1) {
			m[d[1]] = strings.TrimSpace(d[2])
		}
		return m
	}
	return read(block("@theme {")), read(block("@media (prefers-color-scheme: dark) {"))
}

type oklch struct{ L, C, H float64 }

var oklchValue = regexp.MustCompile(`^oklch\(\s*([0-9.]+)\s+([0-9.]+)\s+([0-9.]+)\s*\)$`)

func parseOKLCH(t *testing.T, name, v string) oklch {
	t.Helper()
	m := oklchValue.FindStringSubmatch(v)
	if m == nil {
		t.Fatalf("%s = %q, want oklch(L C H)", name, v)
	}
	f := func(s string) float64 { x, _ := strconv.ParseFloat(s, 64); return x }
	return oklch{f(m[1]), f(m[2]), f(m[3])}
}

// luminance is the WCAG relative luminance of an oklch colour, through
// OKLab to linear sRGB (clamped to the gamut).
func (c oklch) luminance() float64 {
	h := c.H * math.Pi / 180
	a, b := c.C*math.Cos(h), c.C*math.Sin(h)
	l := math.Pow(c.L+0.3963377774*a+0.2158037573*b, 3)
	m := math.Pow(c.L-0.1055613458*a-0.0638541728*b, 3)
	s := math.Pow(c.L-0.0894841775*a-1.2914855480*b, 3)
	clamp := func(x float64) float64 { return math.Max(0, math.Min(1, x)) }
	r := clamp(4.0767416621*l - 3.3077115913*m + 0.2309699292*s)
	g := clamp(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s)
	bl := clamp(-0.0041960863*l - 0.7034186147*m + 1.7076147010*s)
	return 0.2126*r + 0.7152*g + 0.0722*bl
}

func contrast(x, y oklch) float64 {
	a, b := x.luminance()+0.05, y.luminance()+0.05
	return math.Max(a, b) / math.Min(a, b)
}

func TestContrastHelper(t *testing.T) {
	white, black := oklch{1, 0, 0}, oklch{0, 0, 0}
	if c := contrast(white, black); math.Abs(c-21) > 0.05 {
		t.Fatalf("white on black is %.2f:1, want 21:1", c)
	}
}

// VAQ-171: the type, height and radius scale is a set of tokens, so no
// template sets a size ad hoc; the palette is near-neutral and readable.
func TestThemeTokens(t *testing.T) {
	light, dark := themeBlocks(t)
	for name, want := range map[string]string{
		"--text-xs": "12px", "--text-xs--line-height": "16px",
		"--text-sm": "13px", "--text-sm--line-height": "18px",
		"--text-base": "15px", "--text-base--line-height": "22px",
		"--text-lg": "18px", "--text-lg--line-height": "24px",
		"--spacing-row": "28px", "--spacing-nav": "26px",
		"--spacing-chip": "24px", "--spacing-bar": "38px",
		"--radius-sm": "4px", "--radius-md": "6px",
	} {
		if got := light[name]; got != want {
			t.Errorf("@theme %s = %q, want %q", name, got, want)
		}
	}
	for scheme, tokens := range map[string]map[string]string{"light": light, "dark": dark} {
		col := func(n string) oklch { return parseOKLCH(t, scheme+" "+n, tokens["--color-"+n]) }
		for _, n := range []string{"paper", "paper-alt", "line"} {
			if c := col(n); c.C > 0.006 {
				t.Errorf("%s %s has chroma %v, want at most 0.006", scheme, n, c.C)
			}
		}
		for _, p := range [][2]string{{"muted", "paper"}, {"muted", "paper-alt"}, {"ink", "paper-alt"}, {"ink", "paper"}, {"ok", "paper"}, {"ok", "paper-alt"}} {
			if r := contrast(col(p[0]), col(p[1])); r < 4.5 {
				t.Errorf("%s %s on %s is %.2f:1, want at least 4.5:1", scheme, p[0], p[1], r)
			}
		}
	}
}

// adhocSize matches a pixel size written in a class: the old 10 to 13 px
// and wall mode's 20s and 60s, which are the text-wall and text-wall-num
// tokens (X-R11).
var adhocSize = regexp.MustCompile(`text-\[(1[013]|2[0-9]|6[0-9])px\]`)

// No custom property is declared twice in input.css's @theme block.
func TestThemeDeclaresEachPropertyOnce(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "static", "css", "input.css"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	start := strings.Index(src, "@theme {")
	if start < 0 {
		t.Fatal("no @theme block")
	}
	end := strings.Index(src[start:], "\n}")
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*(--[a-z0-9-]+):`).FindAllStringSubmatch(src[start:start+end], -1) {
		if seen[m[1]] {
			t.Errorf("%s is declared twice in @theme", m[1])
		}
		seen[m[1]] = true
	}
}

func TestNoAdHocSizesCatches(t *testing.T) {
	for _, bad := range []string{"text-[64px]", "text-[22px]", "text-[10px]"} {
		if !adhocSize.MatchString(bad) {
			t.Errorf("%s not caught", bad)
		}
	}
	for _, ok := range []string{"text-wall-num", "text-wall", "text-[8px]"} {
		if adhocSize.MatchString(ok) {
			t.Errorf("%s caught", ok)
		}
	}
}

func TestNoAdHocSizes(t *testing.T) {
	files, _ := filepath.Glob("*.templ")
	goFiles, _ := filepath.Glob("*.go")
	files = append(files, goFiles...)
	adhoc := adhocSize
	for _, f := range files {
		if strings.HasSuffix(f, "_templ.go") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range adhoc.FindAllString(string(b), -1) {
			t.Errorf("%s uses %s; use the text-xs, text-sm, text-base or text-lg tokens", f, m)
		}
	}
}

// insetMark is the one shadow class the templates may use: the sidebar's
// current-place mark, a 2 px accent bar, which is no elevation.
const insetMark = "data-current:shadow-[inset_2px_0_0_var(--color-accent)]"

// forbiddenLook returns the tokens in src that break the tight look
// (VAQ-218, T2-R10): any shadow, a radius over rounded-md, a size over
// text-lg. The one stated exception is wall mode's text-wall, text-wall-num
// and h-wall-row (X-R11, X-R17), which this function doesn't list because
// TestWallTokensOnlyInWall confines them to wall mode. Tokens are separated by white space or a quote; a variant prefix
// (md:, max-md:, hover:) is ignored.
func forbiddenLook(src string) []string {
	var bad []string
	for _, tok := range strings.FieldsFunc(src, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '"' || r == '\'' || r == '`'
	}) {
		if tok == insetMark {
			continue
		}
		base := tok[strings.LastIndex(tok, ":")+1:]
		base = strings.TrimPrefix(base, "!")
		switch {
		case base == "shadow", strings.HasPrefix(base, "shadow-"),
			base == "drop-shadow", strings.HasPrefix(base, "drop-shadow-"):
			bad = append(bad, tok)
		case base == "rounded-lg", base == "rounded-xl", base == "rounded-2xl", base == "rounded-3xl",
			base == "text-xl", base == "text-2xl", base == "text-3xl", base == "text-4xl":
			bad = append(bad, tok)
		}
	}
	return bad
}

// wallTokens are wall mode's sizes (X-R11, X-R17): the one stated exception
// to "no text over text-lg". They belong to Live's wall variant alone.
var wallTokens = []string{"text-wall-num", "text-wall", "h-wall-row"}

// wallTokenUses returns "decl: token" for each wall token used inside a
// declaration (a line starting templ, func, const or var) whose name does
// not start with wall or Wall. Tokens before any declaration count too.
func wallTokenUses(src string) []string {
	var bad []string
	decl := ""
	for _, line := range strings.Split(src, "\n") {
		for _, kw := range []string{"templ ", "func ", "const ", "var "} {
			if strings.HasPrefix(line, kw) {
				name := strings.TrimPrefix(line, kw)
				if kw == "func " && strings.HasPrefix(name, "(") { // a method: skip the receiver
					if i := strings.Index(name, ") "); i >= 0 {
						name = name[i+2:]
					}
				}
				decl = name
				if i := strings.IndexAny(decl, "( ="); i >= 0 {
					decl = decl[:i]
				}
			}
		}
		if strings.HasPrefix(decl, "wall") || strings.HasPrefix(decl, "Wall") ||
			strings.HasPrefix(strings.TrimSpace(line), "//") {
			continue
		}
		for _, tok := range strings.FieldsFunc(line, func(r rune) bool {
			return r == ' ' || r == '\t' || r == '"' || r == '\'' || r == '`'
		}) {
			base := tok[strings.LastIndex(tok, ":")+1:]
			for _, w := range wallTokens {
				if base == w {
					bad = append(bad, decl+": "+tok)
				}
			}
		}
	}
	return bad
}

func TestWallTokensOnlyInWall(t *testing.T) {
	files, _ := filepath.Glob("*.templ")
	goFiles, _ := filepath.Glob("*.go")
	files = append(files, goFiles...)
	files = append(files, filepath.Join("..", "static", "js", "app.js"))
	for _, f := range files {
		if strings.HasSuffix(f, "_templ.go") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range wallTokenUses(string(b)) {
			t.Errorf("%s uses a wall token outside wall mode (%s); the wall tokens are the one exception to no text over text-lg and belong to wallSection, the wall* helpers and WallShell", f, u)
		}
	}
}

func TestWallTokensOnlyInWallCatches(t *testing.T) {
	bad := "templ other() {\n\t<p class=\"md:text-wall h-wall-row\">x</p>\n}\n"
	if got := wallTokenUses(bad); len(got) != 2 {
		t.Errorf("caught %v", got)
	}
	ok := "templ wallCount() {\n\t<p class=\"text-wall-num\">x</p>\n}\nconst wallHeading = \"text-wall\"\nfunc wallRow() string { return \"h-wall-row\" }\ntempl WallShell(t string) {\n\t<body class=\"text-wall\">\n}\n"
	if got := wallTokenUses(ok); len(got) != 0 {
		t.Errorf("wrongly caught %v", got)
	}
	if got := wallTokenUses("templ x() {\n<p class=\"text-wallpaper\">\n}\n"); len(got) != 0 {
		t.Errorf("prefix caught %v", got)
	}
}

func TestNoShadowsOrBigRadii(t *testing.T) {
	files, _ := filepath.Glob("*.templ")
	goFiles, _ := filepath.Glob("*.go")
	files = append(files, goFiles...)
	files = append(files, filepath.Join("..", "static", "js", "app.js"))
	for _, f := range files {
		if strings.HasSuffix(f, "_templ.go") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, tok := range forbiddenLook(string(b)) {
			t.Errorf("%s uses %s; the look has no shadows, no radius over rounded-md and no text over text-lg (wall mode's tokens excepted, TestWallTokensOnlyInWall)", f, tok)
		}
	}
}

func TestNoShadowsOrBigRadiiCatches(t *testing.T) {
	for _, tok := range []string{"shadow", "shadow-lg", "shadow-md", "drop-shadow-lg", "rounded-lg", "rounded-xl", "rounded-2xl", "rounded-3xl",
		"text-xl", "text-2xl", "text-3xl", "text-4xl", "md:shadow-lg", "max-md:shadow-lg", "hover:rounded-lg", "max-md:data-open:shadow"} {
		if got := forbiddenLook(`class="p-1 ` + tok + ` m-1"`); len(got) != 1 {
			t.Errorf("%s: caught %v", tok, got)
		}
	}
	for _, ok := range []string{insetMark, "rounded-md", "rounded-sm", "rounded", "text-lg", "text-base",
		"// a name that is shadowed by another", "shadowed", "text-xs"} {
		if got := forbiddenLook(`class="` + ok + `"`); len(got) != 0 {
			t.Errorf("%q wrongly caught: %v", ok, got)
		}
	}
}
