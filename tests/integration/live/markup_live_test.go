//go:build live

package live_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/testsupport"
)

// markupSource uses the two Markdown features Bitbucket renders in a file but
// not in a pull request: a collapsible section and links to headings.
const markupSource = "# Setup\n\n" +
	"## Setup\n\n" +
	"Jump to [Setup](#setup) or [the second](#setup-1).\n\n" +
	"<details>\n<summary>Test output</summary>\n\n" +
	"The full **log**.\n" +
	"</details>\n\n" +
	"<details><summary>Inline *summary*</summary>Text</details>\n"

// markupHeadingWithID is a heading tag that carries an attribute, which is how
// Bitbucket gives a heading its anchor.
var markupHeadingWithID = regexp.MustCompile(`<h[1-6][^>]`)

// TestLiveMarkupKeepsHTMLAsTextAndGivesHeadingsNoAnchor: Bitbucket draws the
// Markdown of a pull request's description and of a comment with its HTML
// escaped. Each block of HTML, such as <details>, becomes a paragraph of its
// own, as written, and no heading gets an id. A link to a heading therefore
// leads nowhere. bb's views draw this Markdown the same way
// (internal/mcp/views/markdown.js). The settings markup.render.html.escape and
// markup.render.headingid decide this, and a release whose defaults differ
// fails here.
func TestLiveMarkupKeepsHTMLAsTextAndGivesHeadingsNoAnchor(t *testing.T) {
	t.Parallel()

	harness := newLiveHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	seeded, err := harness.seedIsolatedProject(ctx, 1, 1)
	if err != nil {
		t.Fatalf("seed project failed: %v", err)
	}
	repo := seeded.Repos[0]
	branch := testsupport.UniqueName("feature/markup-")
	if err := harness.pushFileOnBranch(seeded.Key, repo.Slug, branch, "markup.txt", "markup\n"); err != nil {
		t.Fatalf("push failed: %v", err)
	}

	pullRequests := fmt.Sprintf("/rest/api/latest/projects/%s/repos/%s/pull-requests", seeded.Key, repo.Slug)
	created, err := harness.liveJSON(ctx, http.MethodPost, pullRequests, map[string]any{
		"title":       "Markup",
		"description": markupSource,
		"fromRef":     map[string]any{"id": "refs/heads/" + branch},
		"toRef":       map[string]any{"id": "refs/heads/master"},
	})
	if err != nil {
		t.Fatalf("create the pull request failed: %v", err)
	}
	pullRequest := fmt.Sprintf("%s/%v", pullRequests, created["id"])
	comment, err := harness.liveJSON(ctx, http.MethodPost, pullRequest+"/comments", map[string]any{"text": markupSource})
	if err != nil {
		t.Fatalf("comment failed: %v", err)
	}

	// Each is read back on its own, as the pull request page reads it.
	read, err := harness.liveJSON(ctx, http.MethodGet, pullRequest+"?markup=true", nil)
	if err != nil {
		t.Fatalf("read the pull request back failed: %v", err)
	}
	// Bitbucket stores a description without its trailing line break.
	if read["description"] != strings.TrimSpace(markupSource) {
		t.Fatalf("Bitbucket stored the description as %q, want %q", read["description"], markupSource)
	}
	readComment, err := harness.liveJSON(ctx, http.MethodGet, fmt.Sprintf("%s/comments/%v?markup=true", pullRequest, comment["id"]), nil)
	if err != nil {
		t.Fatalf("read the comment back failed: %v", err)
	}
	preview, err := previewMarkup(ctx, harness, markupSource)
	if err != nil {
		t.Fatal(err)
	}

	for name, html := range map[string]any{
		"the description":              read["descriptionAsHtml"],
		"the comment":                  readComment["html"],
		"the preview with its default": preview,
	} {
		drawn, _ := html.(string)
		if drawn == "" {
			t.Errorf("Bitbucket drew no HTML for %s", name)
			continue
		}
		// Each block of HTML is a paragraph of its own, as written, and the
		// Markdown between two blocks is Markdown.
		for _, paragraph := range []string{
			"<p>&lt;details&gt;\n&lt;summary&gt;Test output&lt;/summary&gt;</p>",
			"<p>The full <strong>log</strong>.</p>",
			"<p>&lt;/details&gt;</p>",
			"<p>&lt;details&gt;&lt;summary&gt;Inline *summary*&lt;/summary&gt;Text&lt;/details&gt;</p>",
		} {
			if !strings.Contains(drawn, paragraph) {
				t.Errorf("Bitbucket did not draw %s in %s:\n%s", paragraph, name, drawn)
			}
		}
		if strings.Contains(drawn, "<details") || strings.Contains(drawn, "<summary") {
			t.Errorf("Bitbucket drew <details> in %s as an element:\n%s", name, drawn)
		}
		if heading := markupHeadingWithID.FindString(drawn); heading != "" || !strings.Contains(drawn, "<h1>Setup</h1>") || !strings.Contains(drawn, "<h2>Setup</h2>") {
			t.Errorf("Bitbucket gave a heading in %s an attribute (%q), which a link could lead to:\n%s", name, heading, drawn)
		}
		if !strings.Contains(drawn, `href="#setup"`) {
			t.Errorf("Bitbucket drew the link to a heading in %s other than as a link to #setup:\n%s", name, drawn)
		}
	}
}

// previewMarkup is the HTML Bitbucket draws for source with the instance's
// own defaults, which is what it draws a pull request's Markdown with. The
// endpoint takes the Markdown itself as the body, not JSON.
func previewMarkup(ctx context.Context, harness *liveHarness, source string) (string, error) {
	endpoint := strings.TrimRight(harness.config.BitbucketURL, "/") + "/rest/api/latest/markup/preview"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(source))
	if err != nil {
		return "", fmt.Errorf("build the preview request: %w", err)
	}
	request.Header.Set("Content-Type", "text/plain")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-Atlassian-Token", "no-check")
	if harness.config.BitbucketToken != "" {
		request.Header.Set("Authorization", "Bearer "+harness.config.BitbucketToken)
	} else {
		request.SetBasicAuth(harness.config.BitbucketUsername, harness.config.BitbucketPassword)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("preview the Markdown failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("preview the Markdown returned status %d: %s", response.StatusCode, body)
	}
	var rendered struct {
		HTML string `json:"html"`
	}
	if err := json.Unmarshal(body, &rendered); err != nil {
		return "", fmt.Errorf("decode the preview: %w (body %s)", err, body)
	}
	return rendered.HTML, nil
}
