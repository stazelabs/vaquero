package readiness_test

import (
	"testing"

	"github.com/stazelabs/vaquero/internal/readiness"
)

func TestFilesUnchecked(t *testing.T) {
	for _, why := range []string{readiness.WhyNoGit, readiness.WhyOldGit, readiness.WhyGitVersion, readiness.WhyNoRepo, readiness.WhyRepoChanged, readiness.WhyUnreadable} {
		if r := (readiness.Readiness{Reasons: []string{readiness.Unchecked(why)}}); !r.FilesUnchecked() {
			t.Errorf("%q: not unchecked", why)
		}
	}
	for _, reason := range []string{readiness.AskForApproval, readiness.Changed("the plan"), readiness.EpicChanged("VAQ-1's parent"), readiness.OnHold} {
		if r := (readiness.Readiness{Reasons: []string{reason}}); r.FilesUnchecked() {
			t.Errorf("%q: unchecked", reason)
		}
	}
	if (readiness.Readiness{}).FilesUnchecked() {
		t.Error("no reason: unchecked")
	}
}
