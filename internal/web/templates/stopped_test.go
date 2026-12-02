package templates

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stazelabs/vaquero/internal/board"
	"github.com/stazelabs/vaquero/internal/db/gen"
)

// Review of run AH: the question count and the list are two reads, so a
// question answered between them leaves the list short; the panel still
// renders, with the count.
func TestStoppedPanelShortQuestionList(t *testing.T) {
	st := board.Stopped{Project: gen.Project{Key: "TOY"}, At: time.Now(), Idle: true, Questions: 1}
	var b bytes.Buffer
	if err := stoppedPanel(st).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `data-stopped-row="unanswered"`) {
		t.Fatalf("%s", b.String())
	}
}
