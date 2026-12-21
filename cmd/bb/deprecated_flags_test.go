package main

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/cli"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/deprecation"
)

// deprecatedFlagRuns is, for each deprecated flag, an invocation that passes
// it. The rest of each is what the command's own example passes.
var deprecatedFlagRuns = map[string][]string{
	"bb ai mcp tools --read-only": {"ai", "mcp", "tools", "--read-only"},
}

// deprecatedFlagsThatAreNotRunHere serve until stopped, so the package that
// owns them runs them to the point where they would start.
var deprecatedFlagsThatAreNotRunHere = map[string]bool{
	"bb ai mcp serve --read-only": true,
}

// TestEveryDeprecatedFlagIsStillTakenAndSaysSo holds each flag the registry
// deprecates to what ADR-084 promises for it: the command still takes it, it
// is out of the help, and passing it prints the registered warning on stderr
// and leaves the document on stdout alone.
//
// The registry is only a list. What makes a deprecation real is the flag still
// being there, which a deletion would end without a test noticing, and the
// warning being printed, which takes a call in the command that nothing else
// requires.
func TestEveryDeprecatedFlagIsStillTakenAndSaysSo(t *testing.T) {
	sealEnvironment(t)

	checked := 0
	for _, entry := range deprecation.Entries {
		path, flag, isFlag := strings.Cut(entry.Name, " --")
		if !isFlag || strings.Contains(flag, " ") {
			// A deprecated output field: "bb update --json field staged".
			continue
		}
		if entry.Removed() {
			// A removed flag fails rather than warns; its own test is below.
			continue
		}
		checked++

		target, _, err := cli.NewRootCommand().Find(strings.Fields(path)[1:])
		if err != nil || target.CommandPath() != path {
			t.Errorf("%s: the registry deprecates a flag of a command bb does not have", entry.Name)
			continue
		}

		declared := target.Flag(flag)
		if declared == nil {
			t.Errorf("%s: the flag is gone, and it has to be taken until the first major release after %s", entry.Name, windowEnd(t, entry))
			continue
		}
		if !declared.Hidden {
			t.Errorf("%s: the flag is still in the help", entry.Name)
		}
		if !strings.HasPrefix(declared.Usage, "Deprecated") {
			t.Errorf("%s: the flag's description is %q, want it to say the flag is deprecated", entry.Name, declared.Usage)
		}

		invocation, run := deprecatedFlagRuns[entry.Name]
		if !run {
			if !deprecatedFlagsThatAreNotRunHere[entry.Name] {
				t.Errorf("%s: no invocation here passes it, so nothing shows that it warns", entry.Name)
			}
			continue
		}
		if !contains(invocation, "--"+flag) {
			t.Errorf("%s: its invocation does not pass --%s", entry.Name, flag)
			continue
		}

		t.Run(entry.Name, func(t *testing.T) {
			t.Parallel()

			with, stderr := runForDeprecation(invocation)
			if !strings.Contains(stderr, entry.Warning()) {
				t.Errorf("stderr does not carry the registered warning %q:\n%s", entry.Warning(), stderr)
			}
			if strings.Contains(with, "deprecated") {
				t.Errorf("the warning is on stdout, where a script reads the result:\n%s", with)
			}

			if !json.Valid([]byte(with)) {
				t.Fatalf("stdout is not one JSON document:\n%s", with)
			}
			if strings.Contains(with, `"kind": "validation"`) {
				t.Errorf("bb refuses the invocation, so the flag no longer works:\n%s", with)
			}

			// Without the flag the command says nothing about it.
			_, quiet := runForDeprecation(without(invocation, "--"+flag))
			if strings.Contains(quiet, "deprecated") {
				t.Errorf("the warning is printed without the flag:\n%s", quiet)
			}
		})
	}

	// Every flag this file runs or leaves to its package is one checked: fewer
	// means the registry's names no longer read as flags, or one here outlived
	// its entry.
	if want := len(deprecatedFlagRuns) + len(deprecatedFlagsThatAreNotRunHere); checked != want {
		t.Fatalf("checked %d deprecated flags, and this file names %d", checked, want)
	}
}

// runForDeprecation runs bb under --dry-run and returns what it wrote to each
// stream.
func runForDeprecation(invocation []string) (string, string) {
	args := append(append([]string{}, invocation...), "--dry-run", "--json", "--no-input")

	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	root := cli.NewRootCommandWithOverrides(configuredForDryRun)
	root.SetArgs(args)
	root.SetErr(stderr)
	executeRootCommand(root, args, stdout, stderr)

	return stdout.String(), stderr.String()
}

