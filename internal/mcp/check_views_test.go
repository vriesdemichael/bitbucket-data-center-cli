package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/config"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/testsupport"
)

// A report the check left is scrubbed of Bitbucket's address, however the page
// wrote it, is bounded, and comes back with the next diagnose.
func TestTheChecksReportComesBackThroughDiagnose(t *testing.T) {
	t.Parallel()

	opts := diagnoseServer(t)
	clients, err := ClientsFromConfig(config.AppConfig{BitbucketURL: "https://bitbucket.corp.example.com:8443"})
	if err != nil {
		t.Fatal(err)
	}
	opts.Clients = clients
	session := connectAs(t, opts, viewClient())

	_, first := callDiagnose[DiagnoseOutput](t, session, "diagnose", nil)
	if first.CheckReport != nil || first.Pages.CheckReportAt != "" {
		t.Errorf("a first diagnose reports a check: %v", first.CheckReport)
	}

	_, check := callDiagnose[ViewCheckOutput](t, session, "view_check", map[string]any{"report": map[string]any{
		"host":  "a-host",
		"csp":   []string{"https://bitbucket.corp.example.com:8443", "bitbucket.corp.example.com"},
		"error": "fetch of https://bitbucket.corp.example.com:8443/status failed",
	}})
	if !check.Stored || check.Calls != 1 {
		t.Errorf("the check answered %+v", check)
	}

	result, second := callDiagnose[DiagnoseOutput](t, session, "diagnose", nil)
	if second.CheckReport["host"] != "a-host" || second.Pages.CheckReportAt == "" {
		t.Errorf("the next diagnose does not hold the check's report: %v, %+v", second.CheckReport, second.Pages)
	}
	encoded, _ := json.Marshal(second.CheckReport)
	if strings.Contains(string(encoded), "corp.example.com") || second.CheckReport["error"] != "fetch of "+scrubbedAddress+"/status failed" {
		t.Errorf("the check's report still names Bitbucket: %s", encoded)
	}
	if second.Pages.CheckCalls != 1 {
		t.Errorf("the next diagnose counts %d calls, want 1", second.Pages.CheckCalls)
	}
	if text := result.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "check_report") {
		t.Errorf("the text does not say where the check's report is:\n%s", text)
	}

	oversized := map[string]any{"filler": strings.Repeat("x", checkMaxReportBytes)}
	answer, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "view_check", Arguments: map[string]any{"report": oversized}})
	if err != nil {
		t.Fatal(err)
	}
	if !answer.IsError {
		t.Error("the server kept a report past its bound")
	}
}

