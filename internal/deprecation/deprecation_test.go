package deprecation

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
)

func day(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.Parse(dateLayout, value)
	if err != nil {
		t.Fatalf("test date %q: %v", value, err)
	}

	return parsed
}

// The window is three calendar months, so it ends on the same day of the
// month, and a month without that day rolls over the way time.AddDate does.
func TestTheWindowIsThreeCalendarMonths(t *testing.T) {
	t.Parallel()

	testCases := []struct{ since, end string }{
		{since: "2026-10-22", end: "2027-01-22"},
		{since: "2026-12-31", end: "2027-03-31"},
		{since: "2026-11-30", end: "2027-03-02"},
	}
	for _, testCase := range testCases {
		entry := Entry{Name: "x", DeprecatedOn: testCase.since}
		got, err := entry.WindowEnd()
		if err != nil {
			t.Fatalf("%s: %v", testCase.since, err)
		}
		if got.Format(dateLayout) != testCase.end {
			t.Errorf("deprecated on %s: window ends %s, want %s", testCase.since, got.Format(dateLayout), testCase.end)
		}
	}
}

func TestOutstandingIsDueFromTheEndOfTheWindowWhenAMajorIsPending(t *testing.T) {
	t.Parallel()

	registry := []Entry{{Name: "x", DeprecatedOn: "2026-10-22"}}

	testCases := []struct {
		name         string
		majorPending bool
		shipsOn      string
		due          bool
	}{
		{name: "a day before the window ends", majorPending: true, shipsOn: "2027-01-21", due: false},
		{name: "the day the window ends", majorPending: true, shipsOn: "2027-01-22", due: false},
		{name: "the day after the window ends", majorPending: true, shipsOn: "2027-01-23", due: true},
		{name: "after the window", majorPending: true, shipsOn: "2027-06-01", due: true},
		{name: "after the window, and no major pending", majorPending: false, shipsOn: "2027-06-01", due: false},
	}
	for _, testCase := range testCases {
		due, err := OutstandingIn(registry, testCase.majorPending, day(t, testCase.shipsOn), nil)
		if err != nil {
			t.Fatalf("%s: %v", testCase.name, err)
		}
		if got := len(due) == 1; got != testCase.due {
			t.Errorf("%s: due %v, want %v", testCase.name, got, testCase.due)
		}
	}
}

// The caller decides where a window starts, which is how the reports count
// from a release tag that shipped after the entry's date.
func TestOutstandingCountsFromTheStartTheCallerGives(t *testing.T) {
	t.Parallel()

	registry := []Entry{{Name: "x", DeprecatedOn: "2026-10-22"}}
	tagged := func(Entry) (time.Time, error) { return day(t, "2026-11-05"), nil }

	due, err := OutstandingIn(registry, true, day(t, "2027-01-30"), tagged)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(due) != 0 {
		t.Fatalf("the window counted from 2026-11-05 runs to 2027-02-05, and the entry was due on 2027-01-30: %+v", due)
	}
}

var releaseVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

func TestEveryRegisteredEntryIsWellFormed(t *testing.T) {
	t.Parallel()

	for _, entry := range Entries {
		if entry.Name == "" || entry.Reason == "" || entry.Advice == "" {
			t.Fatalf("entry %+v is missing a field a reader needs", entry)
		}
		if !releaseVersion.MatchString(entry.DeprecatedIn) {
			t.Fatalf("entry %q: DeprecatedIn %q is not vMAJOR.MINOR.PATCH", entry.Name, entry.DeprecatedIn)
		}
		if _, err := entry.WindowEnd(); err != nil {
			t.Fatalf("entry %q: %v", entry.Name, err)
		}
		if entry.Removed() && (!releaseVersion.MatchString(entry.RemovedIn) || !strings.HasSuffix(entry.RemovedIn, ".0.0")) {
			t.Fatalf("entry %q: RemovedIn %q is not a major release, vMAJOR.0.0", entry.Name, entry.RemovedIn)
		}
	}
}

