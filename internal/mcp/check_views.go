package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The client check (ADR-107). What a client lets a view do passes between the
// page and its host, where a server sees nothing, and a host may declare what it
// does not do. So check_views shows a page of its own, which tries each thing
// from inside a view and says what it means for bb's views (ADR-106). diagnose
// cannot: it runs in the server.
//
// The page's report leaves by every route, since it may be testing them: on the
// page, to copy; in the view's context, for the model; and, where the host passes
// a view's calls, through view_check to the next diagnose. It gets pasted into
// issues, so it holds no credential, pull request or person, and not Bitbucket's
// address.
const (
	// checkURI is the page check_views renders in. It is a page apart from the
	// views' because a host binds a page to a tool and a page declares its
	// network: this one declares Bitbucket's address, to measure what gets
	// through, and the views' declares none.
	checkURI = "ui://bb/check"

	// checkPayloadKey is where check_views puts what only the page reads, in the
	// result's _meta.
	checkPayloadKey = "io.github.vriesdemichael.bb/check"

	// checkCopyURI is the page as its own check reads it.
	checkCopyURI = checkURI + "/page.html"

	// checkFixtureTemplateURI is the one template the page reads.
	checkFixtureTemplateURI = checkURI + "/template/{name}"

	// checkDefaultMetaKiB is how much filler an answer carries by default. A view
	// may carry more than this, and through Claude Code this is as far as it was
	// measured.
	checkDefaultMetaKiB = 1024
	checkMaxMetaKiB     = 32 << 10

	// checkMaxReportBytes bounds the one report the server keeps until it stops.
	// It comes back to the model through diagnose.
	checkMaxReportBytes = 16 << 10

	// scrubbedAddress stands where Bitbucket's address was.
	scrubbedAddress = "<bitbucket>"
)

// checkScripts are the check page's scripts: it shares the views' side of MCP
// Apps and the way they build elements, and nothing that draws Bitbucket's data.
var checkScripts = []string{"bridge.js", "dom.js", "check.js"}

//go:embed views/check.css
var checkStyle string

const checkConfigPlaceholder = "/*BB_CHECK_CONFIG*/{}"

// A one-pixel PNG and a minimal PDF, the types a page reads besides text.
var (
	checkFixturePNG = mustDecodeBase64("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	checkFixturePDF = []byte("%PDF-1.1\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 72 72]>>endobj\ntrailer<</Root 1 0 R>>\n")
)

func mustDecodeBase64(text string) []byte {
	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		panic(fmt.Sprintf("decoding a fixture: %v", err))
	}
	return decoded
}

// checkFixtures are what the page reads to see which types of resource reach it,
// beside itself and the template. They are the check's own: reading them brings
// no Bitbucket data near the report.
var checkFixtures = []mcp.ResourceContents{
	{URI: checkURI + "/fixture.png", MIMEType: "image/png", Blob: checkFixturePNG},
	{URI: checkURI + "/fixture.txt", MIMEType: "text/plain", Text: "A file bb's client check reads."},
	{URI: checkURI + "/fixture.pdf", MIMEType: "application/pdf", Blob: checkFixturePDF},
}

// viewChecks is what has reached the server of the views and of the check, for
// diagnose to say: a server sees a page only by what the host passes on to it.
type viewChecks struct {
	mu         sync.Mutex
	viewReads  int
	viewReadAt time.Time
	pageReads  int
	pageReadAt time.Time
	checkReads int
	checkCalls int
	report     map[string]any
	reportedAt time.Time
}

func (log *viewChecks) readView() {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.viewReads++
	log.viewReadAt = time.Now()
}

func (log *viewChecks) readPage() {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.pageReads++
	log.pageReadAt = time.Now()
}

func (log *viewChecks) readFixture() {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.checkReads++
}

// called counts a check's call, and keeps a report that came with it.
func (log *viewChecks) called(report map[string]any) ViewCheckOutput {
	log.mu.Lock()
	defer log.mu.Unlock()
	log.checkCalls++
	if report != nil {
		log.report, log.reportedAt = report, time.Now()
	}
	return ViewCheckOutput{Reads: log.checkReads, Calls: log.checkCalls, Stored: report != nil}
}

