// Command view-preview renders bb's MCP views from a real Bitbucket, outside
// an MCP client.
//
// It runs bb's MCP server in-process with bb's own configuration, calls the
// show tool as a client that renders views, and writes a page that mounts
// each answer in a stand-in host (internal/mcp/viewhost), light and dark:
//
//	go run ./tools/view-preview -project PAY -repo ledger -id 1 -out views.html
//
// Open the page in a browser. Nothing on it reaches Bitbucket: every view
// draws from the result it was handed.
//
// -screenshots writes a PNG of each frame; with -bare, of each view alone, as
// the docs show them, and -theme draws every frame light or dark:
//
//	go run ./tools/view-preview -project PAY -repo ledger -id 1 -screenshots out -bare -theme dark
//
// -from adds the pull request form for a new pull request from that branch.
// -kinds draws only the kinds it names, and -height draws each fullscreen
// frame that tall, to see a long view whole, and -width draws each frame that
// wide, such as a phone's. The stand-in host passes tool calls, so the views
// offer what they do in a client; a view the person clicks in does nothing here.
// -no-tool-calls draws them as a client that passes none does.
//
// -check draws the client check that check_views shows, light and dark, in
// place of the views, and needs no pull request. -no-tool-calls draws it in a
// client that passes a view no calls to the server, neither tool calls nor
// resource reads. -app names the stand-in host, as the check names the app it
// runs in, and -open opens a tile before the capture, to show its pictures:
//
//	go run ./tools/view-preview -check -no-tool-calls -app "Example App" -open updates -width 632 -screenshots out -bare
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	cdppage "github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/config"
	bbmcp "github.com/vriesdemichael/bitbucket-data-center-cli/internal/mcp"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/mcp/viewhost"
)

func main() {
	project := flag.String("project", "", "project key of the pull request and the list")
	repo := flag.String("repo", "", "repository slug")
	id := flag.String("id", "", "pull request ID for the card and the diff")
	state := flag.String("state", "ALL", "state of the pull requests in the list")
	out := flag.String("out", "views.html", "where to write the page")
	screenshots := flag.String("screenshots", "", "a directory to write a PNG of each frame into, taken with headless Chrome")
	bare := flag.Bool("bare", false, "capture each view alone, without its frame's title and the host's log")
	theme := flag.String("theme", "", "light or dark for every frame; empty draws each in its own")
	from := flag.String("from", "", "a branch to draft a new pull request from, in the pull request form")
	kinds := flag.String("kinds", "", "comma-separated kinds to draw, such as pull_request,diff; empty draws every kind")
	height := flag.Int("height", 0, "how tall to draw each fullscreen frame, in pixels; zero is the stand-in host's default")
	width := flag.Int("width", 0, "how wide to draw each frame, in pixels; zero is the page's grid")
	sameOrigin := flag.Bool("same-origin", false, "let the page reach into its frames, to drive the views from a script")
	noToolCalls := flag.Bool("no-tool-calls", false, "draw the views as a client that passes them no tool calls does")
	check := flag.Bool("check", false, "draw the client check that check_views shows instead of the views; it needs no pull request")
	app := flag.String("app", "", "with -check, the name the stand-in host gives itself, which the check shows; empty is bb-view-host")
	open := flag.String("open", "", "with -check, a tile to open before the capture: drawing, updates, links, fullscreen or chat")
	flag.Parse()

	if *theme != "" && *theme != "light" && *theme != "dark" {
		fmt.Fprintln(os.Stderr, "view-preview: -theme is light or dark")
		os.Exit(2)
	}
	if !*check && (*app != "" || *open != "") {
		fmt.Fprintln(os.Stderr, "view-preview: -app and -open go with -check")
		os.Exit(2)
	}
	var count int
	var err error
	if *check {
		count, err = runCheck(*theme, *app, *width, *noToolCalls, *out)
	} else {
		count, err = run(*project, *repo, *id, *state, *theme, *from, *kinds, *height, *width, *sameOrigin, *noToolCalls, *out)
	}
	if err == nil && *screenshots != "" {
		var steps []chromedp.Action[chromedp.Void]
		if *check {
			steps = checkSteps(count, *open)
		}
		err = capture(*out, *screenshots, count, *bare, steps)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "view-preview:", err)
		os.Exit(1)
	}
}

