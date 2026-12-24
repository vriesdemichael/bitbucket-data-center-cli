package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/config"
	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
)

// The diagnose tool (ADR-101). When a tool misbehaves, bb doctor cannot see the
// environment an MCP client starts the server with, so diagnose reports what the
// server can see from inside it. What a client lets a view do lies between the
// page and its host, where no server sees it: check_views measures that, and
// diagnose gives back what the check reported (ADR-107).
//
// What it reports gets pasted into issues, so it holds no credential, pull
// request or person, and not Bitbucket's address: only whether that is http or
// https.

// diagnoseBudget bounds how long the tool spends on the way to Bitbucket.
const diagnoseBudget = 20 * time.Second

// DiagnoseInput is the argument set for diagnose, which takes none.
type DiagnoseInput struct{}

// DiagnoseOutput is what the server can see of itself and of the client.
type DiagnoseOutput struct {
	Build         diagnoseBuild          `json:"build" jsonschema:"This bb"`
	Configuration *diagnoseConfiguration `json:"configuration,omitempty" jsonschema:"The configuration the client started bb with, as bb doctor checks it, without values that name someone or something"`
	Connection    diagnoseConnection     `json:"connection" jsonschema:"The way to Bitbucket"`
	Exposure      diagnoseExposure       `json:"exposure" jsonschema:"What this server offers"`
	Confirmations diagnoseConfirmations  `json:"confirmations" jsonschema:"Whether tools ask the person, and whether this client can show it"`
	Client        diagnoseClient         `json:"client" jsonschema:"The client, as it declared itself to this server"`
	Pages         diagnosePages          `json:"pages" jsonschema:"When the host read the pages, and how many of the client check's reads and calls reached the server"`
	Findings      []string               `json:"findings" jsonschema:"What the above means, and what to fix"`
	CheckReport   map[string]any         `json:"check_report,omitempty" jsonschema:"What check_views last measured in this client, where the host passes a view's calls to the server"`
	NotCapturable []string               `json:"not_capturable" jsonschema:"What nothing here can find out"`
}

type diagnoseBuild struct {
	Version string `json:"version" jsonschema:"bb's version"`
	Page    string `json:"page" jsonschema:"Identifies the pages this bb serves. A page that names another was read from another bb"`
	Go      string `json:"go" jsonschema:"The Go version bb was built with"`
	OS      string `json:"os" jsonschema:"The operating system and architecture bb runs on"`
}

type diagnoseConfiguration struct {
	Files    []diagnoseFile    `json:"files" jsonschema:"The configuration files bb read, by where they come from"`
	Settings []diagnoseSetting `json:"settings" jsonschema:"Each setting, and where it came from"`
	Keyring  string            `json:"keyring" jsonschema:"not required, reachable or unreachable"`
}

type diagnoseFile struct {
	Tier   string `json:"tier" jsonschema:"stored, workspace or system"`
	Exists bool   `json:"exists" jsonschema:"Whether the file is there"`
	Valid  bool   `json:"valid" jsonschema:"False when the file is present and bb would refuse it"`
}

type diagnoseSetting struct {
	Name       string `json:"name" jsonschema:"The setting"`
	Configured bool   `json:"configured" jsonschema:"Whether it has a value"`
	Source     string `json:"source" jsonschema:"Where it came from: a flag, the environment, a file, the registry or the default"`
	Problem    bool   `json:"problem,omitempty" jsonschema:"True when a command loading it would refuse it"`
}

type diagnoseConnection struct {
	Scheme           string `json:"scheme" jsonschema:"http or https"`
	Reachable        bool   `json:"reachable" jsonschema:"Whether Bitbucket answered"`
	BitbucketVersion string `json:"bitbucket_version,omitempty" jsonschema:"The version Bitbucket says it is"`
	Credential       string `json:"credential" jsonschema:"works, refused or unknown when Bitbucket could not be reached"`
	Problem          string `json:"problem,omitempty" jsonschema:"What went wrong, in words that name no address"`
}

type diagnoseExposure struct {
	ReadOnly         bool     `json:"read_only" jsonschema:"Whether the server offers only the tools that read"`
	ReadOnlyByPolicy bool     `json:"read_only_by_policy" jsonschema:"Whether administrative policy keeps it so"`
	Tools            []string `json:"tools,omitempty" jsonschema:"What --tools names"`
	Exclude          []string `json:"exclude,omitempty" jsonschema:"What --exclude names"`
	Scope            string   `json:"scope" jsonschema:"none, project or repository: what --project or --repo confines it to"`
	Exposed          []string `json:"exposed" jsonschema:"The tools this server offers"`
	ViewKinds        []string `json:"view_kinds,omitempty" jsonschema:"The kinds show offers"`
	Audit            bool     `json:"audit" jsonschema:"Whether calls are recorded in an audit trail"`
}

