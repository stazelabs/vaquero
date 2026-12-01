package core_test

import (
	"testing"

	"github.com/stazelabs/vaquero/internal/core"
)

// VAQ-327: a one-line label refuses Unicode format characters (a bidi
// override can reorder the text around it) but keeps the zero-width joiner
// and the variation selectors that emoji use.
func TestLabelsRefuseFormatCharacters(t *testing.T) {
	const msg = "Remove the hidden control characters."
	c, _, f := newFixture(t)
	by, pid := f.Owner.ID, f.Project.ID
	bad := []string{"a\u202eb", "a\u202ab", "a\u2066b", "a\u2069b", "a\u200bb", "a\u200fb", "a\ufeffb"}
	// A joiner, a variation selector and the tag characters of England's flag
	// stay.
	family := "👨\u200d👩\ufe0f 🏴\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f"

	surfaces := map[string]struct {
		field string
		do    func(s string) error
	}{
		"ticket title": {"title", func(s string) error {
			_, err := c.CreateTicket(bg, by, pid, core.TicketInput{Title: s})
			return err
		}},
		"ticket tag": {"tags", func(s string) error {
			_, err := c.CreateTicket(bg, by, pid, core.TicketInput{Title: "t", Tags: []string{s}})
			return err
		}},
		"session worktree": {"worktree", func(s string) error {
			_, err := c.StartSession(bg, by, core.SessionInput{Worktree: "/src/" + s})
			return err
		}},
		"session branch": {"branch", func(s string) error {
			_, err := c.StartSession(bg, by, core.SessionInput{Branch: s})
			return err
		}},
		"session harness": {"harness", func(s string) error {
			_, err := c.StartSession(bg, by, core.SessionInput{Harness: s})
			return err
		}},
		"session doing": {"doing", func(s string) error {
			st, err := c.StartSession(bg, by, core.SessionInput{Harness: "x"})
			if err != nil {
				return err
			}
			_, err = c.TouchSession(bg, by, st.Session.ID, core.SessionState{Doing: &s})
			return err
		}},
		"view name": {"name", func(s string) error {
			_, err := c.CreateView(bg, by, core.ViewInput{Name: s, Query: "x"})
			return err
		}},
		"status name": {"name", func(s string) error {
			_, err := c.CreateStatus(bg, by, pid, s, "todo")
			return err
		}},
		"milestone name": {"name", func(s string) error {
			_, err := c.CreateMilestone(bg, by, pid, core.MilestoneInput{Name: s})
			return err
		}},
		"project name": {"name", func(s string) error {
			_, err := c.CreateProject(bg, by, core.ProjectInput{Key: "ZZZ", Name: s})
			return err
		}},
		"display name": {"display_name", func(s string) error {
			_, err := c.UpdateProfile(bg, by, &s)
			return err
		}},
		"token name": {"name", func(s string) error {
			_, _, err := c.CreateToken(bg, by, by, s)
			return err
		}},
	}
	for name, sf := range surfaces {
		for _, s := range bad {
			want := msg
			if name == "view name" {
				want = "A view's name can't hold control characters or line breaks."
			}
			fieldErr(t, sf.do(s), sf.field, want)
		}
		if err := sf.do(family); err != nil {
			t.Errorf("%s refused emoji joiners: %v", name, err)
		}
	}
	if !core.HasFormat("a\u202eb") || core.HasFormat("🏴\U000e0067\U000e007f") {
		t.Error("HasFormat is core's own rule")
	}
	if core.HasControl("a\u202eb") {
		t.Error("the exported check is about control characters only")
	}
}

// VAQ-327: tag characters pass only inside a flag sequence (a black flag,
// the tags, the cancel tag); elsewhere they are format characters.
func TestTagCharactersOnlyInAFlagSequence(t *testing.T) {
	const flag = "🏴\U000e0067\U000e0062\U000e0065\U000e006e\U000e0067\U000e007f"
	for s, bad := range map[string]bool{
		flag:                               false,
		"England " + flag + " flag":        false,
		flag + flag:                        false,
		"hello\U000e0068\U000e0069":        true, // smuggled text
		"\U000e0067\U000e007f":             true, // no flag
		"🏴\U000e0067\U000e0062":            true, // no terminator
		"🏴\U000e007f":                      true, // no tags
		"\U000e007f":                       true, // a lone cancel tag
		flag + "\U000e0068":                true,
		"🏴\U000e0067\U000e007fx\U000e0067": true,
	} {
		if got := core.HasFormat(s); got != bad {
			t.Errorf("HasFormat(%q) = %v, want %v", s, got, bad)
		}
	}
}