// The check sees a result's _meta only if it arrives, so the answer carries a
// marker in it, and filler of the size being tried. It goes in _meta alone: the
// model is never given it. diagnose draws nothing, so it carries none.
func TestCheckViewsCarriesItsFillerOnlyInMeta(t *testing.T) {
	t.Parallel()

	session := connectAs(t, diagnoseServer(t), viewClient())
	meta := func(result *mcp.CallToolResult) map[string]any {
		t.Helper()
		var payload map[string]any
		if err := remarshal(result.Meta[checkPayloadKey], &payload); err != nil {
			t.Fatal(err)
		}
		return payload
	}

	result, sent := callDiagnose[CheckViewsOutput](t, session, "check_views", nil)
	payload := meta(result)
	if payload["build"] != viewsBuildID() || payload["version"] != "1.2.3" || payload["meta_kib"] != float64(checkDefaultMetaKiB) {
		t.Errorf("the payload says build %v, version %v, %v KiB", payload["build"], payload["version"], payload["meta_kib"])
	}
	if !sent.Shown || sent.MetaKiBSent != checkDefaultMetaKiB || sent.Page != viewsBuildID() || sent.Version != "1.2.3" || sent.Next != checkShown {
		t.Errorf("the answer says %+v", sent)
	}
	if filler, _ := payload["filler"].(string); len(filler) != checkDefaultMetaKiB<<10 {
		t.Errorf("the filler is %d bytes, want %d", len(filler), checkDefaultMetaKiB<<10)
	}
	encoded, _ := json.Marshal(result.StructuredContent)
	text := result.Content[0].(*mcp.TextContent).Text
	if len(encoded)+len(text) > 32<<10 || strings.Contains(string(encoded), "xxxxxxxx") || strings.Contains(text, "xxxxxxxx") {
		t.Errorf("what the model reads holds the filler: %d bytes", len(encoded)+len(text))
	}
	for _, want := range []string{"Press to try", "Technical details", "check_report"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not say %q:\n%s", want, text)
		}
	}

	larger, _ := callDiagnose[CheckViewsOutput](t, session, "check_views", map[string]any{"meta_kib": 4})
	if filler, _ := meta(larger)["filler"].(string); len(filler) != 4<<10 {
		t.Errorf("meta_kib 4 carried %d bytes", len(filler))
	}
	for tool, arguments := range map[string]map[string]any{
		"check_views": {"meta_kib": checkMaxMetaKiB + 1},
		"view_check":  {"meta_kib": -1},
		"diagnose":    {"meta_kib": 4},
	} {
		answer, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
		if err != nil {
			t.Fatal(err)
		}
		if !answer.IsError {
			t.Errorf("%s accepted %v", tool, arguments)
		}
	}

	// A view's own call of the size it asks for, and none where it asks for none.
	sized, _ := callDiagnose[ViewCheckOutput](t, session, "view_check", map[string]any{"meta_kib": 2})
	if filler, _ := meta(sized)["filler"].(string); len(filler) != 2<<10 {
		t.Errorf("the check's meta_kib 2 carried %d bytes", len(filler))
	}
	plain, _ := callDiagnose[ViewCheckOutput](t, session, "view_check", nil)
	if _, carried := plain.Meta[checkPayloadKey]; carried {
		t.Error("a check that asks for no size carried filler")
	}

	// diagnose draws no page, in a client that displays views too.
	diagnosed, _ := callDiagnose[DiagnoseOutput](t, session, "diagnose", nil)
	if _, carried := diagnosed.Meta[checkPayloadKey]; carried {
		t.Error("diagnose carried the check's payload")
	}

	// A client that draws no page is given none, and told so.
	bare := connectAs(t, diagnoseServer(t), nil)
	result, out := callDiagnose[CheckViewsOutput](t, bare, "check_views", nil)
	if _, carried := result.Meta[checkPayloadKey]; carried || out.Shown || out.MetaKiBSent != 0 {
		t.Errorf("a client that displays no views was sent the check, or told so: %+v", out)
	}
	if text := result.Content[0].(*mcp.TextContent).Text; text != noViewsToCheck || out.Next != noViewsToCheck {
		t.Errorf("a client that displays no views is told %q", text)
	}
}