func (log *viewChecks) snapshot() (diagnosePages, map[string]any) {
	log.mu.Lock()
	defer log.mu.Unlock()
	return diagnosePages{
		ViewPageReads:   log.viewReads,
		ViewPageReadAt:  stampOf(log.viewReadAt),
		CheckPageReads:  log.pageReads,
		CheckPageReadAt: stampOf(log.pageReadAt),
		CheckReads:      log.checkReads,
		CheckCalls:      log.checkCalls,
		CheckReportAt:   stampOf(log.reportedAt),
	}, log.report
}

func stampOf(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// CheckViewsInput is the argument set for check_views.
type CheckViewsInput struct {
	MetaKiB int `json:"meta_kib,omitempty" jsonschema:"How many KiB of filler the answer carries for the check, to find the largest result that reaches a view in this client. Defaults to 1024, at most 32768. Send more only when the person wants to find that limit"`
}

// CheckViewsOutput is what check_views answers. A client may hand its model this
// and not the text, so what the model does next is said here too.
type CheckViewsOutput struct {
	Shown       bool   `json:"shown" jsonschema:"True when the check was sent to a client that displays views; false when the client displays none, so nothing was shown"`
	Version     string `json:"version" jsonschema:"bb's version, which the check names"`
	Page        string `json:"page" jsonschema:"Identifies the pages this bb serves, which the check compares with its own"`
	MetaKiBSent int    `json:"meta_kib_sent" jsonschema:"How many KiB of filler this answer carries in its _meta for the check; none where nothing was shown"`
	Instance    string `json:"instance" jsonschema:"Identifies the running bb that answered, which the check compares with the one that answers its own calls"`
	Next        string `json:"next" jsonschema:"What was shown, and how its report reaches you"`
}

// noViewsToCheck is check_views' answer to a client that displays no views.
const noViewsToCheck = "This client displays no views, so nothing was shown and there is nothing for a view to measure. " +
	"bb's tools answer in words here; diagnose checks the rest of the setup."

// checkShown is what check_views tells the model it put in front of the person.
const checkShown = "Shown to the person: a check of what this client lets bb's views do, so that you and they can tell which parts work here. " +
	"Most of it runs on its own. A link, full screen and sending to the chat are tried only when the person presses their tile: " +
	"ask them to press each tile that says Press to try. The check's report reaches you where this client passes a view's context on, " +
	"and where it passes a view's calls to bb, diagnose has it under check_report. Elsewhere, ask the person to open Technical details " +
	"under the check and copy the report to you."

const checkViewsWords = "Measure what this MCP client lets bb's views do: it shows the person a check, as a view, that tries calling bb's tools, " +
	"reading resources, reaching the network, opening a link, going fullscreen and sending to the chat, and says what each means for bb's " +
	"views. Call it when the person asks what their client can do with views, or why a view has no buttons, does not update, or opens no " +
	"links; call it only when they are there to see it. A few of its checks run only when the person presses: ask them to press each tile " +
	"that says Press to try. Its report holds no credential, pull request or person, and not Bitbucket's address. In a client that displays " +
	"no views it shows nothing, and says so."

func specCheckViews() Spec {
	tool := &mcp.Tool{
		Name:        "check_views",
		Description: checkViewsWords,
		Annotations: readOnly("Check this client's views"),
		Meta:        checkToolMeta(),
	}
	titled(tool)

	return Spec{
		Tool: tool,
		Asks: AsksNever,
		// The check is a view, so it is offered only with show.
		NeedsAll: []string{"show"},
		Register: func(server *mcp.Server, clients Clients) {
			mcp.AddTool(server, tool, checkViewsHandler(ServerOptions{Clients: clients, checks: &viewChecks{}}))
		},
		RegisterExposed: func(server *mcp.Server, opts ServerOptions, _ map[string]bool) {
			mcp.AddTool(server, tool, checkViewsHandler(opts))
		},
	}
}

// checkToolMeta names the page a client renders check_views' answer in, in the
// two forms hosts read, as show's does.
func checkToolMeta() mcp.Meta {
	return mcp.Meta{
		"ui":             map[string]any{"resourceUri": checkURI},
		"ui/resourceUri": checkURI,
	}
}

func checkViewsHandler(opts ServerOptions) mcp.ToolHandlerFor[CheckViewsInput, CheckViewsOutput] {
	return func(_ context.Context, req *mcp.CallToolRequest, in CheckViewsInput) (*mcp.CallToolResult, CheckViewsOutput, error) {
		kib, err := checkMetaKiB(in.MetaKiB)
		if err != nil {
			return nil, CheckViewsOutput{}, err
		}
		out := CheckViewsOutput{Version: opts.Version, Page: viewsBuildID(), Instance: serverInstance()}
		// Nothing is carried for a client that draws no page.
		if !clientDisplaysViews(req) {
			out.Next = noViewsToCheck
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: noViewsToCheck}}}, out, nil
		}
		out.Shown, out.MetaKiBSent, out.Next = true, kib, checkShown
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: checkShown}},
			Meta:    mcp.Meta{checkPayloadKey: checkPayload(kib, opts.Version)},
		}, out, nil
	}
}

