// Package deprecatedflags is how a command treats the flags it still declares
// only because they are deprecated or removed.
package deprecatedflags

import (
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/config"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/deprecation"
)

// Check fails for a removed flag the invocation passed, naming what to do
// instead, and warns on stderr for each deprecated one, or fails for it when
// BB_FAIL_ON_DEPRECATION is set (deprecation.CheckFlags).
//
// A command calls it first in RunE and returns what it returns, before it
// loads configuration or reaches a server, so a run that fails here does
// nothing else.
//
// command is the command as a person types it, bb included, as the registry
// names it. It is passed rather than read from the command, because a command
// built on its own in a test has no bb above it. cmd/bb checks every name in
// the registry against the real command tree.
func Check(cmd *cobra.Command, command string, flags ...string) error {
	return deprecation.CheckFlags(cmd.ErrOrStderr(), config.FailOnDeprecation(), cmd.Flags().Changed, command, flags...)
}

// CheckRemoved fails when the invocation passed a flag the registry marks as
// removed from this command, naming what to do instead (ADR-084).
//
// The root command calls it for every command, before anything else that can
// fail or ask: a removed flag is invalid input, and invalid input fails first
// (ADR-073), so bb build required delete does not ask for --yes before saying
// that --limit is gone. Because it reads the registry, removing a flag in a
// major is setting RemovedIn on its entry and keeping the flag declared,
// hidden, on the command.
func CheckRemoved(cmd *cobra.Command) error {
	command := cmd.CommandPath()

	var removed []string
	for _, entry := range deprecation.Entries {
		flag, ok := strings.CutPrefix(entry.Name, command+" --")
		if ok && entry.Removed() && !strings.Contains(flag, " ") {
			removed = append(removed, flag)
		}
	}

	// Only removed flags are passed, so nothing is warned about here; the
	// deprecated ones are the command's own Check.
	return deprecation.CheckFlags(io.Discard, false, cmd.Flags().Changed, command, removed...)
}
