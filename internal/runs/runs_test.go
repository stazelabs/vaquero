package runs_test

import (
	"testing"

	"github.com/stazelabs/vaquero/internal/runs"
)

// W-R18 and the owner's rule (01M8FNB8BNG8W0C2NXQHEAYZTR): Released, then
// Merged, then In review, then Working; without git a run is never
// Released and Merged only by its recorded merged head.
func TestStateOf(t *testing.T) {
	const head, tagged = "1a2b3c4d5e6f", "v0.1.11"
	git := func(f runs.Facts) runs.Facts { f.GitKnown = true; return f }
	for _, tc := range []struct {
		name string
		f    runs.Facts
		want runs.State
	}{
		{"no tickets", runs.Facts{}, runs.Working},
		{"in progress", runs.Facts{Categories: []string{"in_review", "in_progress"}}, runs.Working},
		{"todo", runs.Facts{Categories: []string{"todo"}}, runs.Working},
		{"every one in review or done", runs.Facts{Categories: []string{"in_review", "done", "cancelled"}}, runs.InReview},
		{"only cancelled ones", runs.Facts{Categories: []string{"cancelled"}}, runs.Working},
		{"an open merge with tickets in progress", runs.Facts{Categories: []string{"in_progress"}, OpenMerge: true}, runs.InReview},
		{"approved, not in main yet", git(runs.Facts{Categories: []string{"in_review"}, ApprovedHead: head, HeadOnBranch: true}), runs.InReview},
		{"approved, git unknown", runs.Facts{Categories: []string{"in_progress"}, ApprovedHead: head}, runs.InReview},
		{"approved head in main", git(runs.Facts{Categories: []string{"in_review"}, ApprovedHead: head, HeadInMain: true}), runs.Merged},
		{"approved, held, in main (W-R28)", git(runs.Facts{Categories: []string{"in_review"}, ApprovedHead: head, ApprovedHeld: true, HeadInMain: true}), runs.InReview},
		{"in main but git unknown", runs.Facts{Categories: []string{"in_review"}, ApprovedHead: head, HeadInMain: true}, runs.InReview},
		{"merged_head without git", runs.Facts{Categories: []string{"done"}, MergedHead: head}, runs.Merged},
		{"merged_head with git", git(runs.Facts{MergedHead: head}), runs.Merged},
		{"released", git(runs.Facts{MergedHead: head, Releases: []runs.ReleaseFact{{Tag: tagged, Head: head, TagExists: true, Contains: true}}}), runs.Released},
		{"a tag before the merge", git(runs.Facts{MergedHead: head, Releases: []runs.ReleaseFact{{Tag: tagged, Head: head, TagExists: true}}}), runs.Merged},
		{"no such tag", git(runs.Facts{MergedHead: head, Releases: []runs.ReleaseFact{{Tag: tagged, Head: head, Contains: true}}}), runs.Merged},
		{"git unknown, never released", runs.Facts{MergedHead: head, Releases: []runs.ReleaseFact{{Tag: tagged, Head: head, TagExists: true, Contains: true}}}, runs.Merged},
		{"one release of two", git(runs.Facts{MergedHead: head, Releases: []runs.ReleaseFact{{Tag: "v1", Head: head}, {Tag: "v2", Head: head, TagExists: true, Contains: true}}}), runs.Released},
	} {
		if got := runs.StateOf(tc.f); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	for s, label := range map[runs.State]string{runs.Working: "Working", runs.InReview: "In review", runs.Merged: "Merged", runs.Released: "Released"} {
		if s.Label() != label {
			t.Errorf("%s labelled %q", s, s.Label())
		}
	}
}
