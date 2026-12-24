//go:build views

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/mcp/viewhost"
)

// The client check, drawn by a real browser in the stand-in host, with each thing
// a host may do less of taken away, holding what its tiles and its report say.

// checkHostAddress is a Bitbucket nothing listens on, so a network check fails
// for want of a server, and is named nowhere in what the page reports.
const checkHostAddress = "http://127.0.0.1:9"

// checkResult is check_views' result as a client receives it, in the parts asked
// for: a host may drop any of them on the way to the page.
func checkResult(t *testing.T, content, structured, meta bool, build string) json.RawMessage {
	t.Helper()
	result := map[string]any{}
	if content {
		result["content"] = []map[string]any{{"type": "text", "text": checkShown}}
	}
	if structured {
		result["structuredContent"] = CheckViewsOutput{Shown: true, Version: "1.2.3", Page: build, MetaKiBSent: 1024, Next: checkShown}
	}
	if meta {
		result["_meta"] = map[string]any{checkPayloadKey: map[string]any{"build": build, "version": "1.2.3", "meta_kib": 1024, "filler": "x"}}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// checkAnswers answer the page's own calls as a server does, each with a _meta
// that arrives.
func checkAnswers(t *testing.T) map[string][]json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(&mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: "1 reads and 1 calls"}},
		StructuredContent: ViewCheckOutput{Reads: 1, Calls: 1},
		Meta:              mcp.Meta{checkPayloadKey: map[string]any{"build": viewsBuildID(), "meta_kib": 1, "filler": "x"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]json.RawMessage{"view_check": {encoded}}
}

func checkResources(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	read := func(mimeType string, field string) json.RawMessage {
		encoded, err := json.Marshal(map[string]any{"contents": []map[string]any{{"mimeType": mimeType, field: "x"}}})
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	return map[string]json.RawMessage{
		checkCopyURI:               read(viewMIMEType, "text"),
		checkURI + "/fixture.png":  read("image/png", "blob"),
		checkURI + "/fixture.txt":  read("text/plain", "text"),
		checkURI + "/fixture.pdf":  read("application/pdf", "blob"),
		checkURI + "/template/any": read("text/plain", "text"),
	}
}

// openCheck draws the page in these hosts, and waits until each has run the
// checks that need no press.
func openCheck(t *testing.T, frames []viewhost.Frame) context.Context {
	t.Helper()
	return openCheckAt(t, checkHostAddress, frames)
}

// openCheckAt is openCheck for a Bitbucket at another address.
func openCheckAt(t *testing.T, address string, frames []viewhost.Frame) context.Context {
	t.Helper()
	page, err := viewhost.Page(checkPage(address, "1.2.3"), frames, viewhost.Options{SameOrigin: true})
	if err != nil {
		t.Fatalf("render the host page: %v", err)
	}
	return openHostPage(t, page, nil, checkReady(len(frames)))
}

// checkReady holds once every frame's page has finished the checks that need no
// press.
func checkReady(count int) string {
	return `window.bbHost && window.bbHost.frames.length === ` + strconv.Itoa(count) + ` && window.bbHost.frames.every((f) => {
		const d = f.iframe.contentDocument;
		return d && d.querySelector(".check[data-done]");
	})`
}

// checkReport is the report a frame keeps under Technical details, to select.
func checkReport(t *testing.T, ctx context.Context, frame int) map[string]any {
	t.Helper()
	text := checkReportText(t, ctx, frame)
	var report map[string]any
	if err := json.Unmarshal([]byte(text), &report); err != nil {
		t.Fatalf("frame %d: the report is not JSON: %v\n%s", frame, err, text)
	}
	return report
}

func checkReportText(t *testing.T, ctx context.Context, frame int) string {
	t.Helper()
	var text string
	inFrame(t, ctx, frame, `return d.querySelector(".report-text").value;`, &text)
	return text
}

func effectsOf(t *testing.T, ctx context.Context, frame int) string {
	t.Helper()
	report := checkReport(t, ctx, frame)
	effects, _ := report["effects"].([]any)
	parts := make([]string, 0, len(effects))
	for _, effect := range effects {
		parts = append(parts, effect.(string))
	}
	return strings.Join(parts, "\n")
}

func fieldOf(report map[string]any, path ...string) any {
	var at any = report
	for _, key := range path {
		next, ok := at.(map[string]any)
		if !ok {
			return nil
		}
		at = next[key]
	}
	return at
}

// tiles is what each tile says, as the page shows it and as the report has it.
func tiles(t *testing.T, ctx context.Context, frame int) map[string]string {
	t.Helper()
	var shown map[string]string
	inFrame(t, ctx, frame, `return Object.fromEntries([...d.querySelectorAll("[data-tile]")].map((b) => [b.dataset.tile, b.dataset.state]));`, &shown)
	reported, _ := checkReport(t, ctx, frame)["tiles"].(map[string]any)
	for name, state := range shown {
		if reported[name] != state {
			t.Errorf("frame %d: the %s tile shows %s, and the report says %v", frame, name, state, reported[name])
		}
	}
	return shown
}

// pressTile presses a tile and waits until the host's answer has redrawn it.
func pressTile(t *testing.T, ctx context.Context, frame int, name string) {
	t.Helper()
	click(t, ctx, frame, `[data-tile="`+name+`"]`)
	waitInFrame(t, ctx, frame, `d.querySelector('[data-tile="`+name+`"]').getAttribute("aria-busy") === null && d.querySelector('[data-panel="`+name+`"]')`, name+" did not open")
}

// A host that does all of it: the page reports each answer, runs nothing that
// needs a press, sends the report where it can go, and says what cannot be found
// out. Its tiles say what was found, and what waits for a press.
func TestTheCheckReportsAHostThatDoesEverything(t *testing.T) {
	ctx := openCheck(t, []viewhost.Frame{{
		Title: "all of it", Mode: "inline", Fullscreen: true,
		Result:          checkResult(t, true, true, true, viewsBuildID()),
		ToolResults:     checkAnswers(t),
		ResourceResults: checkResources(t),
		Sandbox:         json.RawMessage(`{"csp":{"connectDomains":["http://127.0.0.1:9"]}}`),
	}})
	report := checkReport(t, ctx, 0)

	for _, check := range []struct {
		name string
		got  any
		want any
	}{
		{"host", fieldOf(report, "initialize", "host_info", "name"), "bb-view-host"},
		{"protocol", fieldOf(report, "initialize", "protocol_version"), "2026-01-26"},
		{"content", fieldOf(report, "tool_result", "content"), true},
		{"structured content", fieldOf(report, "tool_result", "structured_content"), true},
		{"meta", fieldOf(report, "tool_result", "meta"), true},
		{"builds differ", fieldOf(report, "bb", "builds_differ"), false},
		{"bb's version", fieldOf(report, "bb", "version"), "1.2.3"},
		{"model call", fieldOf(report, "meta_size", "model_call_kib"), float64(1024)},
		{"largest of a view's calls", fieldOf(report, "meta_size", "view_call_largest_kib"), float64(4096)},
		{"page read", fieldOf(report, "resources_read", "page", "has_text"), true},
		{"image read", fieldOf(report, "resources_read", "image", "type"), "image/png"},
		{"pdf read", fieldOf(report, "resources_read", "pdf", "type"), "application/pdf"},
		{"text read", fieldOf(report, "resources_read", "text", "type"), "text/plain"},
		{"template read", fieldOf(report, "resources_read", "template", "answered"), true},
		{"tool call", fieldOf(report, "tools_call", "reached_server"), true},
		{"data image", fieldOf(report, "data_image"), true},
		{"context", fieldOf(report, "model_context", "answered"), true},
	} {
		if check.got != check.want {
			t.Errorf("%s = %v, want %v", check.name, check.got, check.want)
		}
	}
	if undeclared, _ := report["passed_undeclared"].([]any); len(undeclared) != 0 {
		t.Errorf("a host that declared it all passed on %v undeclared", undeclared)
	}
	if fieldOf(report, "size", "measured") != true || fieldOf(report, "size", "follows_growth") != true || fieldOf(report, "size", "follows_shrinking") != true {
		t.Errorf("size = %v", fieldOf(report, "size"))
	}
	// With the views' style beside it, which hides an inline view's scrollbar, this
	// page still has to see whether one stays.
	var scrollbar string
	inFrame(t, ctx, 0, `return w.getComputedStyle(d.documentElement).scrollbarWidth;`, &scrollbar)
	if scrollbar != "auto" {
		t.Errorf("the page's scrollbar-width is %q, so it cannot see one stay", scrollbar)
	}
	if notes, _ := report["not_capturable"].([]any); len(notes) != 3 {
		t.Errorf("not capturable = %v", notes)
	}

	// The tiles say what was found, and what a host only vouches for waits for a
	// press: the line above them says nothing is missing so far, not that nothing is.
	if got := tiles(t, ctx, 0); got["drawing"] != "works" || got["updates"] != "works" || got["links"] != "press_to_try" || got["fullscreen"] != "press_to_try" || got["chat"] != "press_to_try" {
		t.Errorf("tiles = %v", got)
	}
	text := frameText(t, ctx, 0)
	for _, want := range []string{"Nothing was found missing so far", "Press to try", "Technical details", "bb-view-host", "bb 1.2.3", "The agent reads what this check found"} {
		if !strings.Contains(text, want) {
			t.Errorf("the page does not say %q:\n%s", want, text)
		}
	}
	// What was measured stays closed until asked for.
	if strings.Contains(text, "What was measured") || strings.Contains(text, "only the model's own requests show that") {
		t.Errorf("the measurements show before they are asked for:\n%s", text)
	}
	// As a person presses it, with the focus on it, which the redraw keeps.
	inFrame(t, ctx, 0, `const b = d.querySelector('[data-details="toggle"]'); b.focus(); b.click(); return true;`, nil)
	waitInFrame(t, ctx, 0, `!d.querySelector("#check-details").hidden`, "Technical details did not open")
	if text := frameText(t, ctx, 0); !strings.Contains(text, "What this cannot find out") || !strings.Contains(text, "only the model's own requests show that") {
		t.Errorf("Technical details do not say what the check cannot find out:\n%s", text)
	}
	var focused string
	inFrame(t, ctx, 0, `return (d.activeElement && d.activeElement.dataset.focus) || "";`, &focused)
	if focused != "details" {
		t.Errorf("the focus went to %q when the details opened, want it kept on their button", focused)
	}

	// Nothing that needs a press ran without one.
	for _, method := range []string{"ui/open-link", "ui/request-display-mode", "ui/message"} {
		if sent := hostMessages(t, ctx, 0, method); len(sent) != 0 {
			t.Errorf("the page sent %s with no press: %v", method, sent)
		}
	}

	// The report leaves by every route: the context holds it, whole, and the next
	// diagnose can read it where the host passes the call. It stays under what the
	// server keeps.
	waitInFrame(t, ctx, 0, `window.parent.bbHost.frames[0].messages.some((m) => m.method === "tools/call" && m.params.arguments && m.params.arguments.report)`, "the report did not go to the server")
	told := hostMessages(t, ctx, 0, "ui/update-model-context")
	if len(told) < 2 || !strings.Contains(messageText(told[len(told)-1]), `"tiles"`) {
		t.Errorf("the model context holds %v, want the whole report", told)
	}
	if size := len(checkReportText(t, ctx, 0)); size > checkMaxReportBytes {
		t.Errorf("the report is %d bytes, more than the %d the server keeps", size, checkMaxReportBytes)
	}
}

// Each thing a host leaves out shows on its tile, and in what the report says it
// means for bb's views. A tile that is not here opens to what the person gets
// instead, with a picture of each.
func TestTheCheckSaysWhatEachLimitMeansForViews(t *testing.T) {
	everything := checkResult(t, true, true, true, viewsBuildID())
	const (
		noCalls = iota
		noResources
		noContext
		noMessage
		noLinks
		refusesCalls
		droppedMeta
		droppedNoCalls
		droppedOwnCallsToo
		droppedPastASize
		onlyStructured
		otherBuild
		saysNoViews
		listsOnlyInline
		listsNoModes
	)
	dropped := checkResult(t, true, true, false, viewsBuildID())
	checkWithoutMeta, err := json.Marshal(&mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: "1 reads and 1 calls"}},
		StructuredContent: ViewCheckOutput{Reads: 1, Calls: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A view's own calls keep their data to 256 KiB, as a host that caps what it
	// passes on: the plain try, 64 and 256 arrive, 1024 does not.
	withMeta := checkAnswers(t)["view_check"][0]
	upTo256 := map[string][]json.RawMessage{"view_check": {withMeta, withMeta, withMeta, checkWithoutMeta}}
	notShown, err := json.Marshal(map[string]any{"content": []map[string]any{{"type": "text", "text": noViewsToCheck}}, "structuredContent": CheckViewsOutput{Version: "1.2.3", Page: viewsBuildID(), Next: noViewsToCheck}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := openCheck(t, []viewhost.Frame{
		noCalls:        {Title: "no serverTools", Mode: "inline", Result: everything, ResourceResults: checkResources(t)},
		noResources:    {Title: "no serverResources", Mode: "inline", Result: everything, ToolResults: checkAnswers(t)},
		noContext:      {Title: "no updateModelContext", Mode: "inline", Result: everything, ToolResults: checkAnswers(t), Without: []string{"updateModelContext"}},
		noMessage:      {Title: "no message", Mode: "inline", Result: everything, ToolResults: checkAnswers(t), Without: []string{"message"}},
		noLinks:        {Title: "no openLinks", Mode: "inline", Result: everything, ToolResults: checkAnswers(t), OpensNoLinks: true},
		refusesCalls:   {Title: "declares serverTools, refuses them", Mode: "inline", Result: everything, ToolResults: checkAnswers(t), Refuses: []string{"tools/call"}},
		droppedMeta:    {Title: "_meta dropped", Mode: "inline", Result: dropped, ToolResults: checkAnswers(t)},
		droppedNoCalls: {Title: "_meta dropped, no serverTools", Mode: "inline", Result: dropped, ResourceResults: checkResources(t)},
		droppedOwnCallsToo: {Title: "_meta dropped from a view's own calls too", Mode: "inline", Result: dropped,
			ToolResults: map[string][]json.RawMessage{"view_check": {checkWithoutMeta}}},
		droppedPastASize: {Title: "_meta dropped, a view's own calls keep it to 256 KiB", Mode: "inline", Result: dropped, ToolResults: upTo256},
		onlyStructured:   {Title: "text dropped", Mode: "inline", Result: checkResult(t, false, true, false, viewsBuildID()), ToolResults: checkAnswers(t)},
		otherBuild:       {Title: "a page and an answer from two builds", Mode: "inline", Result: checkResult(t, true, true, true, "another-build"), ToolResults: checkAnswers(t)},
		saysNoViews:      {Title: "draws the page, told the server it displays no views", Mode: "inline", ToolResults: checkAnswers(t), Result: notShown},
		listsOnlyInline:  {Title: "lists inline alone", Mode: "inline", Result: everything, ToolResults: checkAnswers(t)},
		listsNoModes:     {Title: "lists no display modes", Mode: "inline", Fullscreen: true, HideDisplayModes: true, Result: everything, ToolResults: checkAnswers(t)},
	})

	for frame, want := range map[int]string{
		noCalls:            "views do not stay current, their tabs and actions open Bitbucket instead, and a pull request form cannot submit",
		noContext:          "views offer no Add to chat context",
		noMessage:          "views offer no Ask about this",
		noLinks:            "a link in a view is shown to copy",
		refusesCalls:       "the check's call failed",
		droppedMeta:        "without the data a view draws from. A view reads it with a call of its own, which kept its data here up to 4096 KiB.",
		droppedNoCalls:     "without the data a view draws from. A view cannot read it with a call of its own here",
		droppedOwnCallsToo: "without the data a view draws from. A view's own call lost 64 KiB of data too",
		otherBuild:         "come from two builds of bb",
		saysNoViews:        "told bb it displays no views",
	} {
		if effects := effectsOf(t, ctx, frame); !strings.Contains(effects, want) {
			t.Errorf("frame %d does not say %q:\n%s", frame, want, effects)
		}
	}
	// What stops every view is said above the tiles, where the person reads it.
	for _, frame := range []int{otherBuild, saysNoViews} {
		var warned bool
		inFrame(t, ctx, frame, `return d.querySelectorAll(".warning-notice").length > 0;`, &warned)
		if !warned {
			t.Errorf("frame %d says nothing above its tiles", frame)
		}
	}
	// Two builds say they differ, not which is the older.
	if text := frameText(t, ctx, otherBuild); strings.Contains(strings.ToLower(text), "older") {
		t.Errorf("two builds are said to be older or newer:\n%s", text)
	}
	if fieldOf(checkReport(t, ctx, otherBuild), "bb", "builds_differ") != true {
		t.Errorf("two builds: bb = %v", fieldOf(checkReport(t, ctx, otherBuild), "bb"))
	}
	// A host that declares it takes a context is told that much, and no more.
	if effects := effectsOf(t, ctx, noMessage); !strings.Contains(effects, "Whether the model reads it is not known") {
		t.Errorf("a host that takes a context reads:\n%s", effects)
	}

	for _, test := range []struct {
		frame       int
		tile, state string
	}{
		{noCalls, "updates", "not_here"},
		{refusesCalls, "updates", "not_here"},
		{noResources, "updates", "works"},
		{droppedMeta, "drawing", "works"},
		{droppedNoCalls, "drawing", "not_here"},
		{droppedOwnCallsToo, "drawing", "not_here"},
		{droppedPastASize, "drawing", "partly"},
		{saysNoViews, "drawing", "not_here"},
		{noCalls, "drawing", "works"},
		{noLinks, "links", "not_here"},
		{noMessage, "chat", "not_here"},
		{listsOnlyInline, "fullscreen", "not_here"},
		{listsNoModes, "fullscreen", "press_to_try"},
	} {
		if got := tiles(t, ctx, test.frame)[test.tile]; got != test.state {
			t.Errorf("frame %d: the %s tile says %s, want %s", test.frame, test.tile, got, test.state)
		}
	}
	if text := frameText(t, ctx, noCalls); !strings.Contains(text, "do less than they can") {
		t.Errorf("a host without calls reads:\n%s", text)
	}
	// A host whose data reaches a view only up to a size draws what fits, and the
	// tile says how far.
	click(t, ctx, droppedPastASize, `[data-tile="drawing"]`)
	waitInFrame(t, ctx, droppedPastASize, `d.querySelector('[data-panel="drawing"]')`, "the tile did not open")
	var partly string
	inFrame(t, ctx, droppedPastASize, `return d.querySelector('[data-panel="drawing"]').innerText;`, &partly)
	for _, want := range []string{"kept up to 256 KiB here", "a long diff, says it cannot be drawn", "cannot be drawn here. Ask for it in the conversation instead."} {
		if !strings.Contains(partly, want) {
			t.Errorf("a partly drawing tile does not say %q:\n%s", want, partly)
		}
	}

	// A tile that is not here opens to what the person gets instead, with two
	// pictures that cannot be pressed, and a second press closes it.
	click(t, ctx, noCalls, `[data-tile="updates"]`)
	waitInFrame(t, ctx, noCalls, `d.querySelector('[data-panel="updates"]')`, "the tile did not open")
	var opened map[string]any
	inFrame(t, ctx, noCalls, `const p = d.querySelector('[data-panel="updates"]'); const pictures = p.querySelector(".pictures");
		return { text: p.innerText, figures: p.querySelectorAll("figure").length, inert: pictures.inert, hidden: pictures.getAttribute("aria-hidden"),
			buttons: p.querySelectorAll(".pictures button, .pictures a").length, expanded: d.querySelector('[data-tile="updates"]').getAttribute("aria-expanded") };`, &opened)
	if opened["figures"] != float64(2) || opened["inert"] != true || opened["hidden"] != "true" || opened["buttons"] != float64(0) || opened["expanded"] != "true" {
		t.Errorf("the open tile = %v", opened)
	}
	for _, want := range []string{"This app does not say it does this", "Instead: A view says when it was read and that it does not update", "Where it works",
		"In this app", "This client does not let a view act, so these open Bitbucket.", "does not update in this client"} {
		if !strings.Contains(fmt.Sprint(opened["text"]), want) {
			t.Errorf("the open tile does not say %q:\n%s", want, opened["text"])
		}
	}
	// A host's name for itself is not always the one its person knows, as Codex's
	// chatgpt is not, so the sentences say this app and leave the name to the
	// line under the tiles.
	if strings.Contains(fmt.Sprint(opened["text"]), "bb-view-host") {
		t.Errorf("the open tile names the app as its host names itself:\n%s", opened["text"])
	}
	click(t, ctx, noCalls, `[data-tile="updates"]`)
	waitInFrame(t, ctx, noCalls, `!d.querySelector('[data-panel="updates"]')`, "a second press did not close the tile")

	// A tile the host left out opens without asking it anything.
	click(t, ctx, listsOnlyInline, `[data-tile="fullscreen"]`)
	waitInFrame(t, ctx, listsOnlyInline, `d.querySelector('[data-panel="fullscreen"]')`, "the tile did not open")
	if sent := hostMessages(t, ctx, listsOnlyInline, "ui/request-display-mode"); len(sent) != 0 {
		t.Errorf("a host that lists inline alone was asked for fullscreen: %v", sent)
	}

	// Each answer is the answer it got, and the page goes on without it.
	report := checkReport(t, ctx, noCalls)
	if fieldOf(report, "tools_call", "answered") != false {
		t.Errorf("no serverTools: tools_call = %v", fieldOf(report, "tools_call"))
	}
	if hostCalls := hostMessages(t, ctx, noCalls, "tools/call"); len(hostCalls) != 1 {
		t.Errorf("no serverTools: the page called %d times, want one try and no report: %v", len(hostCalls), hostCalls)
	}
	report = checkReport(t, ctx, noResources)
	if fieldOf(report, "resources_read", "image", "answered") != false || fieldOf(report, "tools_call", "reached_server") != true {
		t.Errorf("no serverResources: %v, %v", fieldOf(report, "resources_read"), fieldOf(report, "tools_call"))
	}
	report = checkReport(t, ctx, droppedMeta)
	if fieldOf(report, "tool_result", "meta") != false || fieldOf(report, "bb", "builds_differ") != false {
		t.Errorf("_meta dropped: %v, %v; want it missing, and the build taken from the rest", fieldOf(report, "tool_result"), fieldOf(report, "bb"))
	}
	report = checkReport(t, ctx, onlyStructured)
	if fieldOf(report, "tool_result", "content") != false || fieldOf(report, "tool_result", "structured_content") != true {
		t.Errorf("text dropped: %v", fieldOf(report, "tool_result"))
	}
	report = checkReport(t, ctx, refusesCalls)
	if fieldOf(report, "tools_call", "answered") != false || fieldOf(report, "meta_size", "view_call_largest_kib") != nil {
		t.Errorf("refused calls: %v, %v", fieldOf(report, "tools_call"), fieldOf(report, "meta_size"))
	}
}

// A result that never comes does not stop the checks, and is a warning, not a
// client where nothing is missing.
func TestTheCheckGoesOnWithoutAResult(t *testing.T) {
	waitless := heldWaits(8000)
	frames := []viewhost.Frame{{Title: "no result", Mode: "inline", ToolResults: checkAnswers(t)}}
	page, err := viewhost.Page(checkPage(checkHostAddress, "1.2.3"), frames, viewhost.Options{SameOrigin: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := openHostPage(t, page, []chromedp.Action[chromedp.Void]{waitless}, `window.bbHost && window.bbHost.frames.length === 1 && window.bbHost.frames[0].iframe.contentDocument.querySelector(".check") !== null`)
	if err := chromedp.Do(ctx, chromedp.Poll[chromedp.Void](`window.bbHost.frames[0].iframe.contentWindow.bbWaits && window.bbHost.frames[0].iframe.contentWindow.bbWaits[8000]`, chromedp.WithPollingTimeout(30*time.Second))); err != nil {
		t.Fatalf("the page did not wait for its result: %v", err)
	}
	if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](`window.bbHost.frames[0].iframe.contentWindow.bbWaits[8000]()`)); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(ctx, chromedp.Poll[chromedp.Void](checkReady(1), chromedp.WithPollingTimeout(30*time.Second))); err != nil {
		t.Fatalf("the checks did not run without a result: %v", err)
	}
	report := checkReport(t, ctx, 0)
	if fieldOf(report, "tool_result", "arrived") != false || fieldOf(report, "tools_call", "reached_server") != true {
		t.Errorf("no result: %v, %v", fieldOf(report, "tool_result"), fieldOf(report, "tools_call"))
	}
	if text := frameText(t, ctx, 0); !strings.Contains(text, "never reached this page") || strings.Contains(text, "can do everything") {
		t.Errorf("a result that never came reads:\n%s", text)
	}
}

// The network checks say what got through and what a policy stopped, of an address
// the page declared and one it did not, and say neither address in the report.
func TestTheCheckSeesWhatAPolicyStops(t *testing.T) {
	everything := checkResult(t, true, true, true, viewsBuildID())
	policy := "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: http://127.0.0.1:9; connect-src http://127.0.0.1:9"
	ctx := openCheck(t, []viewhost.Frame{
		{Title: "enforces the declared policy", Mode: "inline", Result: everything, ToolResults: checkAnswers(t), Policy: policy,
			Sandbox: json.RawMessage(`{"csp":{"connectDomains":["http://127.0.0.1:9"]}}`)},
		{Title: "enforces no policy", Mode: "inline", Result: everything, ToolResults: checkAnswers(t)},
	})

	report := checkReport(t, ctx, 0)
	if violation := fieldOf(report, "network", "unlisted_fetch", "policy_violation"); violation != "connect-src" {
		t.Errorf("an unlisted fetch under a policy reports %v, want connect-src", violation)
	}
	if violation := fieldOf(report, "network", "unlisted_image", "policy_violation"); violation != "img-src" {
		t.Errorf("an unlisted image under a policy reports %v, want img-src", violation)
	}
	if fieldOf(report, "network", "bitbucket_fetch", "policy_violation") != nil {
		t.Errorf("the declared address was stopped by policy: %v", fieldOf(report, "network", "bitbucket_fetch"))
	}
	blocked, _ := fieldOf(report, "sandbox_csp", "blocked_by_policy").([]any)
	if len(blocked) != 2 {
		t.Errorf("blocked by policy = %v, want both unlisted checks", blocked)
	}
	if fieldOf(report, "sandbox_csp", "host_says_approved") == nil {
		t.Errorf("sandbox_csp = %v, want what the host says it approved", fieldOf(report, "sandbox_csp"))
	}
	if stopped, _ := report["policy_violations"].([]any); len(stopped) != 2 {
		t.Errorf("policy violations = %v, want the two unlisted checks and nothing of the page", stopped)
	}

	open := checkReport(t, ctx, 1)
	if fieldOf(open, "network", "unlisted_fetch", "policy_violation") != nil || fieldOf(open, "network", "unlisted_fetch", "got_through") != false {
		t.Errorf("an address that cannot resolve, with no policy: %v", fieldOf(open, "network", "unlisted_fetch"))
	}

	// A host's own words about the address, as a browser or a host would put it
	// in order, are scrubbed in the report and on the page.
	sandboxed := openCheck(t, []viewhost.Frame{{Title: "echoes the address", Mode: "inline", Result: everything, ToolResults: checkAnswers(t),
		Sandbox: json.RawMessage(`{"csp":{"connectDomains":["HTTP://127.0.0.1:9","127.0.0.1"]}}`)}})
	click(t, sandboxed, 0, `[data-details="toggle"]`)
	for name, text := range map[string]string{"report": checkReportText(t, sandboxed, 0), "page": frameText(t, sandboxed, 0)} {
		if strings.Contains(text, "127.0.0.1") {
			t.Errorf("the %s names the address:\n%s", name, text)
		}
	}

	// The address goes nowhere it could be pasted from.
	for frame := range 2 {
		for _, name := range []string{"127.0.0.1", "bb-view-host:"} {
			if text := checkReportText(t, ctx, frame); strings.Contains(text, name) {
				t.Errorf("frame %d's report names %q:\n%s", frame, name, text)
			}
		}
		for _, sent := range hostMessages(t, ctx, frame, "ui/update-model-context") {
			if strings.Contains(messageText(sent), "127.0.0.1") {
				t.Errorf("frame %d told the model the address: %s", frame, messageText(sent))
			}
		}
	}
}

// The check is needed most where a host gives a view nothing, so what it shows
// there leans on nothing it found missing: in a host that declares and passes on
// nothing, under the strictest policy, every tile opens to its two pictures, the
// page holds nothing fetched, and the policy stopped only the check's own tries.
func TestTheCheckNeedsNothingOfWhatItMeasures(t *testing.T) {
	ctx := openCheck(t, []viewhost.Frame{{
		Title: "gives a view nothing", Mode: "inline", OpensNoLinks: true, Without: []string{"updateModelContext", "message"},
		Result: checkResult(t, true, true, false, viewsBuildID()),
		Policy: "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'",
	}})

	got := tiles(t, ctx, 0)
	for _, name := range []string{"drawing", "updates", "links", "fullscreen", "chat"} {
		if got[name] != "not_here" {
			t.Errorf("the %s tile says %s, want not here", name, got[name])
		}
		click(t, ctx, 0, `[data-tile="`+name+`"]`)
		var figures int
		inFrame(t, ctx, 0, `const p = d.querySelector('[data-panel="`+name+`"]'); return p ? p.querySelectorAll("figure").length : -1;`, &figures)
		if figures != 2 {
			t.Errorf("the %s tile opened to %d pictures, want 2", name, figures)
		}
	}
	var fetched int
	inFrame(t, ctx, 0, `return d.querySelectorAll("img, iframe, object, embed, link, video, audio").length;`, &fetched)
	if fetched != 0 {
		t.Errorf("the page holds %d elements that fetch", fetched)
	}
	// What it tries on its own is the measurement; what waits for a press was not
	// asked for.
	for _, method := range []string{"ui/open-link", "ui/request-display-mode", "ui/message"} {
		if sent := hostMessages(t, ctx, 0, method); len(sent) != 0 {
			t.Errorf("a host that declares nothing was asked for %s: %v", method, sent)
		}
	}
	stopped, _ := checkReport(t, ctx, 0)["policy_violations"].([]any)
	if len(stopped) == 0 {
		t.Fatal("the strictest policy stopped nothing, so this test proves nothing")
	}
	for _, violation := range stopped {
		blocked := fmt.Sprint(fieldOf(violation.(map[string]any), "blocked"))
		if !strings.Contains(blocked, "<bitbucket>") && !strings.Contains(blocked, "bb-check.invalid") && blocked != "data" {
			t.Errorf("the policy stopped %v, which is not one of the check's own tries", violation)
		}
	}
}

// A press on a tile the host only vouches for tries it, and the tile says what was
// found; once tried, it opens like the others, with a way to try again. What only
// the person can see, the page asks.
func TestATilePressTriesWhatTheHostOnlyVouchesFor(t *testing.T) {
	everything := checkResult(t, true, true, true, viewsBuildID())
	ctx := openCheck(t, []viewhost.Frame{
		{Title: "grants", Mode: "inline", Fullscreen: true, Result: everything, ToolResults: checkAnswers(t)},
		{Title: "lists fullscreen and refuses", Mode: "inline", RefusesFullscreen: true, Result: everything, ToolResults: checkAnswers(t)},
		{Title: "refuses links and messages", Mode: "inline", RefuseLinks: true, Refuses: []string{"ui/message"}, Result: everything, ToolResults: checkAnswers(t)},
	})

	// A link opens Bitbucket, as a view's links do, and the report does not say
	// where. A host's answer is not a page that opened: Codex answers that it
	// opened an http address and opens nothing. So the tile asks the person, and
	// says works only on their word.
	pressTile(t, ctx, 0, "links")
	if opened := hostMessages(t, ctx, 0, "ui/open-link"); len(opened) != 1 || messageText(opened[0]) != checkHostAddress {
		t.Errorf("the link opened = %v, want Bitbucket", opened)
	}
	if got := tiles(t, ctx, 0)["links"]; got != "asks" {
		t.Errorf("a link the host took leaves the tile saying %s, want it to ask the person", got)
	}
	if strings.Contains(checkReportText(t, ctx, 0), "127.0.0.1") {
		t.Error("the report names the address the link opened")
	}
	if text := frameText(t, ctx, 0); !strings.Contains(text, "Did Bitbucket open") || strings.Contains(text, "can do everything checked here") {
		t.Errorf("a link the host took, before the person says, reads:\n%s", text)
	}
	click(t, ctx, 0, `[data-said="link-no"]`)
	waitInFrame(t, ctx, 0, `JSON.parse(d.querySelector(".report-text").value).presses.link.person_says === false`, "what the person said about the link did not go into the report")
	if got := tiles(t, ctx, 0)["links"]; got != "not_here" {
		t.Errorf("a link the host took and the person saw nothing of leaves the tile saying %s", got)
	}
	var nothing string
	inFrame(t, ctx, 0, `return d.querySelector('[data-panel="links"]').innerText;`, &nothing)
	for _, want := range []string{"answered that it opened", "you saw nothing open", "A view shows the address, with Copy", "If no page opened"} {
		if !strings.Contains(nothing, want) {
			t.Errorf("a link the person saw nothing of opens to:\n%s\nwant %q", nothing, want)
		}
	}
	if effects := effectsOf(t, ctx, 0); !strings.Contains(effects, "shows an http address to copy after each press") {
		t.Errorf("a link the person saw nothing of reads:\n%s", effects)
	}
	click(t, ctx, 0, `[data-try-again="links"]`)
	waitInFrame(t, ctx, 0, `window.parent.bbHost.frames[0].messages.filter((m) => m.method === "ui/open-link").length === 2 && d.querySelector('[data-tile="links"]').dataset.state === "asks"`, "Try again did not try again and ask anew")
	click(t, ctx, 0, `[data-said="link-yes"]`)
	waitInFrame(t, ctx, 0, `d.querySelector('[data-tile="links"]').dataset.state === "works"`, "a link the person saw open did not leave the tile saying works")

	// A message is labelled as a test, and only the person can say where it went.
	pressTile(t, ctx, 0, "chat")
	sent := hostMessages(t, ctx, 0, "ui/message")
	if len(sent) != 1 || !strings.Contains(messageText(sent[0]), "This is a test from bb's client check") {
		t.Errorf("the message = %v, want it labelled as a test", sent)
	}
	// The report gives the text sent, which is how a reader of the report, such
	// as mcp-client-tests, finds the message in the conversation.
	if len(sent) == 1 {
		if got := fieldOf(checkReport(t, ctx, 0), "presses", "message", "text"); got != messageText(sent[0]) {
			t.Errorf("the report gives the message's text as %v, want %q", got, messageText(sent[0]))
		}
	}
	click(t, ctx, 0, `[data-said="message-draft"]`)
	waitInFrame(t, ctx, 0, `JSON.parse(d.querySelector(".report-text").value).presses.message.person_says === "draft"`, "what the person said did not go into the report")

	// Full screen given says so, with the way back.
	pressTile(t, ctx, 0, "fullscreen")
	if got := tiles(t, ctx, 0)["fullscreen"]; got != "works" {
		t.Errorf("a given fullscreen leaves the tile saying %s", got)
	}
	click(t, ctx, 0, `[data-back="chat"]`)
	waitInFrame(t, ctx, 0, `window.parent.bbHost.frames[0].messages.filter((m) => m.method === "ui/request-display-mode").length === 2 && !d.querySelector('[data-back="chat"]')`, "Back to the chat did not go back")
	if text := frameText(t, ctx, 0); !strings.Contains(text, "can do everything checked here") {
		t.Errorf("a host that gave everything reads:\n%s", text)
	}

	// A refused press says what happened, not that the app never does it, and
	// shows what the person gets instead.
	pressTile(t, ctx, 1, "fullscreen")
	if got := tiles(t, ctx, 1)["fullscreen"]; got != "not_here" {
		t.Errorf("a refused fullscreen leaves the tile saying %s", got)
	}
	var refused map[string]any
	inFrame(t, ctx, 1, `const p = d.querySelector('[data-panel="fullscreen"]'); return { text: p.innerText, figures: p.querySelectorAll("figure").length, again: Boolean(p.querySelector("[data-try-again]")) };`, &refused)
	if !strings.Contains(fmt.Sprint(refused["text"]), "did not take the press") || refused["figures"] != float64(2) || refused["again"] != true {
		t.Errorf("a refused fullscreen opens to %v", refused)
	}
	if effects := effectsOf(t, ctx, 1); !strings.Contains(effects, "did not give it: a view's Expand opens in place") {
		t.Errorf("a refused fullscreen reads:\n%s", effects)
	}
	pressTile(t, ctx, 2, "links")
	pressTile(t, ctx, 2, "chat")
	report := checkReport(t, ctx, 2)
	if fieldOf(report, "presses", "link", "took") != false || fieldOf(report, "presses", "message", "took") != false {
		t.Errorf("refused presses read %v", fieldOf(report, "presses"))
	}

	// The presses only a developer needs wait under Technical details.
	click(t, ctx, 0, `[data-details="toggle"]`)
	pressNamed := func(frame int, name string) {
		t.Helper()
		click(t, ctx, frame, `[data-press="`+name+`"]`)
		waitInFrame(t, ctx, frame, `d.querySelector('[data-press="`+name+`"]') && !d.querySelector('[data-press="`+name+`"]').disabled && JSON.parse(d.querySelector(".report-text").value).presses.`+name, name+" did not report")
	}
	pressNamed(0, "link_other_scheme")
	if opened := hostMessages(t, ctx, 0, "ui/open-link"); len(opened) != 3 || messageText(opened[2]) != "https://example.com/?bb-check" {
		t.Errorf("the links opened = %v; want https last, as this Bitbucket is http", opened)
	}
	click(t, ctx, 0, `[data-said="link_other_scheme-no"]`)
	waitInFrame(t, ctx, 0, `JSON.parse(d.querySelector(".report-text").value).presses.link_other_scheme.person_says === false`, "what the person said about the other scheme's link did not go into the report")
	pressNamed(0, "clipboard")
	pressNamed(0, "window_open")
	click(t, ctx, 0, `[data-said="window_open-no"]`)
	waitInFrame(t, ctx, 0, `JSON.parse(d.querySelector(".report-text").value).presses.window_open.person_says === false`, "what the person said about window.open did not go into the report")

	// The host's own changes are logged as they happen, the latest kept and the
	// rest counted.
	for size := range 25 {
		if err := chromedp.Do(ctx, chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`window.bbHost.frames[1].setMode("fullscreen", { containerDimensions: { width: %d, height: 700 } })`, 900+size))); err != nil {
			t.Fatal(err)
		}
	}
	waitInFrame(t, ctx, 1, `JSON.parse(d.querySelector(".report-text").value).display_mode_changes.some((c) => c.container_dimensions.width === 924)`, "the host's own fullscreen was not logged")
	report = checkReport(t, ctx, 1)
	if changes, _ := report["display_mode_changes"].([]any); len(changes) != 20 || fieldOf(report, "display_mode_changes_dropped") == float64(0) {
		t.Errorf("%d changes kept, %v dropped; want the latest 20 and a count of the rest", len(changes), fieldOf(report, "display_mode_changes_dropped"))
	}

	// The report still leaves by text where the clipboard is refused.
	click(t, ctx, 2, `[data-details="toggle"]`)
	click(t, ctx, 2, `[data-copy="report"]`)
	waitInFrame(t, ctx, 2, `d.body.innerText.includes("Selected: press Ctrl+C.") || d.body.innerText.includes("Copied.")`, "Copy said nothing")
	var left map[string]any
	inFrame(t, ctx, 2, `const box = d.querySelector(".report-text"); return { selected: d.body.innerText.includes("Selected: press Ctrl+C."), length: box.selectionEnd - box.selectionStart, whole: box.value.length };`, &left)
	if left["selected"] == true && left["length"] != left["whole"] {
		t.Errorf("Copy said it selected the report and left %v of it selected", left)
	}
}

// Where Bitbucket is https, a view takes the host's answer, since every host
// measured opens an https address. A person who saw nothing open is told that a
// view's links will seem to do nothing, not promised an address a view never
// shows.
func TestALinkSeenNotToOpenOverHTTPSSaysWhatAViewDoes(t *testing.T) {
	ctx := openCheckAt(t, "https://127.0.0.1:9", []viewhost.Frame{
		{Title: "takes links", Mode: "inline", Fullscreen: true, Result: checkResult(t, true, true, true, viewsBuildID()), ToolResults: checkAnswers(t)},
	})
	pressTile(t, ctx, 0, "links")
	click(t, ctx, 0, `[data-said="link-no"]`)
	waitInFrame(t, ctx, 0, `d.querySelector('[data-tile="links"]').dataset.state === "not_here"`, "a link the person saw nothing of did not leave the tile saying not here")
	var nothing string
	inFrame(t, ctx, 0, `return d.querySelector('[data-panel="links"]').innerText;`, &nothing)
	if !strings.Contains(nothing, "seem to do nothing") || strings.Contains(nothing, "A view shows the address, with Copy") || strings.Contains(nothing, "If no page opened") {
		t.Errorf("an https link the person saw nothing of opens to:\n%s", nothing)
	}
	if effects := effectsOf(t, ctx, 0); !strings.Contains(effects, "takes the host's answer for an https address") {
		t.Errorf("an https link the person saw nothing of reads:\n%s", effects)
	}
}

// VS Code's chat panel gives a view 225 pixels. Everything the check shows there
// stays within them: a tile's pictures of what a person gets instead, the
// question a link the host took asks, and Technical details, where
// mcp-client-tests found a part out of sight.
func TestTheCheckFitsANarrowPanel(t *testing.T) {
	narrow := func(title string, refuseLinks bool) viewhost.Frame {
		return viewhost.Frame{
			Title: title, Mode: "inline", Width: 225, RefuseLinks: refuseLinks,
			Result:          checkResult(t, true, true, true, viewsBuildID()),
			ToolResults:     checkAnswers(t),
			ResourceResults: checkResources(t),
		}
	}
	ctx := openCheck(t, []viewhost.Frame{narrow("narrow", true), narrow("narrow, takes links", false)})
	inFrame(t, ctx, 0, `d.querySelector('[data-details="toggle"]').click(); return true;`, nil)
	waitInFrame(t, ctx, 0, `!d.querySelector("#check-details").hidden`, "Technical details did not open")
	// A refused link opens its tile on the pictures, and a link the host took on
	// the question.
	pressTile(t, ctx, 0, "links")
	pressTile(t, ctx, 1, "links")
	waitInFrame(t, ctx, 1, `d.querySelector('[data-said="link-no"]')`, "a link the host took did not ask")

	for frame := range 2 {
		var out struct {
			Width  int      `json:"width"`
			Scroll int      `json:"scroll"`
			Past   []string `json:"past"`
		}
		inFrame(t, ctx, frame, `const width = d.documentElement.clientWidth;
			const past = [...d.querySelectorAll("body *")]
				.filter((e) => { const r = e.getBoundingClientRect(); return r.width > 0 && r.right > width + 0.5; })
				.map((e) => e.tagName.toLowerCase() + "." + e.className + " to " + Math.round(e.getBoundingClientRect().right));
			return { width, scroll: d.documentElement.scrollWidth, past: past.slice(0, 10) };`, &out)
		if out.Width != 225 || out.Scroll > out.Width || len(out.Past) > 0 {
			t.Errorf("frame %d: in a %d px panel the check is %d px wide; past its right edge: %v", frame, out.Width, out.Scroll, out.Past)
		}
	}

	// Each finding of Technical details keeps room to be read, beside its name
	// or under it, rather than a letter to a line.
	var squeezed []string
	inFrame(t, ctx, 0, `return [...d.querySelectorAll(".check-row dd")]
		.filter((e) => e.textContent.trim() && e.getBoundingClientRect().width < 150)
		.map((e) => e.previousElementSibling.textContent + ": " + Math.round(e.getBoundingClientRect().width) + " px");`, &squeezed)
	if len(squeezed) > 0 {
		t.Errorf("in a 225 px panel these findings are squeezed: %v", squeezed)
	}
}

// A host may pass a view's calls to another running bb than the one the agent
// talks to, declaring otherwise than the agent's client. The check says so, since
// diagnose, asked of the agent's bb, counts nothing of the view.
func TestTheCheckSaysWhichBbAnsweredAView(t *testing.T) {
	answer := func(instance string, displaysViews bool) map[string][]json.RawMessage {
		t.Helper()
		encoded, err := json.Marshal(&mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: "1 reads and 1 calls"}},
			StructuredContent: ViewCheckOutput{Reads: 1, Calls: 1, Instance: instance, Caller: viewCaller{Name: "a-host-bridge", DisplaysViews: displaysViews}},
			Meta:              mcp.Meta{checkPayloadKey: map[string]any{"build": viewsBuildID(), "meta_kib": 1, "filler": "x"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return map[string][]json.RawMessage{"view_check": {encoded}}
	}
	result := func(instance string) json.RawMessage {
		t.Helper()
		encoded, err := json.Marshal(map[string]any{
			"content":           []map[string]any{{"type": "text", "text": checkShown}},
			"structuredContent": CheckViewsOutput{Shown: true, Version: "1.2.3", Page: viewsBuildID(), Instance: instance, Next: checkShown},
			"_meta":             map[string]any{checkPayloadKey: map[string]any{"build": viewsBuildID(), "version": "1.2.3", "meta_kib": 1024, "filler": "x"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	ctx := openCheck(t, []viewhost.Frame{
		{Title: "one bb", Mode: "inline", Result: result("aaaa"), ToolResults: answer("aaaa", true)},
		{Title: "another bb, declaring no views", Mode: "inline", Result: result("aaaa"), ToolResults: answer("bbbb", false)},
	})

	same := checkReport(t, ctx, 0)
	if fieldOf(same, "instances", "same") != true || fieldOf(same, "tools_call", "caller", "name") != "a-host-bridge" {
		t.Errorf("one bb: instances %v, caller %v", fieldOf(same, "instances"), fieldOf(same, "tools_call", "caller"))
	}
	if effects := effectsOf(t, ctx, 0); strings.Contains(effects, "another running bb") || strings.Contains(effects, "declaring no views") {
		t.Errorf("one bb reads:\n%s", effects)
	}
	split := checkReport(t, ctx, 1)
	if fieldOf(split, "instances", "same") != false {
		t.Errorf("another bb: instances %v", fieldOf(split, "instances"))
	}
	effects := effectsOf(t, ctx, 1)
	// A kept answer from a bb that has stopped differs the same way, so the
	// check names both causes and how to tell them apart.
	for _, want := range []string{"passes a view's calls to another running bb", "a bb that has since stopped", "Ask for check_views again", "arrive declaring no views"} {
		if !strings.Contains(effects, want) {
			t.Errorf("another bb does not say %q:\n%s", want, effects)
		}
	}
}