func checkMetaKiB(kib int) (int, error) {
	switch {
	case kib == 0:
		return checkDefaultMetaKiB, nil
	case kib < 0 || kib > checkMaxMetaKiB:
		return 0, fmt.Errorf("meta_kib must be between 1 and %d", checkMaxMetaKiB)
	}
	return kib, nil
}

// checkPayload is what only the page reads: a build to compare its own with, the
// release it names, and filler of the size being tried. Its arrival marks that
// _meta came.
func checkPayload(kib int, version string) map[string]any {
	return map[string]any{"build": viewsBuildID(), "version": version, "meta_kib": kib, "filler": strings.Repeat("x", kib<<10)}
}

// ViewCheckInput is what the check page sends: a read-only call, a size to try,
// or its report.
type ViewCheckInput struct {
	MetaKiB int            `json:"meta_kib,omitempty" jsonschema:"How many KiB of filler to answer with, to find the largest result that reaches the page"`
	Report  map[string]any `json:"report,omitempty" jsonschema:"What the check measured, for the next diagnose to include"`
}

// ViewCheckOutput says what has reached the server of the check.
type ViewCheckOutput struct {
	Reads    int        `json:"reads" jsonschema:"How many of the check's resource reads have reached this server"`
	Calls    int        `json:"calls" jsonschema:"How many of the check's tool calls have reached this server"`
	Stored   bool       `json:"stored" jsonschema:"Whether the report was kept for the next diagnose"`
	Instance string     `json:"instance" jsonschema:"Identifies the running bb that answered, which the check compares with the one that answered check_views"`
	Caller   viewCaller `json:"caller" jsonschema:"What the request that made this call declared"`
}

// viewCaller is what a view's call declared about its client. A host may pass a
// view's calls on through a connection of its own, which declares otherwise than
// the one the model's calls come through.
type viewCaller struct {
	Name            string `json:"name,omitempty" jsonschema:"The client's name"`
	Version         string `json:"version,omitempty" jsonschema:"The client's version"`
	ProtocolVersion string `json:"protocol_version,omitempty" jsonschema:"The MCP version it speaks"`
	DisplaysViews   bool   `json:"displays_views" jsonschema:"Whether the request declared that it displays MCP Apps views"`
}

// callerOf is what a request declared about its client.
func callerOf(req *mcp.CallToolRequest) viewCaller {
	if req == nil {
		return viewCaller{}
	}
	out := viewCaller{ProtocolVersion: req.ProtocolVersion(), DisplaysViews: clientDisplaysViews(req)}
	if info := req.ClientInfo(); info != nil {
		out.Name, out.Version = info.Name, info.Version
	}
	return out
}

// serverInstance identifies this running bb. A host may answer a view's calls
// from another bb than the one the model talks to, as Claude's desktop app may,
// and only the check can tell, by comparing what each answer names.
var serverInstance = sync.OnceValue(func() string {
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		panic(fmt.Sprintf("naming this server: %v", err))
	}
	return hex.EncodeToString(id[:])
})

func specViewCheck() Spec {
	tool := &mcp.Tool{
		Name: "view_check",
		Description: "Called by bb's client check, not by the model: answers a read-only call, with filler of the size asked for, so the " +
			"check can tell what reaches it, and keeps the check's report for the next diagnose.",
		Annotations: readOnly("View check"),
		Meta:        map[string]any{"ui": map[string]any{"resourceUri": checkURI, "visibility": []string{"app"}}},
	}
	titled(tool)

	return Spec{
		Tool: tool,
		Asks: AsksNever,
		// It goes with the check's page, whatever --tools names: it is part of
		// the page, not of what the model is offered.
		NeedsAll: []string{"check_views", "show"},
		Register: func(server *mcp.Server, clients Clients) {
			mcp.AddTool(server, tool, viewCheckHandler(ServerOptions{Clients: clients, checks: &viewChecks{}}))
		},
		RegisterExposed: func(server *mcp.Server, opts ServerOptions, _ map[string]bool) {
			mcp.AddTool(server, tool, viewCheckHandler(opts))
		},
	}
}