// capture opens the page in headless Chrome and saves each frame as it is
// drawn, at twice the pixel density so text stays sharp.
//
// The viewport is tall enough to hold every frame at once, and each frame is
// cut from what is on screen. Scrolling to a frame, or capturing past the
// viewport, makes Chrome lay the page out again mid-capture, and a view in a
// sandboxed frame redraws late: the capture caught views half laid out.
//
// steps run once the page is drawn and before any frame is measured, such as
// waiting for the check to finish and pressing a tile.
func capture(page, dir string, count int, bare bool, steps []chromedp.Action[chromedp.Void]) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	absolute, err := filepath.Abs(page)
	if err != nil {
		return err
	}
	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	viewportHeight := 6000
	if err := chromedp.Do(ctx,
		chromedp.EmulateViewport(1400, int64(viewportHeight), chromedp.EmulateScale(2)),
		chromedp.Navigate("file:///"+filepath.ToSlash(absolute)),
		chromedp.WaitVisible("section.frame"),
		// The views draw once the stand-in host has answered them.
		chromedp.Sleep(2*time.Second),
	); err != nil {
		return err
	}
	if err := chromedp.Do(ctx, steps...); err != nil {
		return err
	}
	pageHeight, err := chromedp.Run(ctx, chromedp.Evaluate[int](`document.documentElement.scrollHeight`))
	if err != nil {
		return err
	}
	// Tall frames make a page longer than the viewport: it grows to hold them.
	if pageHeight > viewportHeight {
		viewportHeight = pageHeight + 400
		if err := chromedp.Do(ctx,
			chromedp.EmulateViewport(1400, int64(viewportHeight), chromedp.EmulateScale(2)),
			chromedp.Sleep(2*time.Second),
		); err != nil {
			return err
		}
	}
	selector := "#frames > section"
	if bare {
		selector = "#frames > section > .stage"
	}
	boxes, err := chromedp.Run(ctx, chromedp.Evaluate[[]struct{ X, Y, Width, Height float64 }](fmt.Sprintf(`[...document.querySelectorAll(%q)].map((frame) => {
		const box = frame.getBoundingClientRect();
		return { X: box.left, Y: box.top, Width: box.width, Height: box.height };
	})`, selector)))
	if err != nil {
		return err
	}
	if len(boxes) != count {
		return fmt.Errorf("the page has %d frames, want %d", len(boxes), count)
	}
	for i, box := range boxes {
		if box.Y+box.Height > float64(viewportHeight) {
			return fmt.Errorf("frame %d ends %.0fpx down, past the %dpx the capture holds", i+1, box.Y+box.Height, viewportHeight)
		}
		shot, err := chromedp.Call(ctx, cdppage.CaptureScreenshot, cdppage.CaptureScreenshotParams{
			Clip: &cdppage.Viewport{X: box.X, Y: box.Y, Width: box.Width, Height: box.Height, Scale: 1},
		})
		if err != nil {
			return fmt.Errorf("frame %d: %w", i+1, err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("view-%02d.png", i+1)), shot.Data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func run(project, repo, id, state, theme, from, kinds string, height, width int, sameOrigin, noToolCalls bool, out string) (int, error) {
	if project == "" || repo == "" || id == "" {
		return 0, fmt.Errorf("-project, -repo and -id are required")
	}
	ctx := context.Background()
	session, disconnect, err := connect(ctx)
	if err != nil {
		return 0, err
	}
	defer disconnect()

	page, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "ui://bb/view"})
	if err != nil {
		return 0, fmt.Errorf("read the view page: %w", err)
	}

	number, err := strconv.Atoi(id)
	if err != nil {
		return 0, fmt.Errorf("-id is a pull request's number: %w", err)
	}
	card := map[string]any{"kind": "pull_request", "project": project, "repo": repo, "id": number}
	list := map[string]any{"kind": "pull_requests", "project": project, "repo": repo, "state": state}
	diff := map[string]any{"kind": "diff", "project": project, "repo": repo, "id": number}

	type frame struct {
		title      string
		theme      string
		mode       string
		fullscreen bool
		arguments  map[string]any
	}
	wanted := []frame{
		{"Pull request card, inline", "light", "inline", true, card},
		{"Pull request card, dark", "dark", "inline", true, card},
		{"Pull request list", "light", "inline", true, list},
		{"Diff, inline in a host without fullscreen", "light", "inline", false, diff},
		{"Pull request, fullscreen", "light", "fullscreen", true, card},
		{"Diff, fullscreen", "dark", "fullscreen", true, diff},
		{"Pull request in a host without fullscreen", "light", "inline", false, card},
	}
	if from != "" {
		wanted = append(wanted, frame{"Pull request form", "light", "inline", true, map[string]any{
			"kind": "pull_request_form", "project": project, "repo": repo, "from_ref": from,
			"title":       "Retry transient payment failures",
			"description": "Retries a charge the provider refused with a transient error, **twice**, with backoff.\n\n- Caps the time a charge spends retrying\n- Leaves declined cards alone",
			"reviewers":   "bob,carol",
		}})
	}
	if kinds != "" {
		drawn := strings.Split(kinds, ",")
		wanted = slices.DeleteFunc(wanted, func(want frame) bool {
			kind, _ := want.arguments["kind"].(string)
			return !slices.Contains(drawn, kind)
		})
	}

	// An answer for the views' own tool, so the stand-in host says it passes
	// tool calls and the views offer what they offer in a client. A view
	// whose data was read just now does not call it while the page is taken.
	unchanged, err := json.Marshal(&mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: "Unchanged."}},
		StructuredContent: map[string]any{"changed": false},
	})
	if err != nil {
		return 0, err
	}

	var frames []viewhost.Frame
	for _, want := range wanted {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "show", Arguments: want.arguments})
		if err != nil {
			return 0, fmt.Errorf("show %v: %w", want.arguments["kind"], err)
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			return 0, err
		}
		if theme != "" {
			want.theme = theme
		}
		frameHeight := 0
		if want.mode == "fullscreen" {
			frameHeight = height
		}
		answers := map[string][]json.RawMessage{"refresh_view": {unchanged}}
		if noToolCalls {
			answers = nil
		}
		frames = append(frames, viewhost.Frame{
			Title:       want.title,
			Theme:       want.theme,
			Mode:        want.mode,
			Fullscreen:  want.fullscreen,
			Height:      frameHeight,
			Width:       width,
			Arguments:   want.arguments,
			Result:      encoded,
			ToolResults: answers,
		})
	}

	html, err := viewhost.Page(page.Contents[0].Text, frames, viewhost.Options{Heading: "bb views: " + project + "/" + repo + " #" + id, SameOrigin: sameOrigin})
	if err != nil {
		return 0, err
	}
	return len(frames), os.WriteFile(out, []byte(html), 0o600)
}