type diagnoseConfirmations struct {
	On            bool     `json:"on" jsonschema:"Whether the server was started with --elicitation-opt-in"`
	ClientCanShow bool     `json:"client_can_show" jsonschema:"Whether this client declared it can show a confirmation"`
	Tools         []string `json:"tools,omitempty" jsonschema:"The tools that ask, while confirmations are on"`
}

type diagnoseClient struct {
	Name            string         `json:"name,omitempty" jsonschema:"The client's name"`
	Version         string         `json:"version,omitempty" jsonschema:"The client's version"`
	ProtocolVersion string         `json:"protocol_version,omitempty" jsonschema:"The MCP version it speaks"`
	Capabilities    map[string]any `json:"capabilities,omitempty" jsonschema:"Its capabilities in full: roots, elicitation, sampling and extensions"`
	DisplaysViews   bool           `json:"displays_views" jsonschema:"Whether it says it displays MCP Apps views"`
}

type diagnosePages struct {
	ViewPageReads   int    `json:"view_page_reads" jsonschema:"How many times the host read the page views draw in"`
	ViewPageReadAt  string `json:"view_page_read_at,omitempty" jsonschema:"When it last did, as an RFC 3339 time"`
	CheckPageReads  int    `json:"check_page_reads" jsonschema:"How many times the host read the client check's page"`
	CheckPageReadAt string `json:"check_page_read_at,omitempty" jsonschema:"When it last did, as an RFC 3339 time"`
	CheckReads      int    `json:"check_reads" jsonschema:"How many of the check's resource reads reached the server. A check that ran and shows none means this client passes on no read from a view"`
	CheckCalls      int    `json:"check_calls" jsonschema:"How many of the check's tool calls reached the server. A check that ran and shows none means this client passes on no call from a view"`
	CheckReportAt   string `json:"check_report_at,omitempty" jsonschema:"When the check's report reached the server, as an RFC 3339 time"`
}

// diagnoseNotCapturable is said rather than left out, so that a report does not
// read as if nothing could be wrong there.
var diagnoseNotCapturable = []string{
	"Whether the model sees a result's _meta or structuredContent: only the model's own requests show that.",
	"Where a client stores a result on disk.",
}

// diagnoseWords is diagnose's description; diagnoseCheckWords is added where
// check_views is offered.
const (
	diagnoseWords = "Check how this server is set up: the build, the configuration the client started it with, the way to Bitbucket and " +
		"whether the credential works, what is exposed, whether confirmations can show, and the client's name, version and capabilities. " +
		"Call it only when the person asks, such as why a tool does not work. It never returns a credential, a pull request, a person or " +
		"Bitbucket's address, so its answer can be pasted into an issue."
	diagnoseCheckWords = " What a view can do in this client is not among it: check_views measures that. Where the client passes a view's " +
		"calls to the server, diagnose gives back what the check last reported, under check_report."
)

func specDiagnose() Spec {
	tool := &mcp.Tool{
		Name:        "diagnose",
		Description: diagnoseWords + diagnoseCheckWords,
		Annotations: readOnly("Diagnose"),
	}
	titled(tool)

	return Spec{
		Tool: tool,
		Asks: AsksNever,
		Register: func(server *mcp.Server, clients Clients) {
			mcp.AddTool(server, tool, diagnoseHandler(ServerOptions{Clients: clients, checks: &viewChecks{}}, true))
		},
		RegisterExposed: func(server *mcp.Server, opts ServerOptions, exposed map[string]bool) {
			// Without views there is no check to speak of.
			if !exposed["check_views"] {
				bare := *tool
				bare.Description = diagnoseWords
				mcp.AddTool(server, &bare, diagnoseHandler(opts, false))
				return
			}
			mcp.AddTool(server, tool, diagnoseHandler(opts, true))
		},
	}
}

// diagnoseHandler answers diagnose. checks says check_views is offered.
func diagnoseHandler(opts ServerOptions, checks bool) mcp.ToolHandlerFor[DiagnoseInput, DiagnoseOutput] {
	return func(ctx context.Context, req *mcp.CallToolRequest, _ DiagnoseInput) (*mcp.CallToolResult, DiagnoseOutput, error) {
		out := diagnoseReport(ctx, req, opts)
		offered := checks && clientDisplaysViews(req)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: diagnoseText(out, offered)}}}, out, nil
	}
}

