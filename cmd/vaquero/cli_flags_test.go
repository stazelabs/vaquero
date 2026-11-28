package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"net"
	"slices"
	"strings"
	"testing"
)

// VAQ-197: an unknown flag is named, on every command, before any network
// call or server start.
func TestUnknownFlagNamed(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 64)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- struct{}{}
			c.Close()
		}
	}()
	t.Setenv("VAQUERO_SERVER", "http://"+ln.Addr().String())
	t.Setenv("VQ_DATA_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// A noun that needs a verb first gets one. docs takes no flags, so it
	// has nothing to name.
	verbs := map[string]string{
		"ticket": "show", "attachment": "new", "import": "linear", "project": "show",
		"status": "new", "tag": "edit", "milestone": "new", "decision": "show", "plan": "show",
		"ref": "new", "comment": "new", "token": "new", "server": "new", "backup": "list",
		"session": "doing",
	}
	for name := range cliCommands {
		if name == "docs" {
			continue
		}
		args := []string{name}
		if v := verbs[name]; v != "" {
			args = append(args, v)
		}
		args = append(args, "--bogus")
		var out, errb bytes.Buffer
		code := run(args, &out, &errb)
		if code != 2 || !strings.HasPrefix(errb.String(), "Unknown flag --bogus.") {
			t.Errorf("%v: code %d, stderr %q, want exit 2 and \"Unknown flag --bogus.\"", args, code, errb.String())
		}
	}
	select {
	case <-accepted:
		t.Error("a command dialled the server before refusing the flag")
	default:
	}
}

// VAQ-197: each refusal of the flag package is worded with --, the flag
// found by the message's known prefix (a value holding ": -" can't move
// it), and -h or --help gives no hint, only the usage.
func TestFlagHint(t *testing.T) {
	newFS := func() *flag.FlagSet {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(new(bytes.Buffer))
		fs.Bool("json", false, "")
		fs.Int("version", 0, "")
		return fs
	}
	hint := strings.ToUpper(dashHint[:1]) + dashHint[1:]
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--bogus"}, "Unknown flag --bogus. " + hint},
		{[]string{"--version"}, "Flag needs an argument: --version. " + hint},
		{[]string{"--version=a: -b"}, `Invalid value "a: -b" for flag --version: parse error. ` + hint},
		{[]string{"--json=maybe"}, `Invalid boolean value "maybe" for --json: parse error. ` + hint},
		{[]string{"-h"}, ""},
		{[]string{"--help"}, ""},
	}
	for _, c := range cases {
		err := newFS().Parse(c.args)
		if err == nil {
			t.Fatalf("%v: parsed", c.args)
		}
		if got := flagHint(err); got != c.want {
			t.Errorf("%v:\n got %q\nwant %q", c.args, got, c.want)
		}
	}

	// Through a command: --help prints the usage alone, exit 2 as before.
	for _, h := range []string{"-h", "--help"} {
		var out, errb bytes.Buffer
		code := run([]string{"ticket", "show", h}, &out, &errb)
		if code != 2 || !strings.HasPrefix(errb.String(), "usage: ") || strings.Contains(errb.String(), "help requested") {
			t.Errorf("ticket show %s: exit %d, stderr %q", h, code, errb.String())
		}
	}
}

func TestValuedFlags(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.String("s", "", "")
	fs.Int("n", 0, "")
	fs.Bool("b", false, "")
	got := valuedFlags(fs)
	slices.Sort(got)
	if !slices.Equal(got, []string{"n", "s"}) {
		t.Errorf("valuedFlags = %v", got)
	}
}

// VAQ-198: every valued flag of every verb may come before the verb.
func TestValuedFlagsBeforeVerb(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("VQ_DATA_DIR", t.TempDir())
	for _, tc := range []struct {
		noun, verb, want string
		flags            func(c *cmd)
	}{
		{"ticket", "link", "vaquero ticket link TICKET", func(c *cmd) { ticketFlags(c) }},
		{"ticket", "unlink", "vaquero ticket unlink TICKET", func(c *cmd) { ticketFlags(c) }},
		{"attachment", "list", "vaquero attachment list TICKET", attachmentFlags},
		{"attachment", "delete", "vaquero attachment delete ID", attachmentFlags},
		{"import", "linear", "vaquero import linear FILE.csv", func(c *cmd) { importFlags(c) }},
	} {
		c := newCmd(&bytes.Buffer{}, &bytes.Buffer{}, "")
		tc.flags(c)
		valued := valuedFlags(c.fs)
		if len(valued) == 0 {
			t.Fatalf("%s: no valued flags found", tc.noun)
		}
		for _, f := range valued {
			var out, errb bytes.Buffer
			code := run([]string{tc.noun, "--" + f, "x", tc.verb}, &out, &errb)
			if code != 2 || !strings.Contains(errb.String(), tc.want) {
				t.Errorf("%s --%s x %s: code %d, stderr %q, want usage %q", tc.noun, f, tc.verb, code, errb.String(), tc.want)
			}
		}
	}
}

// VAQ-215: DEL and C1 leave as escapes; everything else is untouched.
func TestEmitEscapesOnlyC1AndDEL(t *testing.T) {
	in := []byte("{\"a\":\"a\x7fb\u009bé—\"}")
	got := escapeControls(in)
	if bytes.Contains(got, []byte{0x7f}) || bytes.Contains(got, []byte("\u009b")) {
		t.Fatalf("raw control left: %q", got)
	}
	for _, want := range []string{`\u007f`, `\u009b`, "é", "—"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("%q missing from %q", want, got)
		}
	}
	var a, b map[string]string
	if err := json.Unmarshal(in, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(got, &b); err != nil {
		t.Fatal(err)
	}
	if a["a"] != b["a"] {
		t.Errorf("decoded %q != %q", b["a"], a["a"])
	}
}