func viewCheckHandler(opts ServerOptions) mcp.ToolHandlerFor[ViewCheckInput, ViewCheckOutput] {
	return func(_ context.Context, req *mcp.CallToolRequest, in ViewCheckInput) (*mcp.CallToolResult, ViewCheckOutput, error) {
		if in.MetaKiB < 0 || in.MetaKiB > checkMaxMetaKiB {
			return nil, ViewCheckOutput{}, fmt.Errorf("meta_kib must be between 1 and %d", checkMaxMetaKiB)
		}
		report, err := checkScrubbedReport(in.Report, opts.Clients.BaseURL)
		if err != nil {
			return nil, ViewCheckOutput{}, err
		}
		out := opts.checks.called(report)
		out.Instance, out.Caller = serverInstance(), callerOf(req)
		result := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("%d reads and %d calls of the check reached the server.", out.Reads, out.Calls)}}}
		if in.MetaKiB > 0 {
			result.Meta = mcp.Meta{checkPayloadKey: checkPayload(in.MetaKiB, opts.Version)}
		}
		return result, out, nil
	}
}

// checkScrubbedReport bounds what a page leaves with the server, and takes
// Bitbucket's address out of it again: whatever a page sends, the next diagnose
// is pasted into an issue.
func checkScrubbedReport(report map[string]any, baseURL string) (map[string]any, error) {
	if report == nil {
		return nil, nil
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return nil, fmt.Errorf("the report cannot be read: %w", err)
	}
	if len(encoded) > checkMaxReportBytes {
		return nil, fmt.Errorf("the report is %d bytes, more than the %d a server keeps", len(encoded), checkMaxReportBytes)
	}
	scrubbed, _ := scrubValue(report, addressMatchers(baseURL)).(map[string]any)
	return scrubbed, nil
}

// scrubValue takes Bitbucket's address out of every string in a decoded value,
// and leaves its keys and its shape alone.
func scrubValue(value any, matchers []*regexp.Regexp) any {
	switch typed := value.(type) {
	case string:
		return scrubAddress(typed, matchers)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = scrubValue(item, matchers)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = scrubValue(item, matchers)
		}
		return out
	}
	return value
}

// addressMatchers find the address in text, in any case, as whole names: a host
// called "git" leaves "digit" alone, and "bb.example.com" leaves
// "bb.example.com.elsewhere.org". A name may come after a dot, as a subdomain does,
// and a dot at the end of a sentence does not go on with it.
func addressMatchers(baseURL string) []*regexp.Regexp {
	forms := addressForms(baseURL)
	matchers := make([]*regexp.Regexp, 0, len(forms))
	for _, form := range forms {
		matchers = append(matchers, regexp.MustCompile(`(?i)(^|[^a-z0-9-])`+regexp.QuoteMeta(form)+`($|[^a-z0-9.-]|\.($|[^a-z0-9-]))`))
	}
	return matchers
}

// scrubAddress takes the address out of text. It takes two passes, for an address
// that follows another with one character between them.
func scrubAddress(text string, matchers []*regexp.Regexp) string {
	for _, matcher := range matchers {
		for range 2 {
			text = matcher.ReplaceAllString(text, "${1}"+scrubbedAddress+"${2}")
		}
	}
	return text
}

// addressForms are the ways Bitbucket's address gets written, longest first:
// whole, as an origin, as a host with and without its port, an IP address as it
// reads when it is put in order, and the first two as a query string writes them.
// A user in the address is never among them, or in the page.
func addressForms(baseURL string) []string {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" {
		return nil
	}
	parsed.User = nil
	base := strings.TrimRight(parsed.String(), "/")
	origin := parsed.Scheme + "://" + parsed.Host
	forms := []string{base, origin, parsed.Host, parsed.Hostname(), url.QueryEscape(base), url.QueryEscape(origin)}
	if ip := net.ParseIP(parsed.Hostname()); ip != nil {
		forms = append(forms, ip.String())
	}
	sort.SliceStable(forms, func(i, j int) bool { return len(forms[i]) > len(forms[j]) })
	return slices.Compact(forms)
}

// addressWithoutUser is the address with no credential that may be written in it.
func addressWithoutUser(baseURL string) string {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	parsed.User = nil
	return strings.TrimRight(parsed.String(), "/")
}

func schemeOf(baseURL string) string {
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return parsed.Scheme
}