// connect runs bb's MCP server in-process with bb's own configuration, and
// connects to it as a client that renders views, as Claude Desktop and VS Code
// declare it.
func connect(ctx context.Context) (*mcp.ClientSession, func(), error) {
	cfg, err := config.LoadWithOverrides(config.Overrides{})
	if err != nil {
		return nil, nil, err
	}
	clients, err := bbmcp.ClientsFromConfig(cfg)
	if err != nil {
		return nil, nil, err
	}

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server := bbmcp.NewServer(bbmcp.ServerOptions{Name: "bb", Version: "preview", Clients: clients})
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		return nil, nil, err
	}

	capabilities := &mcp.ClientCapabilities{}
	capabilities.AddExtension("io.modelcontextprotocol/ui", map[string]any{"mimeTypes": []string{"text/html;profile=mcp-app"}})
	client := mcp.NewClient(&mcp.Implementation{Name: "view-preview", Version: "1"}, &mcp.ClientOptions{Capabilities: capabilities})
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		_ = serverSession.Close()
		return nil, nil, err
	}
	return session, func() {
		_ = session.Close()
		_ = serverSession.Close()
	}, nil
}

// checkResources are what the check reads to see whether a view can read a
// resource: its own page, a file of each kind, and one from a template.
var checkResources = []string{
	"ui://bb/check/page.html",
	"ui://bb/check/fixture.png",
	"ui://bb/check/fixture.txt",
	"ui://bb/check/fixture.pdf",
	"ui://bb/check/template/any",
}

