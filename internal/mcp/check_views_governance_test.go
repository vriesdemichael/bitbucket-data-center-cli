package mcp

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Every tile of the client check is a thing a person notices a view lose, so each
// has a row in ADR-106's table of fallbacks: a tile with no recorded fallback says
// "not here" of something the views never planned for.
func TestEveryTileOfTheClientCheckHasARecordedFallback(t *testing.T) {
	t.Parallel()

	record, err := os.ReadFile("../../docs/site/adr/106-a-view-does-less-where-its-client-does-less-and-each-loss-has-a-fallback.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	for _, match := range regexp.MustCompile(`(?m)^\| \*\*([^*]+)\*\*`).FindAllStringSubmatch(string(record), -1) {
		rows[strings.ToLower(match[1])] = true
	}
	if len(rows) == 0 {
		t.Fatal("ADR-106 has no table of fallbacks, so this test proves nothing")
	}

	script := mustReadViewAsset("check.js")
	start := strings.Index(script, "const TILES = {")
	end := strings.Index(script[start:], "\n};")
	if start < 0 || end < 0 {
		t.Fatal("check.js has lost its TILES")
	}
	names := regexp.MustCompile(`\n    name: "([^"]+)",`).FindAllStringSubmatch(script[start:start+end], -1)
	if len(names) == 0 {
		t.Fatal("no tile names were found, so this test proves nothing")
	}
	for _, name := range names {
		if !rows[strings.ToLower(name[1])] {
			t.Errorf("the %q tile has no row in ADR-106's table of fallbacks", name[1])
		}
	}
}
