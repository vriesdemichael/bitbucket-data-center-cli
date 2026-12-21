// Package deprecation is the one list of things on their way out.
//
// Three consumers read it: the command that warns a user at runtime, the CI
// step that reminds the project on next, and the promotion check that reports
// what is still outstanding when a major is about to ship. Sharing the list is
// the point -- a warning that says one thing while a gate believes another is
// worse than neither.
package deprecation

import (
	"fmt"
	"io"
	"time"

	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
)

// dateLayout is how DeprecatedOn is written, and how the warning prints the
// end of the window.
const dateLayout = "2006-01-02"

// windowMonths is how long a deprecated form keeps working after the release
// that first warned about it.
//
// The window is counted in time rather than in majors because releases come
// often: two majors can ship in one day, and a promise of "one major" would
// then give a script no time at all to change.
const windowMonths = 3

// Entry is one deprecated surface.
//
// When it may go is derived rather than declared: the window starts on
// DeprecatedOn and lasts windowMonths, and the first major release after it
// removes the form. There is no second date to get wrong or to quietly extend.
type Entry struct {
	// Name is what the reader recognises: a command path, a flag, a field.
	Name string

	// DeprecatedIn is the release the warning first shipped in, as vMAJOR.MINOR.PATCH.
	DeprecatedIn string

	// DeprecatedOn is the day the release that first warned shipped, as
	// YYYY-MM-DD. The window a user gets to change starts here.
	//
	// A new entry gets the day it merges into next: next ships within a week,
	// and the reports that decide whether an entry is due count from the
	// DeprecatedIn tag instead whenever that tag is later and they can see it,
	// so the user still gets the whole window.
	DeprecatedOn string

	// Reason says why, in one sentence, because a warning that only says
	// "deprecated" leaves the reader to guess whether it still works.
	Reason string

	// Advice names what to do instead. Not every deprecation has a successor,
	// so this is prose rather than a replacement identifier.
	Advice string

	// RemovedIn is the major release that removed the form, as
	// vMAJOR.MINOR.PATCH, and empty while it is only deprecated.
	//
	// An entry with RemovedIn set is a tombstone. The command keeps the flag,
	// hidden, so that passing it fails with a validation error that names
	// what to do instead, for good. Without it the flag would become an
	// unknown flag, and a script or an agent that learned the old form would
	// get no hint of the new one. A tombstone does not warn, is never
	// outstanding, and fails whatever BB_FAIL_ON_DEPRECATION says.
	RemovedIn string
}

