package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/deprecation"
)

// runBB runs this test binary as bb, in a process of its own, so the exit code
// is the one main returns and a variable set for one run reaches no other
// test. The environment is this process's, which TestMain sealed, plus extra:
// a later value for the same name wins.
func runBB(t *testing.T, extra []string, args ...string) (int, string, string) {
	t.Helper()

	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}

	// A bound, so a command that waits for input it never gets fails the test
	// rather than hanging it.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, executable, args...)
	command.Dir = t.TempDir()
	command.Env = append(append(os.Environ(), actAsBB+"=1"), extra...)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr

	err = command.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("run bb %s: %v", strings.Join(args, " "), err)
	}

	return command.ProcessState.ExitCode(), stdout.String(), stderr.String()
}

// BB_FAIL_ON_DEPRECATION turns the warning for a deprecated flag into a
// validation failure before the command does anything; without it the
// command runs and warns. Both runs are checked, so the failure cannot pass
// because the command failed for some other reason.
func TestFailOnDeprecationTurnsTheWarningIntoAFailure(t *testing.T) {
	t.Parallel()

	entry, ok := deprecation.Named("bb ai mcp tools --read-only")
	if !ok {
		t.Fatal("bb ai mcp tools --read-only is not in the registry")
	}
	const aToolThatReads = "get_pull_request"

	t.Run("without it, the listing and a warning", func(t *testing.T) {
		t.Parallel()

		code, stdout, stderr := runBB(t, nil, "ai", "mcp", "tools", "--read-only")
		if code != 0 {
			t.Fatalf("exited %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		if !strings.Contains(stdout, aToolThatReads) {
			t.Errorf("stdout does not list %s:\n%s", aToolThatReads, stdout)
		}
		if !strings.Contains(stderr, entry.Warning()) {
			t.Errorf("stderr does not carry the warning %q:\n%s", entry.Warning(), stderr)
		}
	})

	for _, value := range []string{"1", "true"} {
		t.Run("set to "+value, func(t *testing.T) {
			t.Parallel()

			code, stdout, stderr := runBB(t, []string{"BB_FAIL_ON_DEPRECATION=" + value}, "ai", "mcp", "tools", "--read-only")
			if code != 2 {
				t.Fatalf("exited %d, want 2\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			if !strings.Contains(stderr, entry.Failure()) {
				t.Errorf("stderr does not carry %q:\n%s", entry.Failure(), stderr)
			}
			if strings.Contains(stdout+stderr, aToolThatReads) || strings.Contains(stderr, "warning: ") {
				t.Errorf("it listed tools or warned as well\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
			}
		})
	}

	t.Run("set, with --json", func(t *testing.T) {
		t.Parallel()

		code, stdout, stderr := runBB(t, []string{"BB_FAIL_ON_DEPRECATION=1"}, "ai", "mcp", "tools", "--read-only", "--json")
		if code != 2 {
			t.Fatalf("exited %d, want 2\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
		}
		var envelope struct {
			Data  any `json:"data"`
			Error *struct {
				Kind    string `json:"kind"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
			t.Fatalf("stdout is not one JSON document: %v\n%s", err, stdout)
		}
		if envelope.Error == nil || envelope.Error.Kind != "validation" || !strings.Contains(envelope.Error.Message, entry.Failure()) {
			t.Fatalf("the envelope does not report the validation failure:\n%s", stdout)
		}
		if envelope.Data != nil {
			t.Errorf("the envelope carries data:\n%s", stdout)
		}
	})
}