// Outstanding is the wrapper the tools call; this is the one place it reads the
// real registry.
func TestOutstandingReadsTheRegistry(t *testing.T) {
	t.Parallel()

	for _, entry := range Entries {
		if entry.Removed() {
			continue
		}
		windowEnd, err := entry.WindowEnd()
		if err != nil {
			t.Fatalf("entry %q: %v", entry.Name, err)
		}

		dayAfter := windowEnd.AddDate(0, 0, 1)
		due, err := Outstanding(true, dayAfter, nil)
		if err != nil {
			t.Fatalf("entry %q: %v", entry.Name, err)
		}
		if !slices.ContainsFunc(due, func(due Entry) bool { return due.Name == entry.Name }) {
			t.Fatalf("%q is due on %s but Outstanding did not list it", entry.Name, dayAfter.Format(dateLayout))
		}
	}
}

// A malformed date must be loud. The alternative -- guessing one -- would put
// a removal deadline on a date nobody chose. Outstanding reports it even when
// no major is pending, so it surfaces long before it matters.
func TestAMalformedDeprecatedOnIsRejectedRatherThanGuessed(t *testing.T) {
	t.Parallel()

	for _, date := range []string{"", "2026-1-22", "22-10-2026", "2026-02-30", "someday"} {
		entry := Entry{Name: "broken", DeprecatedOn: date}
		if _, err := entry.WindowEnd(); err == nil {
			t.Fatalf("DeprecatedOn %q was accepted", date)
		}

		_, err := OutstandingIn([]Entry{entry}, false, day(t, "2027-01-01"), nil)
		if err == nil || !strings.Contains(err.Error(), "broken") {
			t.Fatalf("DeprecatedOn %q: Outstanding returned %v, want an error naming the entry", date, err)
		}
	}
}

func TestTheWarningSaysWhatWhyWhatInsteadAndUntilWhen(t *testing.T) {
	t.Parallel()

	entry, ok := Named("bb ai mcp serve --read-only")
	if !ok {
		t.Fatal("bb ai mcp serve --read-only is not in the registry")
	}
	want := "warning: bb ai mcp serve --read-only is deprecated: the server offers only the tools that read unless --allow-writes is passed. Remove it. It keeps working until the first major release after 2027-01-22."
	if entry.Warning() != want {
		t.Fatalf("warning is\n%q\nwant\n%q", entry.Warning(), want)
	}
}

// Warning still has to say something useful when the date is unusable -- it
// is printed on a user's terminal, not parsed.
func TestWarningFallsBackWhenTheDateIsUnusable(t *testing.T) {
	t.Parallel()

	broken := Entry{Name: "bb x", DeprecatedOn: "someday", Reason: "r", Advice: "Use bb y."}
	if got, want := broken.Warning(), "warning: bb x is deprecated: r. Use bb y."; got != want {
		t.Fatalf("fallback warning is %q, want %q", got, want)
	}
}

// A flag is deprecated by its entry in the registry. CheckFlags warns for the
// ones an invocation passed, and only for those.
func TestCheckFlagsWarnsForEachDeprecatedFlagThatWasPassed(t *testing.T) {
	t.Parallel()

	passed := func(given ...string) func(string) bool {
		return func(flag string) bool { return slices.Contains(given, flag) }
	}
	readOnly, _ := Named("bb ai mcp serve --read-only")

	testCases := []struct {
		name   string
		passed func(string) bool
		flags  []string
		want   []string
	}{
		{name: "none passed", passed: passed(), flags: []string{"read-only", "host"}},
		{name: "one passed", passed: passed("read-only"), flags: []string{"read-only", "host"}, want: []string{readOnly.Warning()}},
		{name: "both passed, one in the registry", passed: passed("read-only", "host"), flags: []string{"read-only", "host"}, want: []string{readOnly.Warning()}},
		{name: "passed, and not in the registry", passed: passed("host"), flags: []string{"host"}},
	}

	for _, testCase := range testCases {
		stderr := &strings.Builder{}
		if err := CheckFlags(stderr, false, testCase.passed, "bb ai mcp serve", testCase.flags...); err != nil {
			t.Fatalf("%s: %v", testCase.name, err)
		}

		want := ""
		for _, line := range testCase.want {
			want += line + "\n"
		}
		if stderr.String() != want {
			t.Errorf("%s: wrote %q, want %q", testCase.name, stderr.String(), want)
		}
	}
}