// Entries is the registry.
var Entries = []Entry{
	// v6.0.0 made bb ai mcp serve read-only unless --allow-writes is passed,
	// and left whether a call runs to the MCP client (ADR-103), which took
	// away what --yolo and --safe-only chose between.
	{
		Name:         "bb ai mcp serve --yolo",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "every tool is exposed without it",
		Advice:       "Pass --allow-writes for a server that may write; your MCP client decides which calls run.",
	},
	{
		Name:         "bb ai mcp tools --safe-only",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "it listed every tool",
		Advice:       "Remove it: the listing is of a read-only server unless --allow-writes is passed.",
	},
	// Bitbucket works out a matcher's display name from the matcher and
	// ignores the one it is sent.
	{
		Name:         "bb branch restriction create --matcher-display",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "Bitbucket ignores the display name it is sent",
		Advice:       "Remove it: Bitbucket names the matcher from --matcher-type and --matcher-id.",
	},
	{
		Name:         "bb branch restriction update --matcher-display",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "Bitbucket ignores the display name it is sent",
		Advice:       "Remove it: Bitbucket names the matcher from --matcher-type and --matcher-id.",
	},
	{
		Name:         "bb project branch-restriction create --matcher-display",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "Bitbucket ignores the display name it is sent",
		Advice:       "Remove it: Bitbucket names the matcher from --matcher-type and --matcher-id.",
	},
	{
		Name:         "bb project branch-restriction update --matcher-display",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "Bitbucket ignores the display name it is sent",
		Advice:       "Remove it: Bitbucket names the matcher from --matcher-type and --matcher-id.",
	},
	// --include-unique never changed what bb printed.
	{
		Name:         "bb build status stats --include-unique",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "it never changed the counts",
		Advice:       "Remove it: the counts are the same without it.",
	},
	{
		Name:         "bb build status get --include-unique",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "it never changed the builds listed",
		Advice:       "Remove it: the builds listed are the same without it.",
	},
	{
		Name:         "bb build status set --include-unique",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "it never changed what was reported",
		Advice:       "Remove it: the build status reported is the same without it.",
	},
	// They bounded the checks the dry-run preview looked through, and it
	// looks through all of them (#728).
	{
		Name:         "bb build required delete --limit",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "the preview looks through every check",
		Advice:       "Remove it: the preview looks through every required build check.",
	},
	{
		Name:         "bb build required delete --all",
		DeprecatedIn: "v5.0.0",
		DeprecatedOn: "2026-10-02",
		RemovedIn:    "v6.0.0",
		Reason:       "the preview looks through every check",
		Advice:       "Remove it: the preview looks through every required build check.",
	},
	// bb ai mcp serve offers only the tools that read unless --allow-writes is
	// passed, so --read-only says what the server does anyway.
	{
		Name:         "bb ai mcp serve --read-only",
		DeprecatedIn: "v6.0.0",
		DeprecatedOn: "2026-10-22",
		Reason:       "the server offers only the tools that read unless --allow-writes is passed",
		Advice:       "Remove it.",
	},
	{
		Name:         "bb ai mcp tools --read-only",
		DeprecatedIn: "v6.0.0",
		DeprecatedOn: "2026-10-22",
		Reason:       "it lists the tools a read-only server exposes unless --allow-writes is passed",
		Advice:       "Remove it.",
	},
	// get_pull_request named its pull request id while every other pull
	// request tool said pr_id (#768). It still takes id, which warns nobody: the
	// tool's schema describes it as the former name.
	{
		Name:         "bb ai mcp serve tool get_pull_request argument id",
		DeprecatedIn: "v6.0.0",
		DeprecatedOn: "2026-10-22",
		Reason:       "pr_id names the pull request, as it does on every pull request tool",
		Advice:       "Send pr_id.",
	},
}

// FailOnDeprecationVariable is the environment variable that turns a warning
// into a failure. The deprecation package does not read it; the command does,
// and passes the answer to CheckFlags.
const FailOnDeprecationVariable = "BB_FAIL_ON_DEPRECATION"

// CheckFlags handles each of a command's deprecated and removed flags that the
// invocation passed.
//
// A removed flag fails, always, with a validation error that names what
// replaced it. A deprecated flag writes its registered warning, one line each,
// or, with failOnDeprecation, fails the same way instead. A failure comes
// before any warning, so a run that fails does not also tell the person to
// change something else first.
//
// It returns an error so a command cannot call it and carry on regardless: the
// command returns what this returns before it does anything else.
//
// command is the command as a person types it, bb included, and passed reports
// whether a flag was given: a Cobra command's Flags().Changed. The warnings go
// to the command's stderr, so a --json document on stdout is unchanged
// (ADR-084), and they are read from the registry, so they say what the reports
// listing outstanding deprecations say. A flag with no entry is skipped: the
// registry is what makes a flag deprecated or removed, not the call that
// mentions it.
func CheckFlags(stderr io.Writer, failOnDeprecation bool, passed func(flag string) bool, command string, flags ...string) error {
	var deprecated []Entry
	for _, flag := range flags {
		if !passed(flag) {
			continue
		}
		entry, ok := Named(command + " --" + flag)
		if !ok {
			continue
		}
		if entry.Removed() {
			return apperrors.New(apperrors.KindValidation, entry.Removal(), nil)
		}
		deprecated = append(deprecated, entry)
	}

	if failOnDeprecation && len(deprecated) > 0 {
		return apperrors.New(apperrors.KindValidation, deprecated[0].Failure(), nil)
	}
	for _, entry := range deprecated {
		fmt.Fprintln(stderr, entry.Warning())
	}

	return nil
}