// diagnoseReport is what the server can see from here. It does not depend on the
// check, which may never be drawn.
func diagnoseReport(ctx context.Context, req *mcp.CallToolRequest, opts ServerOptions) DiagnoseOutput {
	ctx, cancel := context.WithTimeout(ctx, diagnoseBudget)
	defer cancel()

	pages, checkReport := opts.checks.snapshot()
	out := DiagnoseOutput{
		Build: diagnoseBuild{
			Version: opts.Version,
			Page:    viewsBuildID(),
			Go:      runtime.Version(),
			OS:      runtime.GOOS + "/" + runtime.GOARCH,
		},
		Connection:    diagnoseConnectionOf(ctx, opts.Clients),
		Exposure:      diagnoseExposureOf(opts),
		Confirmations: diagnoseConfirmationsOf(req, opts),
		Client:        diagnoseClientOf(req),
		Pages:         pages,
		CheckReport:   checkReport,
		NotCapturable: diagnoseNotCapturable,
	}
	if opts.Configuration != nil {
		configuration := diagnoseConfigurationOf(opts.Configuration())
		out.Configuration = &configuration
	}
	out.Findings = diagnoseFindings(out)
	return out
}

func diagnoseConfigurationOf(diagnosis config.Diagnosis) diagnoseConfiguration {
	out := diagnoseConfiguration{Keyring: "not required"}
	for _, file := range diagnosis.Files {
		out.Files = append(out.Files, diagnoseFile{Tier: file.Tier, Exists: file.Exists, Valid: file.Valid()})
	}
	for _, setting := range diagnosis.Settings {
		out.Settings = append(out.Settings, diagnoseSetting{
			Name: setting.Name, Configured: setting.Configured, Source: setting.Source.Kind, Problem: setting.Problem != "",
		})
	}
	if diagnosis.Keyring.Required {
		out.Keyring = "unreachable"
		if diagnosis.Keyring.Reachable {
			out.Keyring = "reachable"
		}
	}
	return out
}

// diagnoseConnectionOf goes the way a tool goes to Bitbucket: its version, which
// needs no credential, and then who the credential says it is, which the report
// does not repeat.
func diagnoseConnectionOf(ctx context.Context, c Clients) diagnoseConnection {
	out := diagnoseConnection{Scheme: schemeOf(c.BaseURL), Credential: "unknown"}
	if c.HTTP == nil {
		out.Problem = "this server has no way to Bitbucket"
		return out
	}
	var properties struct {
		Version string `json:"version"`
	}
	if err := c.HTTP.GetJSON(ctx, "/rest/api/latest/application-properties", nil, &properties); err != nil {
		out.Problem = connectionProblem(err)
		// Bitbucket refuses a wrong credential on every request, even one that
		// needs none: that is an answer, not a server out of reach.
		if refusesCredential(err) {
			out.Reachable = true
			out.Credential = "refused"
		}
		return out
	}
	out.Reachable = true
	out.BitbucketVersion = properties.Version
	if _, err := c.HTTP.CurrentUserName(ctx); err != nil {
		// A timeout or a server error says nothing about the credential.
		if refusesCredential(err) {
			out.Credential = "refused"
		}
		out.Problem = connectionProblem(err)
		return out
	}
	out.Credential = "works"
	return out
}

// connectionProblem says what went wrong without the error's own words, which
// name the address, and in a dial error its IP.
func connectionProblem(err error) string {
	text := err.Error()
	for _, known := range []struct{ needle, says string }{
		{"x509:", "bb does not trust Bitbucket's certificate; set BB_CA_FILE"},
		{"tls:", "the TLS handshake with Bitbucket failed"},
		{"no such host", "Bitbucket's address does not resolve"},
		{"connection refused", "Bitbucket's address refused the connection"},
		{"deadline exceeded", "Bitbucket did not answer in time"},
		{"Client.Timeout", "Bitbucket did not answer in time"},
	} {
		if strings.Contains(text, known.needle) {
			return known.says
		}
	}
	if refusesCredential(err) {
		return "Bitbucket refused the credential"
	}
	return "the request to Bitbucket failed (" + string(apperrors.KindOf(err)) + ")"
}

func refusesCredential(err error) bool {
	return apperrors.IsKind(err, apperrors.KindAuthentication) || apperrors.IsKind(err, apperrors.KindAuthorization)
}

func diagnoseExposureOf(opts ServerOptions) diagnoseExposure {
	exposed := map[string]bool{}
	out := diagnoseExposure{
		ReadOnly:         opts.ReadOnly,
		ReadOnlyByPolicy: opts.ReadOnlyByPolicy,
		Tools:            opts.Allow,
		Exclude:          opts.Exclude,
		Scope:            "none",
		Audit:            opts.Audit != nil,
	}
	for _, spec := range exposedSpecs(opts) {
		exposed[spec.Tool.Name] = true
		out.Exposed = append(out.Exposed, spec.Tool.Name)
	}
	switch {
	case opts.Scope.RepoSlug != "":
		out.Scope = "repository"
	case opts.Scope.ProjectKey != "":
		out.Scope = "project"
	}
	if exposed["show"] {
		out.ViewKinds = offeredShowKinds(exposed)
	}
	return out
}

