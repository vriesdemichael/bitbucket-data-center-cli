package gateparity

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

const (
	skillPath           = "skills/bb/SKILL.md"
	pluginSkillCopyPath = "plugins/bb/skills/bb/SKILL.md"
)

// TestPluginCarriesTheSameSkill holds the Claude Code plugin's copy of the
// skill to skills/bb/SKILL.md. The plugin needs a copy, because Claude Code
// installs a plugin from its own folder, and that folder cannot reach
// skills/bb. npx and the binary distribute the original, so without this test
// the plugin could hand an agent a different skill than the other two do.
// task docs:generate writes the copy; this catches a commit that skipped it.
func TestPluginCarriesTheSameSkill(t *testing.T) {
	t.Parallel()

	root := repositoryRoot(t)
	original, err := os.ReadFile(filepath.Join(root, skillPath))
	if err != nil {
		t.Fatalf("read %s: %v", skillPath, err)
	}
	pluginCopy, err := os.ReadFile(filepath.Join(root, pluginSkillCopyPath))
	if err != nil {
		t.Fatalf("read %s: %v", pluginSkillCopyPath, err)
	}
	if !bytes.Equal(pluginCopy, original) {
		t.Fatalf("%s differs from %s; run task docs:generate, which copies it", pluginSkillCopyPath, skillPath)
	}
}
