package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/config"
	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
)

// connectAs is a client of a server with these options, declaring these
// capabilities.
func connectAs(t *testing.T, opts ServerOptions, client *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := NewServer(opts).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Wait() })
	session, err := mcp.NewClient(&mcp.Implementation{Name: "a-client", Version: "9.9"}, client).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func diagnoseServer(t *testing.T) ServerOptions {
	t.Helper()
	return ServerOptions{Name: "bb", Version: "1.2.3", Clients: testClients(t)}
}

// callDiagnose calls a tool and decodes its structured answer.
func callDiagnose[Out any](t *testing.T, session *mcp.ClientSession, tool string, arguments map[string]any) (*mcp.CallToolResult, Out) {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if result.IsError {
		t.Fatalf("%s failed: %+v", tool, result.Content)
	}
	var out Out
	if err := remarshal(result.StructuredContent, &out); err != nil {
		t.Fatalf("decode %s: %v", tool, err)
	}
	return result, out
}

// diagnose reports what the server can see without a page: its build, what it
// exposes, and the client as it declared itself, in full.
func TestDiagnoseReportsTheServerAndTheClient(t *testing.T) {
	t.Parallel()

	// As a client declares them on the wire, deprecated ones included: the report
	// says what was declared.
	capabilities := &mcp.ClientCapabilities{}
	if err := json.Unmarshal([]byte(`{"sampling":{},"elicitation":{"form":{}}}`), capabilities); err != nil {
		t.Fatal(err)
	}
	capabilities.AddExtension(appsExtension, map[string]any{"mimeTypes": []string{viewMIMEType}})

	opts := diagnoseServer(t)
	opts.Exclude = []string{"get_commit"}
	opts.Allow = nil
	opts.ReadOnly = true
	opts.ReadOnlyByPolicy = true
	opts.ElicitationOptIn = true
	opts.Scope = Scope{ProjectKey: "SECRETPROJECT"}
	opts.Configuration = func() config.Diagnosis {
		return config.Diagnosis{
			Files:    []config.DiagnosedFile{{Tier: "stored", Path: "/home/alice/.config/bb/config.yaml", Read: true, Exists: true, Problem: "no YAML in /home/alice"}},
			Settings: []config.DiagnosedSetting{{Name: "bitbucket_url", Value: "https://bitbucket.corp.example.com", Configured: true, Source: config.SettingSource{Kind: "environment", Name: "BITBUCKET_URL"}}},
			Keyring:  config.KeyringDiagnosis{Required: true},
		}
	}
	_, out := callDiagnose[DiagnoseOutput](t, connectAs(t, opts, &mcp.ClientOptions{Capabilities: capabilities}), "diagnose", nil)

	if out.Build.Version != "1.2.3" || out.Build.Page != viewsBuildID() || out.Build.Go == "" || out.Build.OS == "" {
		t.Errorf("build = %+v", out.Build)
	}
	if out.Client.Name != "a-client" || out.Client.Version != "9.9" || out.Client.ProtocolVersion == "" || !out.Client.DisplaysViews {
		t.Errorf("client = %+v", out.Client)
	}
	for _, capability := range []string{"elicitation", "sampling", "extensions"} {
		if _, ok := out.Client.Capabilities[capability]; !ok {
			t.Errorf("the client's capabilities do not hold %s: %v", capability, out.Client.Capabilities)
		}
	}
	if _, declared := out.Client.Capabilities["roots"]; declared {
		t.Errorf("a client that declared no roots is reported with them: %v", out.Client.Capabilities)
	}
	// A client left to the SDK's defaults declares roots.
	_, defaults := callDiagnose[DiagnoseOutput](t, connectAs(t, diagnoseServer(t), nil), "diagnose", nil)
	if _, declared := defaults.Client.Capabilities["roots"]; !declared {
		t.Errorf("a client that declared roots is reported without them: %v", defaults.Client.Capabilities)
	}
	exposure := out.Exposure
	if !exposure.ReadOnly || !exposure.ReadOnlyByPolicy || exposure.Scope != "project" || !slices.Contains(exposure.Exclude, "get_commit") {
		t.Errorf("exposure = %+v", exposure)
	}
	if slices.Contains(exposure.Exposed, "create_pull_request") || !slices.Contains(exposure.Exposed, "show") || !slices.Contains(exposure.ViewKinds, showKindDiff) {
		t.Errorf("exposed = %v, view kinds = %v", exposure.Exposed, exposure.ViewKinds)
	}
	if !out.Confirmations.On || !out.Confirmations.ClientCanShow {
		t.Errorf("confirmations = %+v", out.Confirmations)
	}
	if out.Configuration == nil || out.Configuration.Keyring != "unreachable" ||
		len(out.Configuration.Files) != 1 || out.Configuration.Files[0].Valid ||
		len(out.Configuration.Settings) != 1 || out.Configuration.Settings[0].Source != "environment" {
		t.Errorf("configuration = %+v", out.Configuration)
	}
	if len(out.NotCapturable) != 2 {
		t.Errorf("not capturable = %v, want it said what nothing here can find out", out.NotCapturable)
	}
	findings := strings.Join(out.Findings, "\n")
	for _, want := range []string{"cannot be reached", "stored configuration file is invalid", "keyring"} {
		if !strings.Contains(findings, want) {
			t.Errorf("the findings do not say %q:\n%s", want, findings)
		}
	}
}