// The check's page is one of its own, bound to check_views and to nothing else.
// Alone among bb's it declares a domain, Bitbucket's, and the clipboard, and it
// holds no other Bitbucket data, so it stays out of what a person attaches and out
// of any shared cache.
func TestCheckViewsHasAPageOfItsOwn(t *testing.T) {
	t.Parallel()

	opts := diagnoseServer(t)
	clients, err := ClientsFromConfig(config.AppConfig{BitbucketURL: "https://bitbucket.corp.example.com:8443/context"})
	if err != nil {
		t.Fatal(err)
	}
	opts.Clients = clients
	session := connectAs(t, opts, viewClient())

	tool := listedTool(t, session, "check_views")
	if tool == nil {
		t.Fatal("check_views is not listed")
	}
	ui, _ := tool.Meta["ui"].(map[string]any)
	if ui["resourceUri"] != checkURI || tool.Meta["ui/resourceUri"] != checkURI || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
		t.Errorf("check_views' _meta = %v, annotations %+v", tool.Meta, tool.Annotations)
	}
	diagnose := listedTool(t, session, "diagnose")
	if diagnose == nil || len(diagnose.Meta) != 0 || !strings.Contains(diagnose.Description, "check_views") {
		t.Errorf("diagnose is listed as %+v, want it with no page, naming check_views", diagnose)
	}
	check := listedTool(t, session, "view_check")
	if check == nil {
		t.Fatal("view_check is not listed")
	}
	checkUI, _ := check.Meta["ui"].(map[string]any)
	if visibility, _ := checkUI["visibility"].([]any); len(visibility) != 1 || visibility[0] != "app" {
		t.Errorf("view_check's _meta = %v, want it offered to views alone", check.Meta)
	}

	read, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: checkURI})
	if err != nil {
		t.Fatalf("read the page: %v", err)
	}
	page := read.Contents[0]
	if page.MIMEType != viewMIMEType || !strings.Contains(page.Text, "<title>bb client check</title>") || strings.Contains(page.Text, checkConfigPlaceholder) {
		t.Errorf("the page is %s, %.200s", page.MIMEType, page.Text)
	}
	if !strings.Contains(page.Text, "https://bitbucket.corp.example.com:8443/context") || !strings.Contains(page.Text, `"version":"1.2.3"`) {
		t.Error("the page does not know where to look, or which bb it is")
	}
	if strings.Contains(page.Text, "renderPullRequest") {
		t.Error("the page carries what draws Bitbucket's data")
	}
	var meta struct {
		UI struct {
			CSP struct {
				ConnectDomains  []string `json:"connectDomains"`
				ResourceDomains []string `json:"resourceDomains"`
			} `json:"csp"`
			Permissions map[string]any `json:"permissions"`
		} `json:"ui"`
	}
	if err := remarshal(page.Meta, &meta); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://bitbucket.corp.example.com:8443"}
	if !slices.Equal(meta.UI.CSP.ConnectDomains, want) || !slices.Equal(meta.UI.CSP.ResourceDomains, want) {
		t.Errorf("the page declares %+v, want its Bitbucket's origin", meta.UI.CSP)
	}
	if _, ok := meta.UI.Permissions["clipboardWrite"]; !ok {
		t.Errorf("the page declares %v, want the clipboard", meta.UI.Permissions)
	}

	// The fixtures, each of its type, and a template; each read is counted.
	for uri, mimeType := range map[string]string{
		checkCopyURI:               viewMIMEType,
		checkURI + "/fixture.png":  "image/png",
		checkURI + "/fixture.txt":  "text/plain",
		checkURI + "/fixture.pdf":  "application/pdf",
		checkURI + "/template/any": "text/plain",
	} {
		fixture, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Errorf("read %s: %v", uri, err)
			continue
		}
		if got := fixture.Contents[0]; got.MIMEType != mimeType || (got.Text == "" && len(got.Blob) == 0) {
			t.Errorf("%s reads as %+v", uri, got)
		}
	}
	_, out := callDiagnose[DiagnoseOutput](t, session, "diagnose", nil)
	if out.Pages.CheckReads != 5 || out.Pages.CheckPageReads != 1 || out.Pages.CheckPageReadAt == "" {
		t.Errorf("pages = %+v, want five of the check's reads, and the host's one read of the page", out.Pages)
	}

	// None of it is for a person to attach. The list of pull requests, which
	// reads Bitbucket, goes with its tool.
	opts.Exclude = []string{"list_pull_requests"}
	listing := connectAs(t, opts, viewClient())
	resources, err := listing.ListResources(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, resource := range resources.Resources {
		if strings.HasPrefix(resource.URI, "ui://") {
			t.Errorf("resources/list offers %s", resource.URI)
		}
	}
	templates, err := session.ListResourceTemplates(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(templates.ResourceTemplates) == 0 {
		t.Fatal("resources/templates/list is empty, so the check below proves nothing")
	}
	for _, template := range templates.ResourceTemplates {
		if strings.HasPrefix(template.URITemplate, "ui://") {
			t.Errorf("resources/templates/list offers %s", template.URITemplate)
		}
	}

	hints := &mcp.Cacheable{}
	cacheHints(context.Background(), &mcp.ReadResourceRequest{Params: &mcp.ReadResourceParams{URI: checkURI}}, hints)
	if hints.CacheScope != "private" {
		t.Errorf("the page, which names this server's Bitbucket, caches as %+v", hints)
	}
}

// The check is a view, so it goes with show: --exclude show takes it, its page and
// view_check, and diagnose then names no check. --exclude check_views takes the
// page and view_check too.
func TestCheckViewsGoesWithShow(t *testing.T) {
	t.Parallel()

	for _, excluded := range []string{"show", "check_views"} {
		opts := diagnoseServer(t)
		opts.Exclude = []string{excluded}
		session := connectAs(t, opts, viewClient())

		for _, name := range []string{"check_views", "view_check"} {
			if listedTool(t, session, name) != nil {
				t.Errorf("--exclude %s leaves %s", excluded, name)
			}
		}
		if _, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: checkURI}); err == nil {
			t.Errorf("--exclude %s leaves the check's page served", excluded)
		}
		diagnose := listedTool(t, session, "diagnose")
		if diagnose == nil {
			t.Fatalf("--exclude %s took diagnose", excluded)
		}
		if len(diagnose.Meta) != 0 || strings.Contains(diagnose.Description, "check_views") {
			t.Errorf("--exclude %s: diagnose names a check that is not offered: %v, %s", excluded, diagnose.Meta, diagnose.Description)
		}
		result, _ := callDiagnose[DiagnoseOutput](t, session, "diagnose", nil)
		if text := result.Content[0].(*mcp.TextContent).Text; strings.Contains(text, "check_views") || !strings.Contains(text, "The client:") {
			t.Errorf("--exclude %s: diagnose speaks of the check:\n%s", excluded, text)
		}
	}
}