// runCheck writes a page that draws the client check, light and dark, as
// check_views shows it. The check draws nothing from Bitbucket.
func runCheck(theme, app string, width int, noToolCalls bool, out string) (int, error) {
	ctx := context.Background()
	session, disconnect, err := connect(ctx)
	if err != nil {
		return 0, err
	}
	defer disconnect()

	page, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "ui://bb/check"})
	if err != nil {
		return 0, fmt.Errorf("read the check page: %w", err)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "check_views", Arguments: map[string]any{}})
	if err != nil {
		return 0, fmt.Errorf("check_views: %w", err)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return 0, err
	}

	// A client that passes a view's calls answers them as the server does. The
	// check calls view_check once plainly, then with ever larger data until
	// some does not arrive. The stand-in host carries any size, so each larger
	// call gets the server's answer with a little of the check's data, which
	// the host repeats as its last answer.
	var answers map[string][]json.RawMessage
	var resources map[string]json.RawMessage
	if !noToolCalls {
		var calls []json.RawMessage
		for _, arguments := range []map[string]any{{}, {"meta_kib": 1}} {
			answer, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "view_check", Arguments: arguments})
			if err != nil {
				return 0, fmt.Errorf("view_check: %w", err)
			}
			encoded, err := json.Marshal(answer)
			if err != nil {
				return 0, err
			}
			calls = append(calls, encoded)
		}
		answers = map[string][]json.RawMessage{"view_check": calls}
		resources = map[string]json.RawMessage{}
		for _, uri := range checkResources {
			read, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
			if err != nil {
				return 0, fmt.Errorf("read %s: %w", uri, err)
			}
			if resources[uri], err = json.Marshal(read); err != nil {
				return 0, err
			}
		}
	}

	var frames []viewhost.Frame
	for _, frameTheme := range []string{"light", "dark"} {
		if theme != "" {
			frameTheme = theme
		}
		frames = append(frames, viewhost.Frame{
			Title:           "Client check, " + frameTheme,
			Theme:           frameTheme,
			HostName:        app,
			Mode:            "inline",
			Fullscreen:      true,
			Width:           width,
			Arguments:       map[string]any{},
			Result:          encoded,
			ToolResults:     answers,
			ResourceResults: resources,
		})
	}
	// The capture reaches into the frames to wait for the check and press a
	// tile, which a page on the frames' own origin allows.
	html, err := viewhost.Page(page.Contents[0].Text, frames, viewhost.Options{Heading: "bb client check", SameOrigin: true})
	if err != nil {
		return 0, err
	}
	return len(frames), os.WriteFile(out, []byte(html), 0o600)
}

// checkSteps wait until the check has run in every frame what needs no press,
// and then open the tile named open in each, if any.
func checkSteps(count int, open string) []chromedp.Action[chromedp.Void] {
	everyFrame := func(test string) string {
		return fmt.Sprintf(`window.bbHost && window.bbHost.frames.length === %d && window.bbHost.frames.every((f) => {
			const d = f.iframe.contentDocument;
			return Boolean(d && %s);
		})`, count, test)
	}
	steps := []chromedp.Action[chromedp.Void]{
		chromedp.Poll[chromedp.Void](everyFrame(`d.querySelector(".check[data-done]")`), chromedp.WithPollingTimeout(time.Minute)),
	}
	if open == "" {
		return steps
	}
	tile := fmt.Sprintf(`[data-tile=%q]`, open)
	for frame := range count {
		steps = append(steps, func(ctx context.Context, target *chromedp.Target) (chromedp.Void, error) {
			pressed, err := chromedp.Evaluate[bool](fmt.Sprintf(`(() => {
				const tile = window.bbHost.frames[%d].iframe.contentDocument.querySelector(%q);
				if (tile) tile.click();
				return Boolean(tile);
			})()`, frame, tile))(ctx, target)
			if err == nil && !pressed {
				err = fmt.Errorf("frame %d has no %s tile", frame+1, open)
			}
			return chromedp.Void{}, err
		})
	}
	return append(steps,
		chromedp.Poll[chromedp.Void](everyFrame(fmt.Sprintf(`d.querySelector(%q)`, fmt.Sprintf(`[data-panel=%q]`, open))), chromedp.WithPollingTimeout(30*time.Second)),
		// The frames grow to the open tile once the view says how tall it is.
		chromedp.Sleep(time.Second),
	)
}