// What goes into an issue holds no credential, person, path or address, and not
// the project a scope names: a report is read by whoever the issue is open to.
func TestDiagnoseSaysNothingItShouldNot(t *testing.T) {
	t.Parallel()

	opts := diagnoseServer(t)
	clients, err := ClientsFromConfig(config.AppConfig{BitbucketURL: "http://bitbucket.corp.example.com:7990/context", BitbucketPassword: "hunter2", BitbucketUsername: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	opts.Clients = clients
	opts.Scope = Scope{ProjectKey: "SECRETPROJECT"}
	opts.Configuration = func() config.Diagnosis {
		return config.Diagnosis{
			Files:    []config.DiagnosedFile{{Tier: "stored", Path: "/home/alice/.config/bb/config.yaml", Read: true, Exists: true, Problem: "no YAML in /home/alice"}},
			Settings: []config.DiagnosedSetting{{Name: "bitbucket_username", Value: "alice", Configured: true, Source: config.SettingSource{Kind: "environment", Path: "/home/alice/.env"}}},
		}
	}
	session := connectAs(t, opts, viewClient())
	result, out := callDiagnose[DiagnoseOutput](t, session, "diagnose", nil)

	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hunter2", "alice", "corp.example.com", "7990", "SECRETPROJECT"} {
		if strings.Contains(string(encoded), name) {
			t.Errorf("the answer holds %q:\n%.2000s", name, encoded)
		}
	}
	if out.Connection.Scheme != "http" || out.Connection.Reachable || out.Connection.Credential != "unknown" || out.Connection.Problem == "" {
		t.Errorf("connection = %+v, want http and not reached", out.Connection)
	}
}

// The host reads the page views draw in, which diagnose reports, since a host may
// keep what it read.
func TestDiagnoseSaysWhenTheHostReadThePage(t *testing.T) {
	t.Parallel()

	session := connectAs(t, diagnoseServer(t), viewClient())
	if _, err := session.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: viewURI}); err != nil {
		t.Fatal(err)
	}
	_, out := callDiagnose[DiagnoseOutput](t, session, "diagnose", nil)
	if out.Pages.ViewPageReads != 1 || out.Pages.ViewPageReadAt == "" {
		t.Errorf("pages = %+v, want the view page's read", out.Pages)
	}
}

// A scope has nothing to bind on diagnose or the client check: they read no
// repository, take no project, and a scoped server needs them as much as any
// other.
func TestDiagnoseIsOfferedUnderAScope(t *testing.T) {
	t.Parallel()

	opts := diagnoseServer(t)
	opts.Scope = Scope{ProjectKey: "PROJ", RepoSlug: "app"}
	session := connectAs(t, opts, viewClient())
	_, out := callDiagnose[DiagnoseOutput](t, session, "diagnose", nil)
	if out.Exposure.Scope != "repository" {
		t.Errorf("scope = %q, want repository", out.Exposure.Scope)
	}
	callDiagnose[CheckViewsOutput](t, session, "check_views", nil)
	callDiagnose[ViewCheckOutput](t, session, "view_check", nil)
}