// --tools names what the model is offered: check_views comes when it is named
// beside show, and view_check with it.
func TestCheckViewsFollowsTools(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		allow  []string
		listed bool
	}{
		{[]string{"get_pull_request", "show"}, false},
		{[]string{"get_pull_request", "check_views"}, false},
		{[]string{"get_pull_request", "show", "check_views"}, true},
	} {
		opts := diagnoseServer(t)
		opts.Allow = test.allow
		session := connectAs(t, opts, viewClient())
		for _, name := range []string{"check_views", "view_check"} {
			if listed := listedTool(t, session, name) != nil; listed != test.listed {
				t.Errorf("--tools %v: %s listed %t, want %t", test.allow, name, listed, test.listed)
			}
		}
	}
}

// Whole names only, in any case, in whatever surrounds them: a host called "git"
// leaves "digit" alone, and a report keeps its words.
func TestScrubAddressFindsItWhereverItIsWritten(t *testing.T) {
	t.Parallel()

	const bb = scrubbedAddress
	for _, test := range []struct{ base, in, want string }{
		{"https://git:8443", "digit git:8443,https://git:8443/x git legit", "digit " + bb + "," + bb + "/x " + bb + " legit"},
		{"https://bb.example.com", "bb.example.com,bb.example.com", bb + "," + bb},
		{"https://bb.example.com", "bb.example.com.elsewhere.org", "bb.example.com.elsewhere.org"},
		{"https://Bb.Example.com:8443", "https://bb.example.com:8443 and BB.EXAMPLE.COM", bb + " and " + bb},
		{"https://bb.example.com", "Refused to connect to bb.example.com.", "Refused to connect to " + bb + "."},
		{"https://bb.example.com", "https://bb.example.com. Then", bb + ". Then"},
		{"https://bb.example.com", "line one\nbb.example.com\tbb.example.com:443", "line one\n" + bb + "\t" + bb + ":443"},
		{"https://bb.example.com", "<bb.example.com>", "<" + bb + ">"},
		{"https://bb.example.com", "https://*.bb.example.com", "https://*." + bb},
		{"https://bb.example.com", "next=https%3A%2F%2Fbb.example.com", "next=" + bb},
		{"https://[2001:DB8:0:0::1]:8443", "[2001:db8::1]:8443 and https://[2001:DB8:0:0::1]:8443", "[" + bb + "]:8443 and " + bb},
		{"https://bb.example.com/context", "https://bb.example.com/context/status", bb + "/status"},
		{"https://alice:hunter2@bb.example.com", "https://bb.example.com", bb},
	} {
		if got := scrubAddress(test.in, addressMatchers(test.base)); got != test.want {
			t.Errorf("scrubAddress(%q, %q) = %q, want %q", test.in, test.base, got, test.want)
		}
	}

	// Keys and shape stay, whatever a host is called: one called "true" leaves
	// JSON readable, and one called "server" leaves the report's keys alone.
	report, err := checkScrubbedReport(map[string]any{
		"server": map[string]any{"server": "server", "flag": true},
		"list":   []any{"true", "a true word", 7.0},
	}, "https://true")
	if err != nil {
		t.Fatal(err)
	}
	if got := jsonOf(t, report); got != jsonOf(t, map[string]any{"server": map[string]any{"server": "server", "flag": true}, "list": []any{scrubbedAddress, "a " + scrubbedAddress + " word", 7.0}}) {
		t.Errorf("the report reads %s", got)
	}
}

