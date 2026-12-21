package main

import (
	"time"

	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/deprecation"
	"testing"

	cc "github.com/vriesdemichael/bitbucket-data-center-cli/tools/conventionalcommits"
)

// Only a breaking change moves the major, so only a breaking change makes a
// deprecation due. A branch accumulating fixes leaves everything alone.
func TestPendingMajorMovesOnlyForBreakingChanges(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		subjects []string
		want     int
	}{
		{name: "no commits", subjects: nil, want: 4},
		{name: "fixes only", subjects: []string{"fix: a", "fix: b"}, want: 4},
		{name: "a feature", subjects: []string{"feat: a"}, want: 4},
		{name: "a breaking change", subjects: []string{"fix: a", "feat!: b"}, want: 5},
		{name: "docs and chores", subjects: []string{"docs: a", "chore: b"}, want: 4},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			commits := make([]cc.Commit, 0, len(testCase.subjects))
			for _, subject := range testCase.subjects {
				commits = append(commits, cc.Classify("0000000", subject, ""))
			}

			got, err := pendingMajorOf("v4.3.1", commits)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("pending major %d, want %d", got, testCase.want)
			}
		})
	}
}

func date(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		t.Fatalf("test date %q: %v", value, err)
	}

	return parsed
}

// An entry deprecated on 2026-10-22 has warned for three months on
// 2027-01-22. Only a pending major removes it, and only after that day, as
// the warning says.
func TestDueAfterThreeMonthsWhenAMajorIsPending(t *testing.T) {
	t.Parallel()

	entries := []deprecation.Entry{{Name: "bb x --old", DeprecatedIn: "v6.0.0", DeprecatedOn: "2026-10-22"}}
	noTag := func(string) (time.Time, bool) { return time.Time{}, false }

	testCases := []struct {
		name         string
		majorPending bool
		today        string
		due          bool
	}{
		{name: "before the window ends", majorPending: true, today: "2027-01-21", due: false},
		{name: "the day it ends", majorPending: true, today: "2027-01-22", due: false},
		{name: "the day after it ends", majorPending: true, today: "2027-01-23", due: true},
		{name: "after it ends", majorPending: true, today: "2027-04-01", due: true},
		{name: "after it ends, no major pending", majorPending: false, today: "2027-04-01", due: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got, err := due(entries, testCase.majorPending, date(t, testCase.today), noTag)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if (len(got) == 1) != testCase.due {
				t.Fatalf("due %v, want %v", got, testCase.due)
			}
		})
	}
}

// An entry is dated the day it merged into next; the release that first
// warned about it can ship later. The window counts from that release's tag
// when it is the later of the two, and from DeprecatedOn when it is earlier.
func TestDueCountsFromTheLaterOfTheDateAndTheTag(t *testing.T) {
	t.Parallel()

	entries := []deprecation.Entry{{Name: "bb x --old", DeprecatedIn: "v6.0.0", DeprecatedOn: "2026-10-22"}}
	taggedOn := func(day string) func(string) (time.Time, bool) {
		return func(tag string) (time.Time, bool) {
			if tag != "v6.0.0" {
				t.Errorf("asked for the date of %s, want v6.0.0", tag)
			}
			return date(t, day), true
		}
	}

	later, err := due(entries, true, date(t, "2027-01-30"), taggedOn("2026-11-05"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(later) != 0 {
		t.Fatalf("tagged 2026-11-05, the window runs to 2027-02-05, and the entry was due on 2027-01-30: %v", later)
	}
	if onTime, _ := due(entries, true, date(t, "2027-02-06"), taggedOn("2026-11-05")); len(onTime) != 1 {
		t.Fatalf("tagged 2026-11-05, the entry was not due on 2027-02-06: %v", onTime)
	}

	earlier, err := due(entries, true, date(t, "2027-01-23"), taggedOn("2026-10-01"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(earlier) != 1 {
		t.Fatalf("a tag before DeprecatedOn moved the window back or forward: %v", earlier)
	}
}

// The registry as it stands: every entry is due for a major shipping on
// any day after 2027-01-22, and none on or before it.
func TestTheRegistryIsDueForAMajorAfterItsWindow(t *testing.T) {
	t.Parallel()

	noTag := func(string) (time.Time, bool) { return time.Time{}, false }
	for _, entry := range deprecation.Entries {
		if entry.Removed() {
			continue
		}
		windowEnd, err := entry.WindowEnd()
		if err != nil {
			t.Fatalf("%s: %v", entry.Name, err)
		}
		on, _ := due([]deprecation.Entry{entry}, true, windowEnd, noTag)
		after, _ := due([]deprecation.Entry{entry}, true, windowEnd.AddDate(0, 0, 1), noTag)
		if len(on) != 0 || len(after) != 1 {
			t.Errorf("%s: due the day its window ends: %v; due the day after: %v", entry.Name, len(on) == 1, len(after) == 1)
		}
	}
}