// originOf is the address's scheme and host, which a page's policy names.
func originOf(baseURL string) string {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

// The page.

// viewsBuildID identifies the pages this bb serves. A host may keep a page for a
// whole session, and may draw a kept answer again in the page of the bb it starts
// later, so a page's build against the one in an answer says whether the two are
// from the same bb, though not which is the older.
var viewsBuildID = sync.OnceValue(func() string {
	sum := sha256.New()
	err := fs.WalkDir(viewAssets, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := viewAssets.ReadFile(path)
		if err != nil {
			return err
		}
		_, _ = sum.Write(data)
		return nil
	})
	if err != nil {
		panic(fmt.Sprintf("reading the view assets: %v", err))
	}
	return hex.EncodeToString(sum.Sum(nil))[:16]
})

// checkPage is the page for a server on this address, which it needs for its
// network checks and for the link it opens on a press. It carries no other
// Bitbucket data, and nothing it measures says the address.
func checkPage(baseURL, version string) string {
	settings, err := json.Marshal(map[string]any{
		"build":     viewsBuildID(),
		"version":   version,
		"bitbucket": addressWithoutUser(baseURL),
		"scheme":    schemeOf(baseURL),
		"forms":     addressForms(baseURL),
	})
	if err != nil {
		panic(fmt.Sprintf("encoding the check page's settings: %v", err))
	}
	page := assemblePage(checkScripts, mustReadViewAsset("view.css")+"\n"+checkStyle)
	page = strings.Replace(page, "<title>Bitbucket view</title>", "<title>bb client check</title>", 1)
	if !strings.Contains(page, checkConfigPlaceholder) {
		panic("views/check.js has lost its settings placeholder")
	}
	return strings.Replace(page, checkConfigPlaceholder, string(settings), 1)
}

// checkResourceMeta is the page's own metadata. Alone among bb's pages it declares
// a domain, Bitbucket's, so a host that enforces its policy shows what it lets
// through; the page reads nothing from there. It declares the clipboard for the
// same reason.
func checkResourceMeta(baseURL string) mcp.Meta {
	csp := map[string]any{}
	if origin := originOf(baseURL); origin != "" {
		csp["connectDomains"] = []string{origin}
		csp["resourceDomains"] = []string{origin}
	}
	return mcp.Meta{
		"ui": map[string]any{
			"csp":           csp,
			"permissions":   map[string]any{"clipboardWrite": map[string]any{}},
			"prefersBorder": true,
		},
	}
}

// addCheckResources serves the page and the fixtures it reads.
func addCheckResources(server *mcp.Server, opts ServerOptions) {
	meta := checkResourceMeta(opts.Clients.BaseURL)
	server.AddResource(&mcp.Resource{
		URI:         checkURI,
		Name:        "check",
		Title:       "bb client check",
		Description: "The page check_views renders in. It measures what a view can do in this client.",
		MIMEType:    viewMIMEType,
		Meta:        meta,
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		opts.checks.readPage()
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI:      req.Params.URI,
			MIMEType: viewMIMEType,
			Text:     checkPage(opts.Clients.BaseURL, opts.Version),
			Meta:     meta,
		}}}, nil
	})
	// The page's own check reads a copy, so diagnose's count of reads of the page
	// stays the host's.
	server.AddResource(&mcp.Resource{URI: checkCopyURI, Name: "check-fixture-page", MIMEType: viewMIMEType},
		func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			opts.checks.readFixture()
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
				URI: req.Params.URI, MIMEType: viewMIMEType, Text: checkPage(opts.Clients.BaseURL, opts.Version),
			}}}, nil
		})
	for _, fixture := range checkFixtures {
		server.AddResource(&mcp.Resource{
			URI:      fixture.URI,
			Name:     "check-fixture-" + fixture.URI[strings.LastIndex(fixture.URI, ".")+1:],
			MIMEType: fixture.MIMEType,
		}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			opts.checks.readFixture()
			contents := fixture
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{&contents}}, nil
		})
	}
	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: checkFixtureTemplateURI,
		Name:        "check-fixture-template",
		MIMEType:    "text/plain",
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		opts.checks.readFixture()
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{
			URI: req.Params.URI, MIMEType: "text/plain", Text: "A template bb's client check reads.",
		}}}, nil
	})
}

// isCheckResource reports whether a resource belongs to the check's page, which
// names the address of this server's Bitbucket.
func isCheckResource(uri string) bool {
	return uri == checkURI || strings.HasPrefix(uri, checkURI+"/")
}
