// Command deprecation-check reports deprecations that are due for removal in
// the release the current commits would cut.
//
// It never fails the build. Keeping a deprecated form past its major is a
// decision, not a mistake, and a gate that went red over it would fail every
// unrelated pull request until someone acted -- which is how a team learns to
// ignore a red build. So this warns, twice: as a GitHub
// annotation on next, where it is seen often, and in release:promote:check,
// which is the last place a person looks before pushing next onto main.
//
// The pending major is read the same way the release itself reads it, through
// tools/conventionalcommits, so this cannot disagree with what gets published.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/deprecation"
	cc "github.com/vriesdemichael/bitbucket-data-center-cli/tools/conventionalcommits"
	"github.com/vriesdemichael/bitbucket-data-center-cli/tools/releasetags"
)

var numericPattern = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

func main() {
	annotate := flag.Bool("annotate", false, "Emit GitHub Actions warning annotations instead of plain lines")
	flag.Parse()

	previousTag, _ := git(releasetags.DescribeArgs()...)

	rangeSpec := "HEAD"
	if previousTag != "" {
		rangeSpec = previousTag + "..HEAD"
	}

	raw, err := git(cc.LogArgs(rangeSpec)...)
	if err != nil {
		// No history to read is not a finding. This runs in shallow checkouts
		// and in source trees with no repository at all.
		return
	}

	commits := cc.ParseLog(raw)
	pendingMajor, err := pendingMajorOf(previousTag, commits)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	majorPending := cc.BumpLevel(commits) == cc.BumpMajor

	outstanding, err := due(deprecation.Entries, majorPending, today(), tagDate)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	for _, entry := range outstanding {
		message := fmt.Sprintf(
			"%s was deprecated in %s and has warned for at least three months, so v%d.0.0, the major release these commits would cut, removes it. Remove it, or keep it longer by moving its DeprecatedOn in internal/deprecation to a later day.",
			entry.Name, entry.DeprecatedIn, pendingMajor,
		)
		if *annotate {
			fmt.Printf("::warning title=Deprecation due for removal::%s\n", message)
			continue
		}
		fmt.Printf("  %s\n", message)
	}
}

// due returns the entries the release these commits would cut may remove: a
// major is pending, and today is after the end of the entry's window.
//
// The window starts at the later of the entry's DeprecatedOn and the day its
// DeprecatedIn release was tagged. An entry is dated the day it merged into
// next, and the release that first warns about it ships some days later;
// counting from the tag keeps the promise of three months after that release.
// tagDate reports false for a tag this checkout does not have, as in a shallow
// clone, and DeprecatedOn is the start then.
func due(entries []deprecation.Entry, majorPending bool, today time.Time, tagDate func(tag string) (time.Time, bool)) ([]deprecation.Entry, error) {
	windowStart := func(entry deprecation.Entry) (time.Time, error) {
		since, err := entry.WarnedSince()
		if err != nil {
			return time.Time{}, err
		}
		if tagged, ok := tagDate(entry.DeprecatedIn); ok && tagged.After(since) {
			return tagged, nil
		}

		return since, nil
	}

	return deprecation.OutstandingIn(entries, majorPending, today, windowStart)
}

// today is the current day, as a date at midnight UTC so it compares with the
// dates DeprecatedOn and git's %cs give, which carry no time of day.
func today() time.Time {
	now := time.Now().UTC()

	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// tagDate is the day the release tag's commit was made, when this checkout
// has the tag.
func tagDate(tag string) (time.Time, bool) {
	output, err := git("log", "-1", "--format=%cs", "refs/tags/"+tag)
	if err != nil || output == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse("2006-01-02", output)
	if err != nil {
		return time.Time{}, false
	}

	return parsed, true
}

// pendingMajorOf is the major the accumulated commits would release.
//
// A patch or minor bump leaves the major where it is, so nothing is due; only a
// breaking change moves it, and that is the release a deprecation is written
// against.
func pendingMajorOf(previousTag string, commits []cc.Commit) (int, error) {
	major := 0
	if previousTag != "" {
		match := numericPattern.FindStringSubmatch(previousTag)
		if match == nil {
			return 0, fmt.Errorf("previous tag %q is not vMAJOR.MINOR.PATCH", previousTag)
		}
		major, _ = strconv.Atoi(match[1])
	}

	if cc.BumpLevel(commits) == cc.BumpMajor {
		return major + 1, nil
	}

	return major, nil
}

func git(args ...string) (string, error) {
	output, err := exec.Command("git", args...).Output()

	return strings.TrimSpace(string(output)), err
}
