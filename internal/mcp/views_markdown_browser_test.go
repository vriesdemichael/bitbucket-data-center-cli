//go:build views

package mcp

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/mcp/viewhost"
)

// A collapsible section and links to headings, which Bitbucket renders in a
// file but not in a pull request. The live test
// TestLiveMarkupKeepsHTMLAsTextAndGivesHeadingsNoAnchor checks that Bitbucket
// still draws this Markdown so.
const detailsAndHeadingLinks = "# Setup\n\n" +
	"## Setup\n\n" +
	"Jump to [Setup](#setup) or [the second](#setup-1).\n\n" +
	"<details>\n<summary>Test output</summary>\n\n" +
	"The full **log**.\n" +
	"</details>\n\n" +
	"<details><summary>Inline *summary*</summary>Text</details>\n"

// A pull request's description draws each block of HTML as a paragraph of its
// own, written out on one line with no Markdown read inside it, and the
// Markdown between two blocks as Markdown. It gives its headings no anchor and
// draws a link to a heading as text that opens nothing. Bitbucket's pull
// request page draws all of this the same way.
func TestDescriptionsDrawDetailsAndHeadingLinksAsBitbucketDoes(t *testing.T) {
	pr := fixturePullRequest()
	pr.Description = detailsAndHeadingLinks
	card := viewPullRequest{PullRequest: pr, URL: "https://bitbucket.example.com/projects/PAY/repos/ledger/pull-requests/42/overview"}
	ctx := browser(t, []viewhost.Frame{{Title: "markdown", Mode: "fullscreen", Fullscreen: true,
		Arguments: map[string]any{"kind": "pull_request"}, Result: fixtureResult(t, viewPayload{Kind: showKindPullRequest, PullRequest: &card})}})

	var drawn struct {
		Sections   int      `json:"sections"`
		Paragraphs []string `json:"paragraphs"`
		Lines      []int    `json:"lines"`
		Strong     []string `json:"strong"`
		Em         int      `json:"em"`
		Headings   []string `json:"headings"`
		Anchored   int      `json:"anchored"`
		Links      int      `json:"links"`
		Inert      []string `json:"inert"`
	}
	inFrame(t, ctx, 0, `const m = d.querySelector(".details-main .markdown");
		const lines = (p) => {
			const range = d.createRange();
			range.selectNodeContents(p);
			return new Set([...range.getClientRects()].map((r) => Math.round(r.top))).size;
		};
		return {
			sections: m.querySelectorAll("details, summary").length,
			paragraphs: [...m.querySelectorAll("p")].map((p) => p.textContent),
			lines: [...m.querySelectorAll("p")].map(lines),
			strong: [...m.querySelectorAll("strong")].map((e) => e.textContent),
			em: m.querySelectorAll("em").length,
			headings: [...m.querySelectorAll(".md-h")].map((h) => h.tagName + ":" + h.textContent),
			anchored: m.querySelectorAll("[id], [name]").length,
			links: m.querySelectorAll("button.md-link, a").length,
			inert: [...m.querySelectorAll(".md-link-text")].map((e) => e.textContent),
		};`, &drawn)

	if drawn.Sections != 0 {
		t.Errorf("the description drew %d details or summary elements, want the tags as text", drawn.Sections)
	}
	wantParagraphs := []string{
		"Jump to Setup or the second.",
		"<details>\n<summary>Test output</summary>",
		"The full log.",
		"</details>",
		"<details><summary>Inline *summary*</summary>Text</details>",
	}
	if !slices.Equal(drawn.Paragraphs, wantParagraphs) {
		t.Errorf("the paragraphs are %q, want %q", drawn.Paragraphs, wantParagraphs)
	}
	if !slices.Equal(drawn.Lines, []int{1, 1, 1, 1, 1}) {
		t.Errorf("the paragraphs take %v lines, want each on one line, as Bitbucket runs the lines of a block of HTML on", drawn.Lines)
	}
	if !slices.Equal(drawn.Strong, []string{"log"}) || drawn.Em != 0 {
		t.Errorf("the strong text is %q with %d emphasised, want the Markdown between the tags drawn (log) and none read inside a tag's line", drawn.Strong, drawn.Em)
	}
	if !slices.Equal(drawn.Headings, []string{"H3:Setup", "H4:Setup"}) || drawn.Anchored != 0 {
		t.Errorf("the headings are %q with %d anchors, want two headings and no anchor", drawn.Headings, drawn.Anchored)
	}
	if drawn.Links != 0 || !slices.Equal(drawn.Inert, []string{"Setup", "the second"}) {
		t.Errorf("the links to headings are %d links and %q as text, want both as text", drawn.Links, drawn.Inert)
	}

	inFrame(t, ctx, 0, `[...d.querySelectorAll(".md-link-text")].forEach((e) => e.click()); return null;`, nil)
	if err := chromedp.Do(ctx, chromedp.Sleep(200*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if opened := hostMessages(t, ctx, 0, "ui/open-link"); len(opened) != 0 {
		t.Errorf("a link to a heading asked the host to open %v", opened)
	}
	var text string
	inFrame(t, ctx, 0, `return d.querySelector(".details-main .markdown").textContent;`, &text)
	if strings.Contains(text, "#setup") {
		t.Errorf("the description shows where a link to a heading leads:\n%s", text)
	}
}
