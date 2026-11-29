package templates

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stazelabs/vaquero/internal/board"
)

// An empty Live says so in each section, and Full history stays.
func TestLiveEmptyStates(t *testing.T) {
	var b bytes.Buffer
	if err := LiveSection(LiveView{FullHistory: "/activity", Live: board.Live{}}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Nothing has happened yet.", "Nobody is working right now.", "Nothing waits on you.", `href="/activity"`, "Full history"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("lacks %q", want)
		}
	}
}