// A page never holds a credential written into the address.
func TestCheckPageHoldsNoUserInTheAddress(t *testing.T) {
	t.Parallel()

	page := checkPage("https://alice:hunter2@bb.example.com:8443/context/", "1.2.3")
	if strings.Contains(page, "hunter2") || strings.Contains(page, "alice") {
		t.Error("the page holds the user written into the address")
	}
	if !strings.Contains(page, "https://bb.example.com:8443/context") {
		t.Error("the page does not know where to look")
	}
	if addressWithoutUser("http://%zz") != "" {
		t.Error("an address that cannot be read has a form")
	}
}

func TestAddressForms(t *testing.T) {
	t.Parallel()

	got := addressForms("https://bb.example.com:8443/context/")
	for _, want := range []string{"https://bb.example.com:8443/context", "https://bb.example.com:8443", "bb.example.com:8443", "bb.example.com", "https%3A%2F%2Fbb.example.com%3A8443"} {
		if !slices.Contains(got, want) {
			t.Errorf("forms = %v, want them to hold %s", got, want)
		}
	}
	if !slices.IsSortedFunc(got, func(a, b string) int { return len(b) - len(a) }) {
		t.Errorf("forms = %v, want the longest first", got)
	}
	if forms := addressForms("not a url"); forms != nil {
		t.Errorf("forms of nothing = %v", forms)
	}
	if origin := originOf(testsupport.RefusedURL); origin == "" {
		t.Error("no origin for a real address")
	}
	if origin := originOf("nonsense"); origin != "" {
		t.Errorf("origin of nonsense = %q", origin)
	}
	if meta := checkResourceMeta("nonsense"); strings.Contains(strings.ToLower(jsonOf(t, meta)), "connectdomains") {
		t.Errorf("a server with no address declares domains: %v", meta)
	}
}

// view_check says which running bb answered and what the calling request
// declared, and check_views names the same bb: the check compares the two to
// see whether a host passes a view's calls to another bb.
func TestViewCheckNamesItsCallerAndItsServer(t *testing.T) {
	t.Parallel()

	session := connectAs(t, diagnoseServer(t), viewClient())
	_, shown := callDiagnose[CheckViewsOutput](t, session, "check_views", nil)
	_, answered := callDiagnose[ViewCheckOutput](t, session, "view_check", nil)
	if shown.Instance == "" || answered.Instance != shown.Instance {
		t.Errorf("check_views named %q and view_check %q, want the same running bb", shown.Instance, answered.Instance)
	}
	if answered.Caller.Name != "a-client" || answered.Caller.Version != "9.9" || !answered.Caller.DisplaysViews || answered.Caller.ProtocolVersion == "" {
		t.Errorf("caller = %+v", answered.Caller)
	}

	// A client that declares no views is reported as declaring none. The
	// instance is the same here: it names the running bb, and every server in
	// this test runs in one.
	_, other := callDiagnose[ViewCheckOutput](t, connectAs(t, diagnoseServer(t), nil), "view_check", nil)
	if other.Caller.DisplaysViews {
		t.Errorf("a client that declared no views is reported as displaying them: %+v", other.Caller)
	}
	if none := callerOf(nil); none != (viewCaller{}) {
		t.Errorf("no request is reported as %+v", none)
	}
}