func diagnoseConfirmationsOf(req *mcp.CallToolRequest, opts ServerOptions) diagnoseConfirmations {
	out := diagnoseConfirmations{On: opts.ElicitationOptIn, ClientCanShow: req != nil && canConfirm(req)}
	if !opts.ElicitationOptIn {
		return out
	}
	for _, spec := range exposedSpecs(opts) {
		if spec.Asks != AsksNever {
			out.Tools = append(out.Tools, spec.Tool.Name)
		}
	}
	return out
}

func diagnoseClientOf(req *mcp.CallToolRequest) diagnoseClient {
	if req == nil {
		return diagnoseClient{}
	}
	out := diagnoseClient{ProtocolVersion: req.ProtocolVersion(), DisplaysViews: clientDisplaysViews(req)}
	if info := req.ClientInfo(); info != nil {
		out.Name, out.Version = info.Name, info.Version
	}
	capabilities := req.ClientCapabilities()
	if capabilities == nil {
		return out
	}
	// Through JSON, so a capability the SDK adds later is reported too. The SDK
	// writes roots whether or not the client declared them, so an empty one says
	// nothing, and goes.
	if encoded, err := json.Marshal(capabilities); err == nil {
		_ = json.Unmarshal(encoded, &out.Capabilities)
	}
	if roots, ok := out.Capabilities["roots"].(map[string]any); ok && len(roots) == 0 {
		delete(out.Capabilities, "roots")
	}
	return out
}

// diagnoseFindings says what the report means, and what to fix.
func diagnoseFindings(out DiagnoseOutput) []string {
	findings := []string{}
	switch {
	case !out.Connection.Reachable:
		findings = append(findings, "Bitbucket cannot be reached: "+out.Connection.Problem+".")
	case out.Connection.Credential == "refused":
		findings = append(findings, "Bitbucket answers, and refused the credential: check the one the client gives bb in its env block.")
	case out.Connection.Credential != "works":
		findings = append(findings, "Bitbucket answers, and it could not be told whether the credential works: "+out.Connection.Problem+".")
	}
	if out.Confirmations.On && !out.Confirmations.ClientCanShow {
		findings = append(findings, "Confirmations are on and this client cannot show them, so the tools that ask refuse their calls: "+strings.Join(out.Confirmations.Tools, ", ")+".")
	}
	if !out.Client.DisplaysViews {
		findings = append(findings, "This client says it displays no views, so show shows nothing, and the agent answers in words.")
	}
	if out.Configuration != nil {
		for _, file := range out.Configuration.Files {
			if file.Exists && !file.Valid {
				findings = append(findings, "The "+file.Tier+" configuration file is invalid: run bb doctor to see why.")
			}
		}
		if out.Configuration.Keyring == "unreachable" {
			findings = append(findings, "Policy requires the OS keyring, and it does not answer.")
		}
	}
	return findings
}

// diagnoseText is the report in words, for a client that gives the model the
// text. checks says this client can be shown the client check.
func diagnoseText(out DiagnoseOutput, checks bool) string {
	var text strings.Builder
	fmt.Fprintf(&text, "bb %s, on %s.\n", out.Build.Version, out.Build.OS)
	switch {
	case !out.Connection.Reachable:
		fmt.Fprintf(&text, "Bitbucket, over %s: not reached: %s.\n", out.Connection.Scheme, out.Connection.Problem)
	default:
		fmt.Fprintf(&text, "Bitbucket %s, over %s: reached; %s.\n", out.Connection.BitbucketVersion, out.Connection.Scheme, credentialWords(out.Connection.Credential))
	}
	access := "reads and writes"
	if out.Exposure.ReadOnly {
		access = "read-only"
	}
	fmt.Fprintf(&text, "This server: %s, %d tools, scope %s.\n", access, len(out.Exposure.Exposed), out.Exposure.Scope)
	fmt.Fprintf(&text, "The client: %s %s, MCP %s, displays views: %t.\n", out.Client.Name, out.Client.Version, out.Client.ProtocolVersion, out.Client.DisplaysViews)
	if len(out.Findings) > 0 {
		text.WriteString("\nWhat to fix or know:\n- " + strings.Join(out.Findings, "\n- ") + "\n")
	}
	switch {
	case out.CheckReport != nil:
		text.WriteString("\nWhat check_views last measured in this client is under check_report: read it to tell which parts of bb's views work here. " +
			"A tile it reports as press_to_try or asks waits for the person: ask them to press it, or to answer its question, on the check, then call diagnose again.")
	case checks:
		text.WriteString("\nWhat a view can do in this client shows in no request. When the person asks, check_views measures it.")
	}
	return text.String()
}

func credentialWords(credential string) string {
	switch credential {
	case "works":
		return "the credential works"
	case "refused":
		return "the credential was refused"
	default:
		return "it could not be told whether the credential works"
	}
}