// Named returns the registered entry called name.
//
// A command that warns about a form it still accepts reads the entry from
// here, so the warning and the reports that list outstanding deprecations
// cannot disagree about it.
func Named(name string) (Entry, bool) {
	for _, entry := range Entries {
		if entry.Name == name {
			return entry, true
		}
	}

	return Entry{}, false
}

// WarnedSince is DeprecatedOn as a date.
func (entry Entry) WarnedSince() (time.Time, error) {
	day, err := time.Parse(dateLayout, entry.DeprecatedOn)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: DeprecatedOn %q is not YYYY-MM-DD", entry.Name, entry.DeprecatedOn)
	}

	return day, nil
}

// WindowEnd is the day the window that started on warnedSince closes. A major
// release that ships after that day may remove the form, which is the day
// the warning names.
func WindowEnd(warnedSince time.Time) time.Time {
	return warnedSince.AddDate(0, windowMonths, 0)
}

// WindowEnd is the day this entry's window closes, counted from DeprecatedOn.
func (entry Entry) WindowEnd() (time.Time, error) {
	since, err := entry.WarnedSince()
	if err != nil {
		return time.Time{}, err
	}

	return WindowEnd(since), nil
}

// Warning is the line a user sees, and the line the reports repeat.
//
// It names a date rather than a release, because which major comes first
// after the window is not known when the warning is written.
func (entry Entry) Warning() string {
	return "warning: " + entry.message()
}

// Failure is what a command says when BB_FAIL_ON_DEPRECATION turns the
// warning into a failure: the same content, and why it failed rather than
// warned, so the person knows what to change and what to unset.
func (entry Entry) Failure() string {
	return entry.message() + " It failed because " + FailOnDeprecationVariable + " is set."
}

// Removed reports whether the entry is a tombstone: the form is gone, and
// passing it fails.
func (entry Entry) Removed() bool {
	return entry.RemovedIn != ""
}

// Removal is what a command says when a removed form is passed: when it went,
// and what to do instead.
func (entry Entry) Removal() string {
	return fmt.Sprintf("%s was removed in %s. %s", entry.Name, entry.RemovedIn, entry.Advice)
}

// message is the warning without its "warning: " prefix.
func (entry Entry) message() string {
	text := fmt.Sprintf("%s is deprecated: %s. %s", entry.Name, entry.Reason, entry.Advice)

	windowEnd, err := entry.WindowEnd()
	if err != nil {
		// Still worth printing: it reaches a person's terminal, not a parser,
		// and a guessed date would be a promise nobody made.
		return text
	}

	return fmt.Sprintf("%s It keeps working until the first major release after %s.", text, windowEnd.Format(dateLayout))
}

// Outstanding returns the entries that the pending release may remove.
//
// An entry is due when a major release is pending and the day it would ship,
// shipsOn, is after the end of the entry's window. warnedSince says
// where an entry's window starts; nil means its DeprecatedOn. Both are passed
// in rather than read here, so the answer does not depend on the clock or the
// repository of whoever asks.
//
// A tombstone is never outstanding: it is already removed.
func Outstanding(majorPending bool, shipsOn time.Time, warnedSince func(Entry) (time.Time, error)) ([]Entry, error) {
	return OutstandingIn(Entries, majorPending, shipsOn, warnedSince)
}

// OutstandingIn is the same question asked of an arbitrary list, so a test can
// pose it without swapping the registry out from under a parallel reader.
func OutstandingIn(entries []Entry, majorPending bool, shipsOn time.Time, warnedSince func(Entry) (time.Time, error)) ([]Entry, error) {
	if warnedSince == nil {
		warnedSince = Entry.WarnedSince
	}

	var due []Entry
	for _, entry := range entries {
		if entry.Removed() {
			// Already gone: nothing is left to remove.
			continue
		}
		// Read every entry even when no major is pending: a date nobody can
		// parse is a mistake to report now, not on the day a major ships.
		since, err := warnedSince(entry)
		if err != nil {
			return nil, err
		}
		if majorPending && shipsOn.After(WindowEnd(since)) {
			due = append(due, entry)
		}
	}

	return due, nil
}