// without returns the invocation with the flag, and the value after it when it
// has one, taken out.
func without(invocation []string, flag string) []string {
	position := indexOf(invocation, flag)
	kept := append([]string{}, invocation[:position]...)

	rest := invocation[position+1:]
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		rest = rest[1:]
	}

	return append(kept, rest...)
}

func windowEnd(t *testing.T, entry deprecation.Entry) string {
	t.Helper()

	end, err := entry.WindowEnd()
	if err != nil {
		t.Fatalf("%s: %v", entry.Name, err)
	}

	return end.Format("2006-01-02")
}

// TestEveryRemovedFlagFailsNamingWhatToDoInstead holds each tombstone in the
// registry to what ADR-084 promises once a form is removed: the command still
// recognises the flag, keeps it out of the help, and fails with a validation
// error, exit code 2, that names what to do instead, before doing anything
// else. It never falls back to being an unknown flag, which would give a
// script or an agent that learned the old form no hint of the new one.
//
// Every tombstone is run, with nothing listed here: the invocation is the
// command's own first example, with the flag added. Most of those commands
// need a Bitbucket server to succeed, so without the flag the test asks only
// that the run does not fail over the flag, and that one which does succeed
// prints something.
func TestEveryRemovedFlagFailsNamingWhatToDoInstead(t *testing.T) {
	t.Parallel()

	checked := 0
	for _, entry := range deprecation.Entries {
		if !entry.Removed() {
			continue
		}
		path, flag, isFlag := strings.Cut(entry.Name, " --")
		if !isFlag || strings.Contains(flag, " ") {
			t.Errorf("%s: a tombstone is for a flag, and this does not name one", entry.Name)
			continue
		}
		checked++

		target, _, err := cli.NewRootCommand().Find(strings.Fields(path)[1:])
		if err != nil || target.CommandPath() != path {
			t.Errorf("%s: the registry removes a flag of a command bb does not have", entry.Name)
			continue
		}
		declared := target.Flag(flag)
		if declared == nil {
			t.Errorf("%s: the flag is gone, so passing it is an unknown flag with no hint", entry.Name)
			continue
		}
		if !declared.Hidden {
			t.Errorf("%s: the flag is still in the help", entry.Name)
		}

		invocation := firstExampleOf(target.Example, strings.Fields(path)[1:])
		if invocation == nil {
			t.Errorf("%s: the command has no example to run it from", entry.Name)
			continue
		}
		passed := "--" + flag
		if declared.Value.Type() != "bool" {
			// What a script of the old form passed: a value of the flag's type.
			passed += "=" + map[string]string{"int": "50", "string": "release branches"}[declared.Value.Type()]
		}

		t.Run(entry.Name, func(t *testing.T) {
			t.Parallel()

			code, stdout, stderr := runBB(t, nil, invocation...)
			if strings.Contains(stderr, entry.Removal()) || strings.Contains(stdout, entry.Removal()) {
				t.Fatalf("%v fails over --%s without passing it:\n%s", invocation, flag, stderr)
			}
			if code == 0 && stdout == "" {
				t.Errorf("%v succeeded and printed nothing", invocation)
			}

			// BB_FAIL_ON_DEPRECATION changes nothing for a removed flag: it
			// fails the same way either way.
			withFlag := append(append([]string{}, invocation...), passed)
			for _, extra := range [][]string{nil, {"BB_FAIL_ON_DEPRECATION=1"}} {
				code, stdout, stderr := runBB(t, extra, withFlag...)
				if code != 2 {
					t.Fatalf("%v with %v exited %d, want 2\nstdout:\n%s\nstderr:\n%s", withFlag, extra, code, stdout, stderr)
				}
				if !strings.Contains(stderr, entry.Removal()) {
					t.Errorf("stderr does not carry %q:\n%s", entry.Removal(), stderr)
				}
				if stdout != "" || strings.Contains(stderr, "warning: ") {
					t.Errorf("it did more than fail\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
				}
			}
		})
	}

	if checked == 0 {
		t.Fatal("the registry has no tombstones, so nothing here ran")
	}
}

// firstExampleOf is the first invocation in a command's examples that runs
// the command itself, path being its words after bb.
func firstExampleOf(examples string, path []string) []string {
	for _, invocation := range invocationsOf(examples, os.TempDir()) {
		if len(invocation) >= len(path) && slices.Equal(invocation[:len(path)], path) {
			return invocation
		}
	}

	return nil
}