func TestConnectionProblemNamesNoAddress(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name string
		err  error
		want string
	}{
		{"certificate", errors.New(`Get "https://bb.corp.example.com/": x509: certificate signed by unknown authority`), "certificate"},
		{"tls", errors.New("remote error: tls: handshake failure at 10.1.2.3"), "TLS"},
		{"resolve", errors.New("dial tcp: lookup bb.corp.example.com: no such host"), "does not resolve"},
		{"refused", errors.New("dial tcp 10.1.2.3:443: connect: connection refused"), "refused the connection"},
		{"deadline", errors.New("Get bb.corp.example.com: context deadline exceeded"), "in time"},
		{"credential", apperrors.New(apperrors.KindAuthentication, "the token for bb.corp.example.com was refused", nil), "refused the credential"},
		{"permission", apperrors.New(apperrors.KindAuthorization, "bb.corp.example.com says no", nil), "refused the credential"},
		{"other", apperrors.New(apperrors.KindPermanent, "bb.corp.example.com broke", nil), "the request to Bitbucket failed"},
	} {
		got := connectionProblem(test.err)
		if !strings.Contains(got, test.want) {
			t.Errorf("%s: %q, want it to say %q", test.name, got, test.want)
		}
		if strings.Contains(got, "corp.example.com") || strings.Contains(got, "10.1.2.3") {
			t.Errorf("%s: %q names the address", test.name, got)
		}
	}
}

func jsonOf(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// The checks' words for a configuration file that bb reads and could not use, and
// a client that cannot confirm what the server asks.
func TestDiagnoseFindingsSayWhatToFix(t *testing.T) {
	t.Parallel()

	findings := diagnoseFindings(DiagnoseOutput{
		Connection:    diagnoseConnection{Reachable: true, Credential: "refused", Problem: "Bitbucket refused the credential"},
		Confirmations: diagnoseConfirmations{On: true, Tools: []string{"merge_pull_request"}},
		Client:        diagnoseClient{DisplaysViews: true},
	})
	joined := strings.Join(findings, "\n")
	for _, want := range []string{"refused the credential", "cannot show them", "merge_pull_request"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the findings do not say %q:\n%s", want, joined)
		}
	}
	text := diagnoseText(DiagnoseOutput{Connection: diagnoseConnection{Reachable: true, BitbucketVersion: "10.5.1", Scheme: "https", Credential: "works"}, Exposure: diagnoseExposure{ReadOnly: true}}, true)
	for _, want := range []string{"Bitbucket 10.5.1, over https: reached; the credential works", "read-only",
		"shows in no request", "check_views measures it"} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not say %q:\n%s", want, text)
		}
	}
	reported := diagnoseText(DiagnoseOutput{CheckReport: map[string]any{"tiles": map[string]any{}}}, true)
	for _, want := range []string{"under check_report", "which parts of bb's views work here", "press_to_try", "call diagnose again"} {
		if !strings.Contains(reported, want) {
			t.Errorf("the text with a report does not say %q:\n%s", want, reported)
		}
	}
	if bare := diagnoseText(DiagnoseOutput{}, false); strings.Contains(bare, "check_views") {
		t.Errorf("the text names check_views where it is not offered:\n%s", bare)
	}
	// A credential nobody could check is not called refused.
	untold := diagnoseFindings(DiagnoseOutput{Connection: diagnoseConnection{Reachable: true, Credential: "unknown", Problem: "Bitbucket did not answer in time"}, Client: diagnoseClient{DisplaysViews: true}})
	if len(untold) != 1 || strings.Contains(untold[0], "refused") || !strings.Contains(untold[0], "could not be told") {
		t.Errorf("an untold credential reads %v", untold)
	}
	for credential, want := range map[string]string{"works": "the credential works", "refused": "the credential was refused", "unknown": "could not be told"} {
		if got := credentialWords(credential); !strings.Contains(got, want) {
			t.Errorf("credential %s reads %q", credential, got)
		}
	}
	if none := diagnoseConnectionOf(context.Background(), Clients{BaseURL: "https://x"}); none.Problem == "" || none.Reachable {
		t.Errorf("a server with no client = %+v", none)
	}
	if client := diagnoseClientOf(nil); client.DisplaysViews {
		t.Errorf("no request = %+v", client)
	}
	configuration := diagnoseConfigurationOf(config.Diagnosis{Keyring: config.KeyringDiagnosis{Required: true, Reachable: true}})
	if configuration.Keyring != "reachable" {
		t.Errorf("keyring = %q", configuration.Keyring)
	}
	if plain := diagnoseConfigurationOf(config.Diagnosis{}); plain.Keyring != "not required" {
		t.Errorf("keyring = %q", plain.Keyring)
	}
}