// With BB_FAIL_ON_DEPRECATION the flag fails as a validation error carrying the
// warning's content, and nothing is written: the command stops there.
func TestCheckFlagsFailsInsteadWhenAskedTo(t *testing.T) {
	t.Parallel()

	readOnly, _ := Named("bb ai mcp serve --read-only")
	passed := func(flag string) bool { return flag == "read-only" }

	stderr := &strings.Builder{}
	err := CheckFlags(stderr, true, passed, "bb ai mcp serve", "read-only", "host")
	if err == nil {
		t.Fatal("a deprecated flag passed with failOnDeprecation did not fail")
	}
	if kind := apperrors.KindOf(err); kind != apperrors.KindValidation {
		t.Fatalf("failed as %q, want validation", kind)
	}
	want := strings.TrimPrefix(readOnly.Warning(), "warning: ") + " It failed because BB_FAIL_ON_DEPRECATION is set."
	if apperrors.MessageOf(err) != want {
		t.Fatalf("message is\n%q\nwant\n%q", apperrors.MessageOf(err), want)
	}
	if stderr.Len() != 0 {
		t.Fatalf("it also warned: %q", stderr.String())
	}

	// A flag that is not deprecated, or not passed, still fails nothing.
	if err := CheckFlags(stderr, true, passed, "bb ai mcp serve", "host"); err != nil {
		t.Fatalf("a flag with no entry failed: %v", err)
	}
	if err := CheckFlags(stderr, true, func(string) bool { return false }, "bb ai mcp serve", "read-only"); err != nil {
		t.Fatalf("a deprecated flag that was not passed failed: %v", err)
	}
}

// A removed flag fails whatever BB_FAIL_ON_DEPRECATION says, names what to do
// instead, and fails before any deprecated flag passed with it warns.
func TestCheckFlagsFailsForARemovedFlag(t *testing.T) {
	t.Parallel()

	yolo, _ := Named("bb ai mcp serve --yolo")
	if !yolo.Removed() {
		t.Fatalf("bb ai mcp serve --yolo is not a tombstone: %+v", yolo)
	}
	want := "bb ai mcp serve --yolo was removed in v6.0.0. Pass --allow-writes for a server that may write; your MCP client decides which calls run."
	if yolo.Removal() != want {
		t.Fatalf("removal is\n%q\nwant\n%q", yolo.Removal(), want)
	}

	passed := func(flag string) bool { return flag == "yolo" || flag == "read-only" }
	for _, failOnDeprecation := range []bool{false, true} {
		stderr := &strings.Builder{}
		err := CheckFlags(stderr, failOnDeprecation, passed, "bb ai mcp serve", "read-only", "yolo")
		if apperrors.KindOf(err) != apperrors.KindValidation || apperrors.MessageOf(err) != want {
			t.Fatalf("failOnDeprecation %v: returned %v, want the validation error %q", failOnDeprecation, err, want)
		}
		if stderr.Len() != 0 {
			t.Fatalf("failOnDeprecation %v: it warned as well: %q", failOnDeprecation, stderr.String())
		}
	}
}

// A tombstone is already removed, so no report lists it as due.
func TestOutstandingSkipsTombstones(t *testing.T) {
	t.Parallel()

	registry := []Entry{
		{Name: "gone", DeprecatedOn: "2026-01-01", RemovedIn: "v6.0.0"},
		{Name: "going", DeprecatedOn: "2026-01-01"},
	}
	due, err := OutstandingIn(registry, true, day(t, "2027-01-01"), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(due) != 1 || due[0].Name != "going" {
		t.Fatalf("due %+v, want only the entry that is not removed", due)
	}
}
