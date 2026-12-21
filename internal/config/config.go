package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/deprecation"
	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/diagnostics"
	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
	"github.com/zalando/go-keyring"
	"gopkg.in/yaml.v3"
)

const (
	// No default Bitbucket version target: the supported version is whatever the
	// container stack runs and the live suite passes against (ADR 042). Operators
	// may still pin one for their own environment via BITBUCKET_VERSION_TARGET.
	defaultBitbucketVersionTarget = ""
	defaultProjectKey             = "TEST"
	defaultRequestTimeout         = 20 * time.Second
	defaultRetryCount             = 2
	defaultRetryBackoff           = 250 * time.Millisecond
	defaultLogLevel               = string(diagnostics.LevelError)
	defaultLogFormat              = string(diagnostics.FormatText)
	keyringServiceName            = "bb"
)

type AppConfig struct {
	BitbucketURL           string
	BitbucketVersionTarget string
	ProjectKey             string
	// RepoSlug is the repository within ProjectKey, from the environment or an
	// inferred git context. Commands that take --repo use the flag instead; this
	// is the fallback for the ones that do not.
	RepoSlug           string
	BitbucketToken     string
	BitbucketUsername  string
	BitbucketPassword  string
	CAFile             string
	InsecureSkipVerify bool
	ClientCertFile     string
	ClientKeyFile      string
	RequestTimeout     time.Duration
	RetryCount         int
	RetryBackoff       time.Duration
	LogLevel           string
	LogFormat          string
	DiagnosticsEnabled bool
	AuthSource         string
	// UsedInsecureStorage reports that a credential in use was read from the
	// plaintext config fallback rather than the OS keyring. It is set only when
	// such a credential is actually used, not merely present in the file.
	UsedInsecureStorage bool
	// IgnoredSettings are the settings of bb's own that a repository's .env or
	// workspace file gave, which bb does not take from there.
	IgnoredSettings []IgnoredSetting

	// flagSourced records which settings arrived from a command-line flag,
	// keyed by the environment variable that would otherwise have supplied
	// them. It exists so a validation failure can name the input the user
	// actually used; see nameFor.
	flagSourced map[string]bool
}

type StoredConfig struct {
	DefaultHost     string                   `yaml:"default_host,omitempty"`
	Hosts           map[string]StoredProfile `yaml:"hosts,omitempty"`
	InsecureSecrets map[string]StoredSecret  `yaml:"insecure_secrets,omitempty"`
	UpdateBaseURL   string                   `yaml:"update_base_url,omitempty"`
	// ElicitationOptIn is --elicitation-opt-in for every bb ai mcp serve this
	// configuration file starts. Only your own file reads it: a repository's
	// file arrives with a clone, and how the MCP server treats a call is not
	// the repository's to decide.
	ElicitationOptIn *bool `yaml:"mcp_elicitation_opt_in,omitempty"`
	// AllowWrites is --allow-writes for every bb ai mcp serve this
	// configuration file starts. Only your own file reads it, for the same
	// reason as ElicitationOptIn; the read_only policy key outranks it.
	AllowWrites *bool `yaml:"mcp_allow_writes,omitempty"`
	// AIDisclosure is --ai-disclosure for every bb ai mcp serve this
	// configuration file starts. Only your own file reads it, for the same
	// reason as ElicitationOptIn; the mcp_ai_disclosure policy key outranks it.
	AIDisclosure *bool `yaml:"mcp_ai_disclosure,omitempty"`
}

// MCPAIDisclosure reports whether bb ai mcp serve ends what an agent writes
// with a line saying an AI agent wrote it (ADR-105). Administrative policy
// decides it either way when it sets mcp_ai_disclosure; otherwise the flag when it
// was given, then your own configuration file. It is on unless something turns
// it off. flag is nil when the flag was not given.
func MCPAIDisclosure(flag *bool) (bool, error) {
	policy, err := LoadPolicy()
	if err != nil {
		return false, err
	}
	if policy.AIDisclosure != nil {
		return *policy.AIDisclosure, nil
	}
	if flag != nil {
		return *flag, nil
	}

	if os.Getenv("BB_DISABLE_STORED_CONFIG") == "1" {
		return true, nil
	}
	stored, err := LoadStoredConfig()
	if err != nil {
		return false, err
	}

	return stored.AIDisclosure == nil || *stored.AIDisclosure, nil
}

// MCPAllowWrites reports whether bb ai mcp serve may expose the tools that
// change Bitbucket: when the flag says so, or when your own configuration file
// does. The read_only policy key, which the caller applies, outranks both.
func MCPAllowWrites(flag bool) (bool, error) {
	if flag {
		return true, nil
	}
	if os.Getenv("BB_DISABLE_STORED_CONFIG") == "1" {
		return false, nil
	}
	stored, err := LoadStoredConfig()
	if err != nil {
		return false, err
	}

	return stored.AllowWrites != nil && *stored.AllowWrites, nil
}

// MCPElicitationOptIn reports whether bb ai mcp serve asks the person through
// the client before each call of a tool that decides a merge (ADR-103): when
// the flag says so, when administrative policy requires it, or when your own
// configuration file opts in. Policy can require asking and never lift it.
func MCPElicitationOptIn(flag bool) (bool, error) {
	if flag {
		return true, nil
	}

	policy, err := LoadPolicy()
	if err != nil {
		return false, err
	}
	if policy.ElicitationOptIn != nil && *policy.ElicitationOptIn {
		return true, nil
	}

	if os.Getenv("BB_DISABLE_STORED_CONFIG") == "1" {
		return false, nil
	}
	stored, err := LoadStoredConfig()
	if err != nil {
		return false, err
	}

	return stored.ElicitationOptIn != nil && *stored.ElicitationOptIn, nil
}

// PolicyProblem is an administrative policy value bb could not use.
//
// A control that silently does not apply is worse than one that is refused:
// the administrator believes it is in force, and nothing says otherwise. The
// restrictive value is applied meanwhile, and bb doctor prints the message.
type PolicyProblem struct {
	// Name is what the value is called where it was set, such as a registry
	// value name.
	Name string
	// Message says what was wrong and what is in force instead.
	Message string
}

// parsePolicyBool reads the spellings an administrator writes.
//
// strconv.ParseBool alone rejects yes, no, on and off, which a policy written
// by hand or by a management tool uses freely. Rejecting them turned the
// control off and said nothing, which is the failure PolicyProblem exists for.
func parsePolicyBool(value string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "t", "true", "y", "yes", "on", "enable", "enabled":
		return true, true
	case "0", "f", "false", "n", "no", "off", "disable", "disabled":
		return false, true
	}

	return false, false
}

type PolicyConfig struct {
	RequireKeyring          *bool    `yaml:"require_keyring,omitempty"`
	CAFile                  string   `yaml:"ca_file,omitempty"`
	AllowedHosts            []string `yaml:"allowed_hosts,omitempty"`
	AllowInsecureSkipVerify *bool    `yaml:"allow_insecure_skip_verify,omitempty"`
	DisableUpdate           *bool    `yaml:"disable_update,omitempty"`
	UpdateBaseURL           string   `yaml:"update_base_url,omitempty"`
	// AllowHTTPUpdate decides whether bb update may fetch over plain HTTP.
	// Unset, a user opts in with --allow-http or BB_ALLOW_HTTP_UPDATE; set, it
	// decides for every user. See ResolveUpdateHTTPPermission.
	AllowHTTPUpdate *bool `yaml:"allow_http_update,omitempty"`
	// MCPAuditFile mandates where `bb ai mcp serve` writes its audit trail.
	// When set, the server audits whether or not --audit-file is passed, and
	// rejects a --audit-file naming a different path.
	//
	// This is a fleet control rather than a developer one. The agent being
	// audited runs in the developer's own IDE, so an audit destination they can
	// change by editing a config file records only what they allow it to.
	MCPAuditFile string `yaml:"mcp_audit_file,omitempty"`
	// The five settings below decide who may vouch for a new bb binary, so
	// they are read from administrative policy only — never from an
	// environment variable or a flag. See ResolveUpdateTrust.
	UpdateTrustedRoot       string `yaml:"update_trusted_root,omitempty"`
	UpdateTUFURL            string `yaml:"update_tuf_url,omitempty"`
	UpdateSignatureIdentity string `yaml:"update_signature_identity,omitempty"`
	UpdateSignatureIssuer   string `yaml:"update_signature_issuer,omitempty"`
	AllowUnverifiedUpdate   *bool  `yaml:"allow_unverified_update,omitempty"`
	// The three levers below switch bb, or part of it, off (ADR-100). See
	// Restrictions.
	DisableBB        *bool `yaml:"disable_bb,omitempty"`
	DisableMCPServer *bool `yaml:"disable_mcp_server,omitempty"`
	ReadOnly         *bool `yaml:"read_only,omitempty"`
	// ElicitationOptIn makes every `bb ai mcp serve` ask the person through
	// the client before each call of a tool that decides a merge, as
	// --elicitation-opt-in does (ADR-103). It can switch asking on, never off.
	ElicitationOptIn *bool `yaml:"mcp_elicitation_opt_in,omitempty"`
	// AIDisclosure decides for every `bb ai mcp serve` whether what an agent
	// writes ends with a line saying an AI agent wrote it (ADR-105): true
	// requires it, false switches it off, for an organisation that cannot
	// allow it.
	AIDisclosure *bool `yaml:"mcp_ai_disclosure,omitempty"`
}

type SystemConfigFile struct {
	DefaultHost             string                   `yaml:"default_host,omitempty"`
	ProjectKey              string                   `yaml:"project_key,omitempty"`
	Hosts                   map[string]StoredProfile `yaml:"hosts,omitempty"`
	InsecureSecrets         map[string]StoredSecret  `yaml:"insecure_secrets,omitempty"`
	RequireKeyring          *bool                    `yaml:"require_keyring,omitempty"`
	CAFile                  string                   `yaml:"ca_file,omitempty"`
	AllowedHosts            []string                 `yaml:"allowed_hosts,omitempty"`
	AllowInsecureSkipVerify *bool                    `yaml:"allow_insecure_skip_verify,omitempty"`
	DisableUpdate           *bool                    `yaml:"disable_update,omitempty"`
	UpdateBaseURL           string                   `yaml:"update_base_url,omitempty"`
	AllowHTTPUpdate         *bool                    `yaml:"allow_http_update,omitempty"`
	MCPAuditFile            string                   `yaml:"mcp_audit_file,omitempty"`
	UpdateTrustedRoot       string                   `yaml:"update_trusted_root,omitempty"`
	UpdateTUFURL            string                   `yaml:"update_tuf_url,omitempty"`
	UpdateSignatureIdentity string                   `yaml:"update_signature_identity,omitempty"`
	UpdateSignatureIssuer   string                   `yaml:"update_signature_issuer,omitempty"`
	AllowUnverifiedUpdate   *bool                    `yaml:"allow_unverified_update,omitempty"`
	DisableBB               *bool                    `yaml:"disable_bb,omitempty"`
	DisableMCPServer        *bool                    `yaml:"disable_mcp_server,omitempty"`
	ReadOnly                *bool                    `yaml:"read_only,omitempty"`
	ElicitationOptIn        *bool                    `yaml:"mcp_elicitation_opt_in,omitempty"`
	AIDisclosure            *bool                    `yaml:"mcp_ai_disclosure,omitempty"`
	Policies                *PolicyConfig            `yaml:"policies,omitempty"`
	Policy                  *PolicyConfig            `yaml:"policy,omitempty"`
}

func (sys SystemConfigFile) StoredConfig() StoredConfig {
	return StoredConfig{
		DefaultHost:     sys.DefaultHost,
		Hosts:           sys.Hosts,
		InsecureSecrets: sys.InsecureSecrets,
		UpdateBaseURL:   sys.UpdateBaseURL,
	}
}

func (sys SystemConfigFile) PolicyConfig() PolicyConfig {
	return PolicyConfig{
		RequireKeyring:          sys.RequireKeyring,
		CAFile:                  sys.CAFile,
		AllowedHosts:            sys.AllowedHosts,
		AllowInsecureSkipVerify: sys.AllowInsecureSkipVerify,
		DisableUpdate:           sys.DisableUpdate,
		UpdateBaseURL:           sys.UpdateBaseURL,
		AllowHTTPUpdate:         sys.AllowHTTPUpdate,
		MCPAuditFile:            sys.MCPAuditFile,
		UpdateTrustedRoot:       sys.UpdateTrustedRoot,
		UpdateTUFURL:            sys.UpdateTUFURL,
		UpdateSignatureIdentity: sys.UpdateSignatureIdentity,
		UpdateSignatureIssuer:   sys.UpdateSignatureIssuer,
		AllowUnverifiedUpdate:   sys.AllowUnverifiedUpdate,
		DisableBB:               sys.DisableBB,
		DisableMCPServer:        sys.DisableMCPServer,
		ReadOnly:                sys.ReadOnly,
		ElicitationOptIn:        sys.ElicitationOptIn,
		AIDisclosure:            sys.AIDisclosure,
	}
}

type WorkspaceConfigFile struct {
	ProjectKey string                   `yaml:"project_key,omitempty"`
	Hosts      map[string]StoredProfile `yaml:"hosts,omitempty"`
	// IgnoredDefaultHost is a default_host the file names. It is not read: a
	// workspace file arrives with a repository, and does not choose the
	// Bitbucket host (#770). It is kept to say so.
	IgnoredDefaultHost string `yaml:"-"`
}

// IgnoredSetting is a setting bb found and did not use, and the file it was in.
type IgnoredSetting struct {
	Name string
	Path string
}

// ChoosesHost reports whether the setting would have chosen the Bitbucket host,
// as bitbucket_url would on Windows.
func (setting IgnoredSetting) ChoosesHost() bool {
	return setting.Name == "default_host" || slices.ContainsFunc(hostChoosingVariables, func(name string) bool {
		return strings.EqualFold(name, setting.Name)
	})
}

// hostChoosingVariables decide which Bitbucket bb talks to: directly, or
// through the file it takes its default host from. A .env file is part of a
// repository, so it does not set them (#770).
var hostChoosingVariables = []string{"BITBUCKET_URL", "BB_CONFIG_PATH"}

// dotenvVariables are the variables a repository's .env sets: bb's own
// credentials, the repository context, and how bb waits, retries, logs and
// prompts. A .env arrives with a repository, so it sets nothing that decides
// where the person's token goes or what runs: not the host or the file that
// names it, TLS trust, a proxy, where updates come from, nor a variable git or
// the Go runtime reads (#770). A name is taken only as bb spells it, because
// Windows ignores case in variable names, and bitbucket_url set there would be
// BITBUCKET_URL.
var dotenvVariables = []string{
	"BITBUCKET_TOKEN", "BITBUCKET_USERNAME", "BITBUCKET_USER", "BITBUCKET_PASSWORD", "ADMIN_USER", "ADMIN_PASSWORD",
	"BITBUCKET_PROJECT_KEY", "BITBUCKET_REPO_SLUG", "BITBUCKET_VERSION_TARGET",
	"BB_REQUEST_TIMEOUT", "BB_RETRY_COUNT", "BB_RETRY_BACKOFF",
	"BB_WEBHOOK_SECRET", "BB_WEBHOOK_PASSWORD",
	"BB_LOG_LEVEL", "BB_LOG_FORMAT", "NO_COLOR",
	"BB_NO_PROMPT", "BB_NO_PROMPT_VARS",
	"BB_REQUIRE_KEYRING", "BB_DISABLE_UPDATE", "BB_FAIL_ON_DEPRECATION",
}

// refusedDotenvVariable reports whether a .env names one of bb's own settings
// that it does not take from there, which bb says rather than drops: the person
// may have meant it. Any other name is the project's, such as its own
// application's, and is left alone without a word.
func refusedDotenvVariable(name string) bool {
	upper := strings.ToUpper(name)
	return !slices.Contains(dotenvVariables, name) && (strings.HasPrefix(upper, "BB_") || strings.HasPrefix(upper, "BITBUCKET_"))
}

type StoredProfile struct {
	URL        string   `yaml:"url"`
	Aliases    []string `yaml:"aliases,omitempty"`
	Username   string   `yaml:"username,omitempty"`
	AuthMode   string   `yaml:"auth_mode,omitempty"`
	ClientCert string   `yaml:"client_cert,omitempty"`
	ClientKey  string   `yaml:"client_key,omitempty"`
}

type StoredSecret struct {
	Token    string `yaml:"token,omitempty"`
	Password string `yaml:"password,omitempty"`
}

type LoginInput struct {
	Host     string
	Aliases  []string
	Username string
	Password string
	Token    string
	// TokenOwner is the login name Bitbucket takes Token with over Basic
	// auth, stored as the profile's username for git's credential helper. It
	// is empty for a token whose owner is not a person (#801).
	TokenOwner string
	ClientCert string
	ClientKey  string
	SetDefault bool
	// RequireKeyring fails the login when the OS keyring cannot store the
	// secret, as BB_REQUIRE_KEYRING does, whatever AllowInsecureStorage says.
	RequireKeyring bool
	// AllowInsecureStorage puts the secret in the config file in plaintext when
	// the OS keyring cannot store it. Without it that login fails, so nobody
	// lands in plaintext without deciding to. A keyring requirement outranks it.
	AllowInsecureStorage bool
}

type LoginResult struct {
	Host                string
	Aliases             []string
	AuthMode            string
	UsedInsecureStorage bool
}

type ServerContext struct {
	Host      string
	Aliases   []string
	AuthMode  string
	Username  string
	IsDefault bool
}

type AliasMatch struct {
	Host     string
	Endpoint string
}

// Overrides are per-invocation values that outrank the environment when
// configuration is resolved, for flags like `bb api --host` and
// `bb ai mcp serve --host`.
//
// They exist so a command can target a specific instance without writing to the
// process environment. Setting BITBUCKET_URL or BITBUCKET_TOKEN to steer a load
// works, but it outlives the call: it retargets everything the process does
// afterwards, is inherited by any subprocess bb spawns, and is not safe to do
// from more than one goroutine. Passing the value down the call it belongs to
// has none of those failure modes.
type Overrides struct {
	// Host targets a specific Bitbucket instance, ahead of BITBUCKET_URL and
	// any configured default host.
	Host string
	// Token supplies the credential directly, ahead of BITBUCKET_TOKEN and any
	// stored credential.
	Token string
	// Username and Password supply a basic-auth credential directly, ahead of
	// BITBUCKET_USERNAME, BITBUCKET_USER, BITBUCKET_PASSWORD and the ADMIN_*
	// pair. Supplying both also suppresses an ambient BITBUCKET_TOKEN: naming a
	// user is naming who the call is as, and a token left in the environment
	// would silently make it somebody else.
	//
	// There is no flag behind these and there will not be one -- a password is
	// never a flag value (ADR-047). They exist so a caller that already holds a
	// credential can hand it over instead of publishing it to the process,
	// which is what the live suite needs to run as sixteen different restricted
	// users at once.
	Username string
	Password string
	// ProjectKey and RepoSlug carry a repository context resolved from the git
	// remote, ahead of BITBUCKET_PROJECT_KEY and BITBUCKET_REPO_SLUG.
	ProjectKey string
	RepoSlug   string

	// Runtime settings supplied by a flag.
	//
	// These are pointers because "not passed" and "passed empty" are different:
	// a flag left alone must let the environment keep its own precedence slot,
	// which is the layer ADR-021 describes and the implementation did not have.
	// They used to reach here by being written into BB_* with os.Setenv, which
	// destroyed the user's real value rather than outranking it for one
	// invocation.
	CAFile             *string
	InsecureSkipVerify *bool
	ClientCert         *string
	ClientKey          *string
	RequestTimeout     *string
	RetryCount         *int
	RetryBackoff       *string
}

// runtimeSetting names one setting in both spellings, so an error can blame the
// input the user actually used.
//
// A flag written into BB_* loses its origin, and validation then reports the
// environment variable: `bb --retry-count -5` said "BB_RETRY_COUNT must be
// greater than or equal to 0", sending the user to look for a variable they
// never set. ADR-073 asks for a message naming the flag; this is what lets one
// exist.
type runtimeSetting struct {
	environment string
	flag        string
}

var (
	settingCAFile             = runtimeSetting{"BB_CA_FILE", "--ca-file"}
	settingInsecureSkipVerify = runtimeSetting{"BB_INSECURE_SKIP_VERIFY", "--insecure-skip-verify"}
	settingClientCert         = runtimeSetting{"BB_CLIENT_CERT", "--client-cert"}
	settingClientKey          = runtimeSetting{"BB_CLIENT_KEY", "--client-key"}
	settingRequestTimeout     = runtimeSetting{"BB_REQUEST_TIMEOUT", "--request-timeout"}
	settingRetryCount         = runtimeSetting{"BB_RETRY_COUNT", "--retry-count"}
	settingRetryBackoff       = runtimeSetting{"BB_RETRY_BACKOFF", "--retry-backoff"}
	settingAllowHTTPUpdate    = runtimeSetting{"BB_ALLOW_HTTP_UPDATE", "--allow-http"}
)

// nameFor is nameOf against the sources this configuration was resolved from.
func (config AppConfig) nameFor(setting runtimeSetting) string {
	return nameOf(config.flagSourced, setting)
}

// LoadFromEnv resolves configuration from the environment and stored
// credentials, with nothing overridden.
func LoadFromEnv() (AppConfig, error) {
	return LoadWithOverrides(Overrides{})
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// LoadWithOverrides resolves configuration the same way LoadFromEnv does, with
// the given per-invocation values taking precedence.
func LoadWithOverrides(overrides Overrides) (AppConfig, error) {
	ignoredSettings := loadDotEnv()

	// flagSourced records which settings a flag supplied, so every message
	// below can name the input the user actually used rather than the variable
	// a flag was once written into.
	flagSourced := map[string]bool{}

	policy, err := LoadPolicy()
	if err != nil {
		return AppConfig{}, err
	}

	// A file bb cannot read is not the same as a file that is not there.
	//
	// These three used to discard the error, so a damaged config resolved as
	// an empty one: the user was told they were not logged in, and the remedy
	// that message prescribed -- auth login -- rewrote the file and deleted
	// every other host in it (#567). LoadStoredConfig already draws the
	// distinction, returning an empty config and no error when the file is
	// simply absent; only the caller threw the answer away.
	//
	// The system file is the sharper case. It carries the administrator's
	// policy, so ignoring a broken one silently means the controls do not
	// apply and nobody is told -- a policy that can be switched off by
	// corrupting the file is not a policy.
	sysConfig, err := LoadSystemConfig()
	if err != nil {
		return AppConfig{}, unreadableConfig(SystemConfigPath, "system configuration", err)
	}

	workspaceConfig, err := LoadWorkspaceConfig()
	if err != nil {
		return AppConfig{}, unreadableConfig(WorkspaceConfigPath, "workspace configuration", err)
	}
	if workspaceConfig.IgnoredDefaultHost != "" {
		path, _ := WorkspaceConfigPath()
		ignoredSettings = append(ignoredSettings, IgnoredSetting{Name: "default_host", Path: path})
	}

	// BB_DISABLE_STORED_CONFIG promises the stored file is ignored entirely, so
	// it is not read at all. Reading it anyway made a damaged file on a shared
	// CI runner fail every run the variable exists to isolate from it.
	var storedConfig StoredConfig
	if os.Getenv("BB_DISABLE_STORED_CONFIG") != "1" {
		storedConfig, err = LoadStoredConfig()
		if err != nil {
			return AppConfig{}, err
		}
	}

	tlsSettings, err := resolveTLSSettings(policy, overrides, flagSourced)
	if err != nil {
		return AppConfig{}, err
	}

	requestTimeout, err := resolveDuration(flagSourced, settingRequestTimeout, overrides.RequestTimeout, defaultRequestTimeout)
	if err != nil {
		return AppConfig{}, apperrors.New(apperrors.KindValidation,
			nameOf(flagSourced, settingRequestTimeout)+" must be a valid duration (example: 20s)", err)
	}

	retryCount, err := resolveInt(flagSourced, settingRetryCount, overrides.RetryCount, defaultRetryCount)
	if err != nil {
		return AppConfig{}, apperrors.New(apperrors.KindValidation,
			nameOf(flagSourced, settingRetryCount)+" must be a non-negative integer", err)
	}

	retryBackoff, err := resolveDuration(flagSourced, settingRetryBackoff, overrides.RetryBackoff, defaultRetryBackoff)
	if err != nil {
		return AppConfig{}, apperrors.New(apperrors.KindValidation,
			nameOf(flagSourced, settingRetryBackoff)+" must be a valid duration (example: 250ms)", err)
	}

	rawLogLevel := strings.TrimSpace(os.Getenv("BB_LOG_LEVEL"))
	rawLogFormat := strings.TrimSpace(os.Getenv("BB_LOG_FORMAT"))
	diagnosticsEnabled := rawLogLevel != "" || rawLogFormat != ""

	logLevel := envOrDefault("BB_LOG_LEVEL", defaultLogLevel)
	if _, err := diagnostics.ParseLevel(logLevel); err != nil {
		return AppConfig{}, apperrors.New(apperrors.KindValidation, "BB_LOG_LEVEL must be one of: error,warn,info,debug", err)
	}

	logFormat := envOrDefault("BB_LOG_FORMAT", defaultLogFormat)
	if _, err := diagnostics.ParseFormat(logFormat); err != nil {
		return AppConfig{}, apperrors.New(apperrors.KindValidation, "BB_LOG_FORMAT must be one of: text,jsonl", err)
	}

	envHost := strings.TrimSpace(os.Getenv("BITBUCKET_URL"))
	if hostOverride := strings.TrimSpace(overrides.Host); hostOverride != "" {
		envHost = hostOverride
	}
	resolvedURL := ""
	if envHost != "" {
		resolvedURL = normalizeURL(envHost)
	} else if storedConfig.DefaultHost != "" {
		// A workspace file's hosts do not resolve the name either: they would
		// choose the URL behind it.
		resolvedURL = resolveDefaultHostURL(storedConfig.DefaultHost, storedConfig.Hosts, sysConfig.Hosts)
	} else if sysConfig.DefaultHost != "" {
		resolvedURL = resolveDefaultHostURL(sysConfig.DefaultHost, sysConfig.Hosts, storedConfig.Hosts)
	}
	if resolvedURL == "" {
		message := "no Bitbucket host configured: set BITBUCKET_URL or run 'bb auth login <host>'"
		for _, ignored := range ignoredSettings {
			if ignored.ChoosesHost() {
				message += fmt.Sprintf("; %s in %s was not used, because a repository's files do not choose the host", ignored.Name, ignored.Path)
			}
		}
		return AppConfig{}, apperrors.New(apperrors.KindValidation, message, nil)
	}

	if len(policy.AllowedHosts) > 0 && !IsHostAllowed(resolvedURL, policy.AllowedHosts) {
		return AppConfig{}, apperrors.New(
			apperrors.KindAuthorization,
			fmt.Sprintf("host %q is not permitted by administrative policy; allowed hosts: %s", resolvedURL, strings.Join(policy.AllowedHosts, ", ")),
			nil,
		)
	}

	// An inferred repository context outranks the environment for this
	// invocation, the same way a flag does. It used to arrive as the variable,
	// because inference wrote it there.
	projectKey := firstNonEmpty(strings.TrimSpace(overrides.ProjectKey), envOrDefault("BITBUCKET_PROJECT_KEY", ""))
	if projectKey == "" {
		projectKey = workspaceConfig.ProjectKey
	}
	if projectKey == "" {
		projectKey = defaultProjectKey
	}

	config := AppConfig{
		BitbucketURL:           resolvedURL,
		BitbucketVersionTarget: envOrDefault("BITBUCKET_VERSION_TARGET", defaultBitbucketVersionTarget),
		ProjectKey:             projectKey,
		RepoSlug:               firstNonEmpty(strings.TrimSpace(overrides.RepoSlug), envOrDefault("BITBUCKET_REPO_SLUG", "")),
		BitbucketToken:         firstNonEmpty(strings.TrimSpace(overrides.Token), suppliedCredentialToken(overrides)),
		BitbucketUsername:      firstNonEmpty(strings.TrimSpace(overrides.Username), envOrDefault("BITBUCKET_USERNAME", envOrDefault("BITBUCKET_USER", envOrDefault("ADMIN_USER", "")))),
		BitbucketPassword:      firstNonEmpty(strings.TrimSpace(overrides.Password), envOrDefault("BITBUCKET_PASSWORD", envOrDefault("ADMIN_PASSWORD", ""))),
		CAFile:                 tlsSettings.CAFile,
		InsecureSkipVerify:     tlsSettings.InsecureSkipVerify,
		ClientCertFile:         tlsSettings.ClientCertFile,
		ClientKeyFile:          tlsSettings.ClientKeyFile,
		RequestTimeout:         requestTimeout,
		RetryCount:             retryCount,
		RetryBackoff:           retryBackoff,
		LogLevel:               strings.ToLower(strings.TrimSpace(logLevel)),
		LogFormat:              strings.ToLower(strings.TrimSpace(logFormat)),
		DiagnosticsEnabled:     diagnosticsEnabled,
		AuthSource:             "env/default",
		IgnoredSettings:        ignoredSettings,
		flagSourced:            flagSourced,
	}

	if os.Getenv("BB_DISABLE_STORED_CONFIG") != "1" {
		// Strict: a credential is released only to the host it was stored for.
		//
		// resolveStoredCredentials falls back to the default host's credential
		// when nothing matches, and the host is decided by inputs an attacker
		// reaches: a .env file in any parent directory, a cloned repository's
		// .bb/config.yaml, `bb api http://elsewhere/...`, or --host on an MCP
		// server a prompt-injected agent drives. Any of those took the token
		// stored for the user's own Bitbucket and sent it there.
		//
		// bb auth git-credential already answers a host it has nothing for with
		// silence; this is the same rule on the path every other command takes.
		// Aliases, and a host stored over http asked for over https, still
		// match, because matchStoredHost resolves those before the fallback
		// was ever reached.
		stored, foundStored := resolveStoredCredentialsStrict(storedConfig, config.BitbucketURL)
		if !foundStored && len(workspaceConfig.Hosts) > 0 {
			stored, foundStored = resolveWorkspaceProfile(workspaceConfig.Hosts, config.BitbucketURL)
		}
		if !foundStored && len(sysConfig.Hosts) > 0 {
			stored, foundStored = resolveStoredCredentialsStrict(sysConfig.StoredConfig(), config.BitbucketURL)
		}
		if foundStored {
			adoptedStoredSecret := false

			if config.BitbucketUsername == "" && stored.BitbucketUsername != "" {
				config.BitbucketUsername = stored.BitbucketUsername
			}
			if config.BitbucketToken == "" && stored.BitbucketToken != "" {
				config.BitbucketToken = stored.BitbucketToken
				adoptedStoredSecret = true
			}
			if config.BitbucketPassword == "" && stored.BitbucketPassword != "" {
				config.BitbucketPassword = stored.BitbucketPassword
				adoptedStoredSecret = true
			}
			if config.ClientCertFile == "" && stored.ClientCertFile != "" {
				config.ClientCertFile = stored.ClientCertFile
			}
			if config.ClientKeyFile == "" && stored.ClientKeyFile != "" {
				config.ClientKeyFile = stored.ClientKeyFile
			}
			if config.BitbucketToken != "" || (config.BitbucketUsername != "" && config.BitbucketPassword != "") {
				config.AuthSource = "stored"
			}

			// Tracks the secret actually in use, not the label on AuthSource.
			config.UsedInsecureStorage = adoptedStoredSecret && stored.UsedInsecureStorage
		}

		if os.Getenv("BITBUCKET_TOKEN") != "" || os.Getenv("BITBUCKET_USERNAME") != "" || os.Getenv("BITBUCKET_USER") != "" || os.Getenv("BITBUCKET_PASSWORD") != "" || os.Getenv("ADMIN_USER") != "" || os.Getenv("ADMIN_PASSWORD") != "" {
			config.AuthSource = "env"
		}
	}

	if config.UsedInsecureStorage {
		if err := refuseStoredPlaintext("stored credentials for this host are held in the plaintext config fallback and keyring-backed storage is required; run 'bb auth login <host>' again with a working keyring, or supply BITBUCKET_TOKEN instead"); err != nil {
			return AppConfig{}, err
		}
	}

	if err := config.Validate(); err != nil {
		return AppConfig{}, err
	}

	return config, nil
}

// loadDotEnv applies the .env files from the working directory up to the
// repository root, nearest first, without overriding a variable already set,
// and only dotenvVariables. It returns the settings of bb's own it found and
// left unset.
func loadDotEnv() []IgnoredSetting {
	ignored := []IgnoredSetting{}
	for _, candidate := range dotenvCandidates() {
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		values, err := godotenv.Read(candidate)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(values))
		for name := range values {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if _, set := os.LookupEnv(name); set {
				continue
			}
			if !slices.Contains(dotenvVariables, name) {
				if refusedDotenvVariable(name) {
					ignored = append(ignored, IgnoredSetting{Name: name, Path: candidate})
				}
				continue
			}
			_ = os.Setenv(name, values[name])
		}
	}

	return ignored
}

func dotenvCandidates() []string {
	cwd, err := os.Getwd()
	if err != nil {
		return []string{".env"}
	}

	searchRoot := cwd
	if detected, found := findRepositoryRoot(cwd); found {
		searchRoot = detected
	}

	candidates := make([]string, 0)
	seen := map[string]struct{}{}
	for directory := cwd; ; directory = filepath.Dir(directory) {
		candidate := filepath.Join(directory, ".env")
		if _, ok := seen[candidate]; !ok {
			seen[candidate] = struct{}{}
			candidates = append(candidates, candidate)
		}

		parent := filepath.Dir(directory)
		if parent == directory || directory == searchRoot {
			break
		}
	}

	return candidates
}

func findRepositoryRoot(startDirectory string) (string, bool) {
	for directory := filepath.Clean(startDirectory); ; directory = filepath.Dir(directory) {
		if hasRepositoryMarker(directory) {
			return directory, true
		}

		parent := filepath.Dir(directory)
		if parent == directory {
			return "", false
		}
	}
}

func hasRepositoryMarker(directory string) bool {
	goModPath := filepath.Join(directory, "go.mod")
	if info, err := os.Stat(goModPath); err == nil && !info.IsDir() {
		return true
	}

	gitPath := filepath.Join(directory, ".git")
	if _, err := os.Stat(gitPath); err == nil {
		return true
	}

	return false
}

func resolveDefaultHostURL(defaultHost string, hostMaps ...map[string]StoredProfile) string {
	for _, hosts := range hostMaps {
		if profile, ok := hosts[defaultHost]; ok && profile.URL != "" {
			return normalizeURL(profile.URL)
		}
	}
	if strings.HasPrefix(defaultHost, "http://") || strings.HasPrefix(defaultHost, "https://") {
		return normalizeURL(defaultHost)
	}
	return ""
}

func SaveLogin(input LoginInput) (LoginResult, error) {
	host := normalizeURL(strings.TrimSpace(input.Host))
	if host == "" {
		return LoginResult{}, apperrors.New(apperrors.KindValidation, "host is required", nil)
	}

	policy, err := LoadPolicy()
	if err != nil {
		return LoginResult{}, err
	}
	if len(policy.AllowedHosts) > 0 && !IsHostAllowed(host, policy.AllowedHosts) {
		return LoginResult{}, apperrors.New(
			apperrors.KindAuthorization,
			fmt.Sprintf("host %q is not permitted by administrative policy; allowed hosts: %s", host, strings.Join(policy.AllowedHosts, ", ")),
			nil,
		)
	}

	aliases, err := normalizeAliases(input.Aliases)
	if err != nil {
		return LoginResult{}, err
	}

	hasToken := strings.TrimSpace(input.Token) != ""
	hasBasic := strings.TrimSpace(input.Username) != "" || strings.TrimSpace(input.Password) != ""
	if hasToken == hasBasic {
		return LoginResult{}, apperrors.New(apperrors.KindValidation,
			// Naming the flags, because the ones a reader would guess from the
			// old wording -- --token and --password -- were retired in v4 and
			// do not exist (#587).
			"no credential given. Pass a token with --token-stdin, or a username with --username and its password with --password-stdin",
			nil)
	}
	if hasBasic && (strings.TrimSpace(input.Username) == "" || strings.TrimSpace(input.Password) == "") {
		return LoginResult{}, apperrors.New(apperrors.KindValidation, "username and password must be provided together", nil)
	}

	// Refuse rather than rewrite. This is where the file was destroyed: the
	// error was discarded, the damaged config resolved as an empty one, and
	// the new host was written into it -- so a login prescribed by a
	// misdiagnosis deleted every host the file already held (#567).
	//
	// There is deliberately no --force. A flag that overwrites a file bb could
	// not read is the same hazard with a longer name.
	stored, err := LoadStoredConfig()
	if err != nil {
		return LoginResult{}, err
	}
	if stored.Hosts == nil {
		stored.Hosts = map[string]StoredProfile{}
	}
	if stored.InsecureSecrets == nil {
		stored.InsecureSecrets = map[string]StoredSecret{}
	}

	key := hostKey(host)

	// The config file is still keyed by host: that map lives inside one file,
	// so a host names one profile in it. The credential store is shared by
	// every config file on the machine, which is why its key carries the file
	// as well (#587).
	// The key digests the config file's resolved directory, which has to exist
	// for this login to resolve it the way every later read will.
	if path, pathErr := ConfigPath(); pathErr == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	secretKey := credentialKey(host)

	// Aliases are host-recognition config, not credentials: re-authenticating
	// against a host should not discard the ones already stored. Discovery
	// cannot find every alias, so an alias added by hand would otherwise be lost
	// on the next login -- silently, and only noticed later when repository
	// inference stops recognising a remote.
	aliases = mergeAliases(normalizeStoredAliases(stored.Hosts[key].Aliases), aliases)

	if err := ensureAliasOwnership(stored, key, aliases); err != nil {
		return LoginResult{}, err
	}

	existingProfile := stored.Hosts[key]
	profile := StoredProfile{
		URL:        host,
		Aliases:    aliases,
		ClientCert: existingProfile.ClientCert,
		ClientKey:  existingProfile.ClientKey,
	}
	if trimmed := strings.TrimSpace(input.ClientCert); trimmed != "" {
		profile.ClientCert = trimmed
	}
	if trimmed := strings.TrimSpace(input.ClientKey); trimmed != "" {
		profile.ClientKey = trimmed
	}
	result := LoginResult{Host: host, Aliases: append([]string{}, aliases...)}

	if hasToken {
		profile.AuthMode = "token"
		profile.Username = strings.TrimSpace(input.TokenOwner)
		result.AuthMode = "token"
	} else {
		profile.AuthMode = "basic"
		profile.Username = strings.TrimSpace(input.Username)
		result.AuthMode = "basic"
	}

	requireKeyring, err := requireKeyringPolicy(input.RequireKeyring)
	if err != nil {
		return LoginResult{}, err
	}

	insecure := StoredSecret{}
	if hasToken {
		if keyringErr := keyringSet(keyringServiceName, secretKey+":token", strings.TrimSpace(input.Token)); keyringErr != nil {
			if err := plaintextRefusal(requireKeyring, input.AllowInsecureStorage, keyringErr); err != nil {
				return LoginResult{}, err
			}
			insecure.Token = strings.TrimSpace(input.Token)
			result.UsedInsecureStorage = true
		}
		_ = keyringDelete(keyringServiceName, secretKey+":password")
	} else {
		if keyringErr := keyringSet(keyringServiceName, secretKey+":password", strings.TrimSpace(input.Password)); keyringErr != nil {
			if err := plaintextRefusal(requireKeyring, input.AllowInsecureStorage, keyringErr); err != nil {
				return LoginResult{}, err
			}
			insecure.Password = strings.TrimSpace(input.Password)
			result.UsedInsecureStorage = true
		}
		_ = keyringDelete(keyringServiceName, secretKey+":token")
	}

	if insecure.Token != "" || insecure.Password != "" {
		stored.InsecureSecrets[key] = insecure
	} else {
		delete(stored.InsecureSecrets, key)
	}

	stored.Hosts[key] = profile
	if input.SetDefault || stored.DefaultHost == "" {
		stored.DefaultHost = key
	}

	if err := SaveStoredConfig(stored); err != nil {
		return LoginResult{}, err
	}

	return result, nil
}

func SetHostAliases(host string, aliases []string) ([]string, error) {
	trimmedHost := strings.TrimSpace(host)
	if trimmedHost == "" {
		return nil, apperrors.New(apperrors.KindValidation, "host is required", nil)
	}

	normalizedAliases, err := normalizeAliases(aliases)
	if err != nil {
		return nil, err
	}

	stored, err := LoadStoredConfig()
	if err != nil {
		return nil, err
	}

	key := hostKey(trimmedHost)
	profile, ok := stored.Hosts[key]
	if !ok {
		return nil, apperrors.New(apperrors.KindNotFound, fmt.Sprintf("no stored server context for %s", normalizeURL(trimmedHost)), nil)
	}

	if err := ensureAliasOwnership(stored, key, normalizedAliases); err != nil {
		return nil, err
	}

	profile.Aliases = normalizedAliases
	stored.Hosts[key] = profile
	if err := SaveStoredConfig(stored); err != nil {
		return nil, err
	}

	return append([]string{}, normalizedAliases...), nil
}

func AddHostAliases(host string, aliases []string) ([]string, string, error) {
	trimmedHost := strings.TrimSpace(host)
	if trimmedHost == "" {
		return nil, "", apperrors.New(apperrors.KindValidation, "host is required", nil)
	}

	normalizedAliases, err := normalizeAliases(aliases)
	if err != nil {
		return nil, "", err
	}

	stored, err := LoadStoredConfig()
	if err != nil {
		return nil, "", err
	}

	key := hostKey(trimmedHost)
	profile, ok := stored.Hosts[key]
	if !ok {
		return nil, "", apperrors.New(apperrors.KindNotFound, fmt.Sprintf("no stored server context for %s", normalizeURL(trimmedHost)), nil)
	}

	merged := append([]string{}, normalizeStoredAliases(profile.Aliases)...)
	seen := map[string]struct{}{}
	for _, existing := range merged {
		seen[existing] = struct{}{}
	}
	for _, alias := range normalizedAliases {
		if _, exists := seen[alias]; exists {
			continue
		}
		seen[alias] = struct{}{}
		merged = append(merged, alias)
	}

	if err := ensureAliasOwnership(stored, key, merged); err != nil {
		return nil, "", err
	}

	profile.Aliases = merged
	stored.Hosts[key] = profile
	if err := SaveStoredConfig(stored); err != nil {
		return nil, "", err
	}

	return append([]string{}, merged...), normalizeURL(profile.URL), nil
}

func RemoveHostAlias(host string, alias string) ([]string, string, error) {
	trimmedHost := strings.TrimSpace(host)
	if trimmedHost == "" {
		return nil, "", apperrors.New(apperrors.KindValidation, "host is required", nil)
	}

	normalizedAlias, err := normalizeAlias(alias)
	if err != nil {
		return nil, "", err
	}

	stored, err := LoadStoredConfig()
	if err != nil {
		return nil, "", err
	}

	key := hostKey(trimmedHost)
	profile, ok := stored.Hosts[key]
	if !ok {
		return nil, "", apperrors.New(apperrors.KindNotFound, fmt.Sprintf("no stored server context for %s", normalizeURL(trimmedHost)), nil)
	}

	updated := make([]string, 0, len(profile.Aliases))
	removed := false
	for _, existing := range normalizeStoredAliases(profile.Aliases) {
		if existing == normalizedAlias {
			removed = true
			continue
		}
		updated = append(updated, existing)
	}
	if !removed {
		return nil, "", apperrors.New(apperrors.KindNotFound, fmt.Sprintf("alias %s is not configured for %s", normalizedAlias, normalizeURL(trimmedHost)), nil)
	}

	profile.Aliases = updated
	stored.Hosts[key] = profile
	if err := SaveStoredConfig(stored); err != nil {
		return nil, "", err
	}

	return append([]string{}, updated...), normalizeURL(profile.URL), nil
}

func ListHostAliases(host string) ([]string, string, error) {
	trimmedHost := strings.TrimSpace(host)
	if trimmedHost == "" {
		return nil, "", apperrors.New(apperrors.KindValidation, "host is required", nil)
	}

	stored, err := LoadStoredConfig()
	if err != nil {
		return nil, "", err
	}

	key := hostKey(trimmedHost)
	profile, ok := stored.Hosts[key]
	if !ok {
		return nil, "", apperrors.New(apperrors.KindNotFound, fmt.Sprintf("no stored server context for %s", normalizeURL(trimmedHost)), nil)
	}

	return append([]string{}, normalizeStoredAliases(profile.Aliases)...), normalizeURL(profile.URL), nil
}

func MatchStoredHost(host string) (AliasMatch, bool, error) {
	stored, err := LoadStoredConfig()
	if err != nil {
		return AliasMatch{}, false, err
	}

	return resolveStoredHostAlias(stored, host)
}

func Logout(host string) error {
	// Refused as a login is, for the same reason: this reads the file, drops
	// one host and writes the rest back, so a damaged file read as empty was
	// written back as empty and every host was gone (#567).
	stored, err := LoadStoredConfig()
	if err != nil {
		return err
	}
	hostURL := normalizeURL(strings.TrimSpace(host))
	if hostURL == "" {
		if stored.DefaultHost == "" {
			return apperrors.New(apperrors.KindNotFound, "no stored host to logout", nil)
		}
		hostURL = stored.DefaultHost
	}

	key := hostKey(hostURL)
	scoped := credentialKey(hostURL)

	// The host-only entries answer only for a config with none of its own
	// (storedSecrets), so they are this config's to delete only then. Deleting
	// them every time logged out each other config still reading them -- the
	// eviction #587 was about, moved from login to logout.
	ownsHostOnlyEntries := keyringValue(scoped, "token") == "" && keyringValue(scoped, "password") == ""

	_ = keyringDelete(keyringServiceName, scoped+":token")
	_ = keyringDelete(keyringServiceName, scoped+":password")
	if ownsHostOnlyEntries {
		_ = keyringDelete(keyringServiceName, key+":token")
		_ = keyringDelete(keyringServiceName, key+":password")
	}

	delete(stored.Hosts, key)
	delete(stored.InsecureSecrets, key)
	if stored.DefaultHost == key {
		stored.DefaultHost = ""
		for next := range stored.Hosts {
			stored.DefaultHost = next
			break
		}
	}

	return SaveStoredConfig(stored)
}

func ListServerContexts() ([]ServerContext, error) {
	stored, err := LoadStoredConfig()
	if err != nil {
		return nil, err
	}

	contexts := make([]ServerContext, 0, len(stored.Hosts))
	for key, profile := range stored.Hosts {
		mode := strings.TrimSpace(profile.AuthMode)
		if mode == "" {
			mode = "none"
		}

		contexts = append(contexts, ServerContext{
			Host:      normalizeURL(profile.URL),
			Aliases:   append([]string{}, normalizeStoredAliases(profile.Aliases)...),
			AuthMode:  mode,
			Username:  strings.TrimSpace(profile.Username),
			IsDefault: key == stored.DefaultHost,
		})
	}

	sort.SliceStable(contexts, func(left, right int) bool {
		if contexts[left].IsDefault != contexts[right].IsDefault {
			return contexts[left].IsDefault
		}
		return contexts[left].Host < contexts[right].Host
	})

	return contexts, nil
}

func SetDefaultHost(host string) (string, error) {
	trimmedHost := strings.TrimSpace(host)
	if trimmedHost == "" {
		return "", apperrors.New(apperrors.KindValidation, "host is required", nil)
	}

	stored, err := LoadStoredConfig()
	if err != nil {
		return "", err
	}

	key := hostKey(trimmedHost)
	profile, ok := stored.Hosts[key]
	if !ok {
		return "", apperrors.New(apperrors.KindNotFound, fmt.Sprintf("no stored server context for %s", normalizeURL(trimmedHost)), nil)
	}

	stored.DefaultHost = key
	if err := SaveStoredConfig(stored); err != nil {
		return "", err
	}

	return normalizeURL(profile.URL), nil
}

// LoadStoredConfig reads the user's stored configuration.
//
// A file that is absent is an empty configuration. So is a location that
// cannot be worked out at all -- no %AppData%, no $HOME -- because there is
// no file there bb could have misread; saving still fails, where there is
// somewhere to write. A file that exists and cannot be read is an error that
// names it, for every caller: the alias and server commands returned the bare
// parse error, which said what was wrong and not where (#567).
func LoadStoredConfig() (StoredConfig, error) {
	empty := StoredConfig{Hosts: map[string]StoredProfile{}, InsecureSecrets: map[string]StoredSecret{}}

	path, err := ConfigPath()
	if err != nil {
		return empty, nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return empty, nil
		}
		return StoredConfig{}, unreadableConfig(ConfigPath, "stored configuration", err)
	}

	if err := ValidateConfigYAML(raw); err != nil {
		return StoredConfig{}, unreadableConfig(ConfigPath, "stored configuration", err)
	}

	var stored StoredConfig
	if err := yaml.Unmarshal(raw, &stored); err != nil {
		return StoredConfig{}, unreadableConfig(ConfigPath, "stored configuration", err)
	}
	if stored.Hosts == nil {
		stored.Hosts = map[string]StoredProfile{}
	}
	if stored.InsecureSecrets == nil {
		stored.InsecureSecrets = map[string]StoredSecret{}
	}

	return stored, nil
}

func SaveStoredConfig(stored StoredConfig) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	encoded, err := yaml.Marshal(stored)
	if err != nil {
		return err
	}

	return writeFileAtomically(path, encoded)
}

// writeFileAtomically replaces a file so that a reader sees the old contents
// or the new ones and never a mixture.
//
// os.WriteFile truncates first and writes after. A crash between the two, or
// a second bb reading in that gap, found an empty file -- which is a valid
// empty configuration, so it read as "no hosts" without a word, and the next
// login or logout wrote that back (#567). Writing beside the file and renaming
// over it closes the gap. A symlink is followed rather than replaced, so a
// config kept elsewhere and linked into place stays linked.
func writeFileAtomically(path string, contents []byte) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}

	// CreateTemp opens the file 0600, the mode the config is written with.
	temporary, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}

	_, writeErr := temporary.Write(contents)
	if err := errors.Join(writeErr, temporary.Sync(), temporary.Close()); err != nil {
		_ = os.Remove(temporary.Name())
		return err
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		_ = os.Remove(temporary.Name())
		return err
	}

	return nil
}

func ConfigPath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("BB_CONFIG_PATH")); custom != "" {
		return custom, nil
	}

	baseDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(baseDir, "bb", "config.yaml"), nil
}

// SystemConfigPath returns the machine-level configuration file, the one that
// carries administrative policy.
//
// BB_SYSTEM_CONFIG_PATH redirects it under `go test` and nowhere else. Outside a
// test, the environment is precisely what this tier exists to outrank: a
// released binary that honoured the variable would let anyone able to set one in
// a user's shell replace the entire policy tier with a file of their own, and
// with it require_keyring, allowed_hosts, allow_insecure_skip_verify, the
// mandated ca_file and disable_update. Windows registry policy was never
// affected, because it is merged from HKLM after the file.
//
// Automation that needs different policy writes the real path instead — in a
// container image that is one line at build time.
func SystemConfigPath() (string, error) {
	return systemConfigPath(os.Getenv("BB_SYSTEM_CONFIG_PATH"), testing.Testing())
}

func systemConfigPath(pathOverride string, overrideAllowed bool) (string, error) {
	if custom := strings.TrimSpace(pathOverride); custom != "" && overrideAllowed {
		return custom, nil
	}

	return machineConfigPath(), nil
}

func WorkspaceConfigPath() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("BB_WORKSPACE_CONFIG_PATH")); custom != "" {
		return custom, nil
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}

	searchRoot := cwd
	if detected, found := findRepositoryRoot(cwd); found {
		searchRoot = detected
	}

	for directory := cwd; ; directory = filepath.Dir(directory) {
		candidate := filepath.Join(directory, ".bb", "config.yaml")
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			return candidate, nil
		}

		parent := filepath.Dir(directory)
		if parent == directory || directory == searchRoot {
			break
		}
	}

	return "", nil
}

func LoadSystemConfig() (SystemConfigFile, error) {
	path, err := SystemConfigPath()
	if err != nil {
		return SystemConfigFile{}, err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return SystemConfigFile{
				Hosts:           map[string]StoredProfile{},
				InsecureSecrets: map[string]StoredSecret{},
			}, nil
		}
		return SystemConfigFile{}, err
	}

	if err := ValidateConfigYAML(raw); err != nil {
		return SystemConfigFile{}, err
	}

	var sys SystemConfigFile
	if err := yaml.Unmarshal(raw, &sys); err != nil {
		return SystemConfigFile{}, err
	}
	if sys.Hosts == nil {
		sys.Hosts = map[string]StoredProfile{}
	}
	if sys.InsecureSecrets == nil {
		sys.InsecureSecrets = map[string]StoredSecret{}
	}

	return sys, nil
}

func LoadWorkspaceConfig() (WorkspaceConfigFile, error) {
	path, err := WorkspaceConfigPath()
	if err != nil || path == "" {
		return WorkspaceConfigFile{Hosts: map[string]StoredProfile{}}, err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return WorkspaceConfigFile{Hosts: map[string]StoredProfile{}}, nil
		}
		return WorkspaceConfigFile{Hosts: map[string]StoredProfile{}}, err
	}

	if err := ValidateConfigYAML(raw); err != nil {
		return WorkspaceConfigFile{Hosts: map[string]StoredProfile{}}, err
	}

	var ws WorkspaceConfigFile
	if err := yaml.Unmarshal(raw, &ws); err != nil {
		return WorkspaceConfigFile{Hosts: map[string]StoredProfile{}}, err
	}
	var named struct {
		DefaultHost string `yaml:"default_host"`
	}
	if err := yaml.Unmarshal(raw, &named); err == nil {
		ws.IgnoredDefaultHost = strings.TrimSpace(named.DefaultHost)
	}
	if ws.Hosts == nil {
		ws.Hosts = map[string]StoredProfile{}
	}

	return ws, nil
}

func LoadPolicy() (PolicyConfig, error) {
	// The policy is read before anything else, so a damaged system file
	// surfaces here rather than at the load below. It already failed closed;
	// what it did not do was say which file (#567).
	sys, err := LoadSystemConfig()
	if err != nil {
		return PolicyConfig{}, unreadableConfig(SystemConfigPath, "system configuration", err)
	}

	return effectivePolicy(sys, loadPlatformPolicy()), nil
}

func mergePolicy(target *PolicyConfig, source PolicyConfig) {
	if source.RequireKeyring != nil {
		target.RequireKeyring = source.RequireKeyring
	}
	if strings.TrimSpace(source.CAFile) != "" {
		target.CAFile = strings.TrimSpace(source.CAFile)
	}
	if len(source.AllowedHosts) > 0 {
		target.AllowedHosts = source.AllowedHosts
	}
	if source.AllowInsecureSkipVerify != nil {
		target.AllowInsecureSkipVerify = source.AllowInsecureSkipVerify
	}
	if source.DisableUpdate != nil {
		target.DisableUpdate = source.DisableUpdate
	}
	if strings.TrimSpace(source.UpdateBaseURL) != "" {
		target.UpdateBaseURL = strings.TrimSpace(source.UpdateBaseURL)
	}
	if source.AllowHTTPUpdate != nil {
		target.AllowHTTPUpdate = source.AllowHTTPUpdate
	}
	if strings.TrimSpace(source.MCPAuditFile) != "" {
		target.MCPAuditFile = strings.TrimSpace(source.MCPAuditFile)
	}
	if strings.TrimSpace(source.UpdateTrustedRoot) != "" {
		target.UpdateTrustedRoot = strings.TrimSpace(source.UpdateTrustedRoot)
	}
	if strings.TrimSpace(source.UpdateTUFURL) != "" {
		target.UpdateTUFURL = strings.TrimSpace(source.UpdateTUFURL)
	}
	if strings.TrimSpace(source.UpdateSignatureIdentity) != "" {
		target.UpdateSignatureIdentity = strings.TrimSpace(source.UpdateSignatureIdentity)
	}
	if strings.TrimSpace(source.UpdateSignatureIssuer) != "" {
		target.UpdateSignatureIssuer = strings.TrimSpace(source.UpdateSignatureIssuer)
	}
	if source.AllowUnverifiedUpdate != nil {
		target.AllowUnverifiedUpdate = source.AllowUnverifiedUpdate
	}
	if source.DisableBB != nil {
		target.DisableBB = source.DisableBB
	}
	if source.DisableMCPServer != nil {
		target.DisableMCPServer = source.DisableMCPServer
	}
	if source.ReadOnly != nil {
		target.ReadOnly = source.ReadOnly
	}
	if source.ElicitationOptIn != nil {
		target.ElicitationOptIn = source.ElicitationOptIn
	}
	if source.AIDisclosure != nil {
		target.AIDisclosure = source.AIDisclosure
	}
}

// Restrictions are the policy levers that switch bb, or part of it, off
// (ADR-100). Administrative policy alone sets them: the system configuration
// file, and on Windows the registry. No flag or environment variable lifts
// one, since the person the policy restricts is the one who sets those.
type Restrictions struct {
	// DisableBB refuses every command, so a copy of bb somebody installed
	// themselves cannot be used. What contacts nothing and changes nothing
	// stays, so a person can see why and a package manager can still install
	// bb: help, --describe, --version, bb doctor and the completion scripts.
	DisableBB bool
	// DisableMCPServer refuses bb ai mcp serve, and leaves the rest of bb
	// alone.
	DisableMCPServer bool
	// ReadOnly refuses every command that changes something in Bitbucket, and
	// bb ai mcp serve offers only the tools that read. Reads, previews and
	// changes to this machine still run.
	ReadOnly bool
}

// LoadRestrictions reads the levers. A system configuration bb cannot read is
// an error, which refuses whatever asked: the file may carry a lever, and
// making it unreadable must not lift one.
func LoadRestrictions() (Restrictions, error) {
	policy, err := LoadPolicy()
	if err != nil {
		return Restrictions{}, err
	}

	return Restrictions{
		DisableBB:        policy.DisableBB != nil && *policy.DisableBB,
		DisableMCPServer: policy.DisableMCPServer != nil && *policy.DisableMCPServer,
		ReadOnly:         policy.ReadOnly != nil && *policy.ReadOnly,
	}, nil
}

// DisabledError is the refusal of a command under disable_bb.
func DisabledError() error {
	return apperrors.New(apperrors.KindAuthorization, fmt.Sprintf(
		"bb is disabled on this machine by administrative policy (disable_bb in %s); ask your administrator",
		restrictionOrigin(func(p PolicyConfig) *bool { return p.DisableBB })), nil)
}

// MCPServerDisabledError is the refusal of bb ai mcp serve under
// disable_mcp_server.
func MCPServerDisabledError() error {
	return apperrors.New(apperrors.KindAuthorization, fmt.Sprintf(
		"bb's MCP server is disabled on this machine by administrative policy (disable_mcp_server in %s); bb's other commands still work",
		restrictionOrigin(func(p PolicyConfig) *bool { return p.DisableMCPServer })), nil)
}

// ReadOnlyError is the refusal of a change to Bitbucket under read_only. what
// names the change, as a person typed it.
func ReadOnlyError(what string) error {
	return apperrors.New(apperrors.KindAuthorization, fmt.Sprintf(
		"%s changes Bitbucket, and bb is read-only on this machine by administrative policy (read_only in %s); reads and --dry-run still work",
		what, restrictionOrigin(func(p PolicyConfig) *bool { return p.ReadOnly })), nil)
}

// restrictionOrigin names the policy source that set a lever, as
// disableUpdatePolicyOrigin does for disable_update.
func restrictionOrigin(value func(PolicyConfig) *bool) string {
	path, err := SystemConfigPath()
	if err != nil {
		path = ""
	}

	return policyOriginDescription(value(loadPlatformPolicy()), platformPolicyDescription(), path)
}

// TLSSettings is the resolved TLS material an outbound HTTP client is built
// from, after administrative policy has been applied.
type TLSSettings struct {
	CAFile             string
	InsecureSkipVerify bool
	ClientCertFile     string
	ClientKeyFile      string
}

// ResolveTLSSettings resolves the TLS configuration from the environment with
// administrative policy layered on top.
//
// It is deliberately independent of host resolution and stored credentials, so
// commands that run without a configured Bitbucket host — `bb update` in
// particular — inherit the same policy as the API client instead of reading the
// environment on their own.
func ResolveTLSSettings() (TLSSettings, error) {
	return ResolveTLSSettingsWith(Overrides{})
}

// ResolveTLSSettingsWith is ResolveTLSSettings for a caller that has global
// flags to apply. bb update is the one that matters: it downloads and executes
// a new binary, and --ca-file, --insecure-skip-verify and --client-cert have to
// reach it. They used to, by being written into BB_*; carrying them as values
// broke that until this existed.
func ResolveTLSSettingsWith(overrides Overrides) (TLSSettings, error) {
	policy, err := LoadPolicy()
	if err != nil {
		return TLSSettings{}, err
	}

	return resolveTLSSettings(policy, overrides, map[string]bool{})
}

// resolveTLSSettings applies the policy to what the flags and the environment
// name. The system file's top-level ca_file is a policy key like the others
// (SystemConfigFile.PolicyConfig), so it arrives here as policy.CAFile and
// mandates the bundle.
func resolveTLSSettings(policy PolicyConfig, overrides Overrides, sourced map[string]bool) (TLSSettings, error) {
	insecureSkipVerify, err := resolveBool(sourced, settingInsecureSkipVerify, overrides.InsecureSkipVerify, false)
	if err != nil {
		return TLSSettings{}, apperrors.New(apperrors.KindValidation, nameOf(sourced, settingInsecureSkipVerify)+" must be a boolean", err)
	}
	if policy.AllowInsecureSkipVerify != nil && !*policy.AllowInsecureSkipVerify && insecureSkipVerify {
		return TLSSettings{}, apperrors.New(apperrors.KindAuthorization, "insecure TLS verification is disabled by administrative policy", nil)
	}

	caFile := resolveString(sourced, settingCAFile, overrides.CAFile)
	if policy.CAFile != "" {
		if caFile == "" {
			caFile = policy.CAFile
		} else if filepath.Clean(caFile) != filepath.Clean(policy.CAFile) {
			return TLSSettings{}, apperrors.New(
				apperrors.KindAuthorization,
				fmt.Sprintf("overriding CA bundle is disabled by administrative policy; mandated CA file: %s", policy.CAFile),
				nil,
			)
		}
	}

	return TLSSettings{
		CAFile:             caFile,
		InsecureSkipVerify: insecureSkipVerify,
		ClientCertFile:     resolveString(sourced, settingClientCert, overrides.ClientCert),
		ClientKeyFile:      resolveString(sourced, settingClientKey, overrides.ClientKey),
	}, nil
}

func IsHostAllowed(targetURL string, allowedHosts []string) bool {
	if len(allowedHosts) == 0 {
		return true
	}

	trimmedTarget := strings.TrimSpace(targetURL)
	normTarget := normalizeURL(trimmedTarget)
	targetParsed, err := url.Parse(normTarget)
	targetHost := ""
	if err == nil {
		targetHost = strings.ToLower(targetParsed.Hostname())
	}

	for _, allowed := range allowedHosts {
		trimmedAllowed := strings.TrimSpace(allowed)
		if trimmedAllowed == "" {
			continue
		}
		normAllowed := normalizeURL(trimmedAllowed)
		if normAllowed == normTarget {
			return true
		}
		allowedParsed, parseErr := url.Parse(normAllowed)
		if parseErr == nil && strings.ToLower(allowedParsed.Hostname()) == targetHost {
			return true
		}
		if strings.EqualFold(trimmedAllowed, targetHost) {
			return true
		}
	}

	return false
}

func ResolveUpdateBaseURL(flagValue string) (string, error) {
	if trimmed := strings.TrimSpace(flagValue); trimmed != "" {
		if _, err := url.Parse(trimmed); err != nil {
			return "", apperrors.New(apperrors.KindValidation, fmt.Sprintf("invalid update base URL %q: %v", trimmed, err), err)
		}
		return normalizeURL(trimmed), nil
	}
	if envVal := strings.TrimSpace(os.Getenv("BB_UPDATE_BASE_URL")); envVal != "" {
		return normalizeURL(envVal), nil
	}
	// A workspace file arrives with a repository, so it does not choose where
	// bb updates from (#770). A damaged file is an error here as everywhere
	// else (#567): skipping it sent bb update to whichever base URL the next
	// file happened to name.
	if os.Getenv("BB_DISABLE_STORED_CONFIG") != "1" {
		stored, err := LoadStoredConfig()
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(stored.UpdateBaseURL) != "" {
			return normalizeURL(stored.UpdateBaseURL), nil
		}
	}
	// The system tier is read as policy, which is what it is: the file's top
	// level, then policies:, then policy:, then the Windows registry, later
	// winning (LoadPolicy).
	//
	// Walking the file's own keys here inverted both halves of that -- the top
	// level beat policies:, and anything in the file beat the registry -- so a
	// fleet whose group policy named a mirror kept fetching from whatever
	// %ProgramData%\bb\config.yaml said, which is neither what
	// system-policy.md documents nor what any other policy key does. A damaged
	// file is an error here too (#567), rather than a silent fall through to
	// GitHub.
	policy, err := LoadPolicy()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(policy.UpdateBaseURL) != "" {
		return normalizeURL(policy.UpdateBaseURL), nil
	}

	return "https://api.github.com", nil
}

// UpdateHTTPPermission is whether bb update may fetch over plain HTTP, and what
// decided it.
//
// The default is https only. A release mirror serves the binary bb is about to
// execute, and over plain HTTP anyone on the network path can read, delay or
// withhold what it serves -- and, once allow_unverified_update has dropped
// signature verification, replace it. So plain HTTP is something a person asks
// for, and something administrative policy can refuse outright.
type UpdateHTTPPermission struct {
	// Allowed reports that http:// update URLs are accepted.
	Allowed bool
	// ForbiddenByPolicy reports allow_http_update: false.
	ForbiddenByPolicy bool
	// Source names what permitted plain HTTP, for the warning bb update prints.
	Source string
	// PolicyOrigin names where allow_http_update was set, so a refusal tells a
	// user which file or registry key to ask their administrator about.
	PolicyOrigin string
}

// policyClause is how a refusal names the policy that refused it.
func (permission UpdateHTTPPermission) policyClause() string {
	if permission.PolicyOrigin == "" {
		return "allow_http_update"
	}
	return "allow_http_update in " + permission.PolicyOrigin
}

// ResolveUpdateHTTPPermission decides whether bb update may use plain HTTP.
//
// allow_http_update decides when policy sets it, in both directions: false
// refuses the user's opt-in, and true permits plain HTTP for every user without
// one. Unset, --allow-http outranks BB_ALLOW_HTTP_UPDATE, and neither means
// https only.
//
// There is deliberately no configuration file key for users. A workspace file
// arrives with a cloned repository, and plain HTTP to a release mirror is not
// something to accept on a repository's say-so.
func ResolveUpdateHTTPPermission(allowHTTPFlag *bool) (UpdateHTTPPermission, error) {
	policy, err := LoadPolicy()
	if err != nil {
		return UpdateHTTPPermission{}, err
	}

	origin := ""
	if policy.AllowHTTPUpdate != nil {
		origin = allowHTTPUpdatePolicyOrigin()
	}
	return resolveUpdateHTTPPermission(policy, allowHTTPFlag, origin)
}

// allowHTTPUpdatePolicyOrigin names the policy source that set
// allow_http_update: the registry when it carries the value, the system
// configuration file otherwise.
func allowHTTPUpdatePolicyOrigin() string {
	if loadPlatformPolicy().AllowHTTPUpdate != nil && platformPolicyDescription() != "" {
		return platformPolicyDescription()
	}
	path, err := SystemConfigPath()
	if err != nil {
		path = ""
	}
	return policyOriginDescription(nil, "", path)
}

func resolveUpdateHTTPPermission(policy PolicyConfig, allowHTTPFlag *bool, policyOrigin string) (UpdateHTTPPermission, error) {
	sourced := map[string]bool{}
	requested, err := resolveBool(sourced, settingAllowHTTPUpdate, allowHTTPFlag, false)
	if err != nil {
		return UpdateHTTPPermission{}, invalidAllowHTTPUpdate(nameOf(sourced, settingAllowHTTPUpdate))
	}

	return updateHTTPDecision(policy, requested, nameOf(sourced, settingAllowHTTPUpdate), policyOrigin)
}

// updateHTTPDecision is the rule, apart from where its inputs come from.
//
// bb doctor asks the same question about the configuration it read, and a
// second copy of the rule is how its answer came to differ from the command's:
// it missed an opt-in refused by policy, which fails every bb update.
func updateHTTPDecision(policy PolicyConfig, requested bool, requestedName, policyOrigin string) (UpdateHTTPPermission, error) {
	forbidden := UpdateHTTPPermission{ForbiddenByPolicy: true, PolicyOrigin: policyOrigin}
	switch {
	case policy.AllowHTTPUpdate != nil && *policy.AllowHTTPUpdate:
		return UpdateHTTPPermission{Allowed: true, Source: "the allow_http_update policy", PolicyOrigin: policyOrigin}, nil
	case policy.AllowHTTPUpdate != nil && requested:
		return UpdateHTTPPermission{}, apperrors.New(
			apperrors.KindAuthorization,
			fmt.Sprintf("%s is refused: plain-HTTP update URLs are disabled by administrative policy (%s)", requestedName, forbidden.policyClause()),
			nil,
		)
	case policy.AllowHTTPUpdate != nil:
		return forbidden, nil
	case requested:
		return UpdateHTTPPermission{Allowed: true, Source: requestedName}, nil
	default:
		return UpdateHTTPPermission{}, nil
	}
}

// invalidAllowHTTPUpdate is the one message for an opt-in that is not a
// boolean, whether a command or a diagnosis found it.
func invalidAllowHTTPUpdate(name string) error {
	return apperrors.New(apperrors.KindValidation, name+" must be true or false (or 1 or 0)", nil)
}

// CheckURL holds a URL bb update is about to fetch to this permission: it must
// be absolute, and https unless plain HTTP is allowed.
//
// bb update applies it to every request it sends, not only to the configured
// base URL. The asset URLs a manifest names and each hop of a redirect are
// addresses the mirror chose, and an https mirror redirecting to plain HTTP
// would otherwise undo the check.
func (permission UpdateHTTPPermission) CheckURL(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return apperrors.New(apperrors.KindValidation, fmt.Sprintf("update URL %q must be an absolute https URL", rawURL), err)
	}
	// Redacted, because a URL can carry a password and this one is printed.
	shown := parsed.Redacted()
	if parsed.Host == "" {
		return apperrors.New(apperrors.KindValidation, fmt.Sprintf("update URL %q must be an absolute https URL", shown), nil)
	}

	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
		switch {
		case permission.Allowed:
			return nil
		case permission.ForbiddenByPolicy:
			return apperrors.New(apperrors.KindAuthorization, fmt.Sprintf("update URL %q uses plain HTTP, which administrative policy forbids (%s)", shown, permission.policyClause()), nil)
		default:
			return apperrors.New(apperrors.KindValidation, fmt.Sprintf("update URL %q uses plain HTTP; pass --allow-http or set BB_ALLOW_HTTP_UPDATE=1 to permit it", shown), nil)
		}
	default:
		return apperrors.New(apperrors.KindValidation, fmt.Sprintf("update URL %q must be an absolute https URL", shown), nil)
	}
}

// UpdateTrust describes who is allowed to vouch for a new bb binary, and how
// the trust material backing that decision is obtained.
type UpdateTrust struct {
	// TrustedRootPath is a Sigstore trusted_root.json on disk. Set, it removes
	// the only remaining network dependency in verification: everything else
	// (SCTs, the Rekor inclusion promise, observer timestamps) is checked
	// against keys inside the trusted root, with no Fulcio or Rekor calls.
	TrustedRootPath string
	// TUFRepositoryURL is a mirror of the Sigstore TUF repository, for
	// organisations that mirror it rather than shipping a trusted root file.
	TUFRepositoryURL string
	// SignatureIdentity and SignatureIssuer override the release signer that
	// bb pins by default, for organisations that re-sign mirrored artifacts
	// with their own Fulcio instance.
	SignatureIdentity string
	SignatureIssuer   string
	// AllowUnverified drops Sigstore verification entirely. Checksum
	// verification still applies.
	AllowUnverified bool
}

// Configured reports whether policy asked for anything other than the built-in
// public-good trust configuration.
func (trust UpdateTrust) Configured() bool {
	return trust.TrustedRootPath != "" ||
		trust.TUFRepositoryURL != "" ||
		trust.SignatureIdentity != "" ||
		trust.SignatureIssuer != "" ||
		trust.AllowUnverified
}

// ResolveUpdateTrust reads the update trust settings from administrative
// policy.
//
// These deliberately have no environment variable or flag form. Every one of
// them changes which signer bb will accept for a binary it is about to execute,
// so honouring them from the environment would hand that decision to anyone who
// can set a variable in the user's shell. Policy — the system configuration
// file, or HKLM\Software\Policies\bb on Windows — is the only source.
func ResolveUpdateTrust() (UpdateTrust, error) {
	policy, err := LoadPolicy()
	if err != nil {
		return UpdateTrust{}, err
	}
	return resolveUpdateTrust(policy)
}

func resolveUpdateTrust(policy PolicyConfig) (UpdateTrust, error) {
	trust := UpdateTrust{
		TrustedRootPath:   strings.TrimSpace(policy.UpdateTrustedRoot),
		TUFRepositoryURL:  strings.TrimSpace(policy.UpdateTUFURL),
		SignatureIdentity: strings.TrimSpace(policy.UpdateSignatureIdentity),
		SignatureIssuer:   strings.TrimSpace(policy.UpdateSignatureIssuer),
	}
	if policy.AllowUnverifiedUpdate != nil {
		trust.AllowUnverified = *policy.AllowUnverifiedUpdate
	}

	if trust.TrustedRootPath != "" && trust.TUFRepositoryURL != "" {
		return UpdateTrust{}, apperrors.New(
			apperrors.KindValidation,
			"update_trusted_root and update_tuf_url are mutually exclusive; configure one source of Sigstore trust material",
			nil,
		)
	}

	if trust.TrustedRootPath != "" {
		info, err := os.Stat(trust.TrustedRootPath)
		if err != nil {
			return UpdateTrust{}, apperrors.New(
				apperrors.KindValidation,
				fmt.Sprintf("update_trusted_root is invalid: %q", trust.TrustedRootPath),
				err,
			)
		}
		if info.IsDir() {
			return UpdateTrust{}, apperrors.New(
				apperrors.KindValidation,
				fmt.Sprintf("update_trusted_root must be a file, not a directory: %q", trust.TrustedRootPath),
				nil,
			)
		}
	}

	if trust.TUFRepositoryURL != "" {
		// url.Parse is not a check here: it accepts a bare word, a relative
		// path, and any scheme at all. This setting names where the Sigstore
		// trust material for a binary bb is about to execute comes from, so it
		// is held to an absolute https URL. The sibling update_trusted_root is
		// validated properly, which made the asymmetry easy to miss.
		parsed, err := url.ParseRequestURI(trust.TUFRepositoryURL)
		if err != nil {
			return UpdateTrust{}, apperrors.New(
				apperrors.KindValidation,
				fmt.Sprintf("update_tuf_url is invalid: %q", trust.TUFRepositoryURL),
				err,
			)
		}
		if !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" {
			return UpdateTrust{}, apperrors.New(
				apperrors.KindValidation,
				fmt.Sprintf("update_tuf_url must be an absolute https URL: %q", trust.TUFRepositoryURL),
				nil,
			)
		}
	}

	return trust, nil
}

// IsUpdateDisabled reports whether self-update is turned off, and by which
// lever.
//
// Naming the lever is the point of the second return value. An environment
// variable is a legitimate way to administer a fleet — through MDM, a container
// image, a login profile, a CI runner definition — so both sources are real
// policy, and neither is being demoted here. But they live in completely
// different places, and an operator trying to re-enable self-update has to know
// whether to edit the policy file or hunt down where BB_DISABLE_UPDATE is being
// set, which is much the harder of the two to find when the message does not
// say.
func IsUpdateDisabled() (bool, string, error) {
	policy, err := LoadPolicy()
	if err != nil {
		return false, "", err
	}
	if policy.DisableUpdate != nil && *policy.DisableUpdate {
		return true, fmt.Sprintf(
			"self-update is disabled by administrative policy (disable_update in %s); update bb using your system package manager",
			disableUpdatePolicyOrigin(),
		), nil
	}
	if envVal := strings.TrimSpace(os.Getenv("BB_DISABLE_UPDATE")); envVal == "1" || strings.EqualFold(envVal, "true") {
		return true, "self-update is disabled by the BB_DISABLE_UPDATE environment variable; unset it to re-enable self-update, or update bb using your system package manager", nil
	}
	return false, "", nil
}

// FailOnDeprecation reports whether BB_FAIL_ON_DEPRECATION asks for a
// deprecated form to fail rather than warn, for a pipeline that would rather
// break on the day a form is deprecated than on the day it is removed.
//
// It is read where the warning is decided, which for most commands is before
// the configuration and its .env are loaded, so it looks in the .env files
// itself. A value in the environment wins over a .env, as it does for every
// other setting. Like BB_DISABLE_UPDATE it takes 1 or true, and any other
// value leaves bb as it was: the variable can only make bb stricter, so a
// value it does not understand is not worth refusing a command over.
func FailOnDeprecation() bool {
	value := strings.TrimSpace(environmentOrDotenv(deprecation.FailOnDeprecationVariable))

	return value == "1" || strings.EqualFold(value, "true")
}

// environmentOrDotenv is the value loadDotEnv would leave in the environment
// for name, without changing the environment: the process's own value when it
// is set, and otherwise the nearest .env's.
func environmentOrDotenv(name string) string {
	if value, set := os.LookupEnv(name); set {
		return value
	}
	if !slices.Contains(dotenvVariables, name) {
		return ""
	}
	for _, candidate := range dotenvCandidates() {
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		values, err := godotenv.Read(candidate)
		if err != nil {
			continue
		}
		if value, ok := values[name]; ok {
			return value
		}
	}

	return ""
}

// disableUpdatePolicyOrigin names the policy source that set disable_update.
//
// Policy is merged from the system configuration file and, on Windows, the
// registry, so the origin is resolved by asking which of the two actually
// carries the setting rather than by tracking provenance through the merge.
func disableUpdatePolicyOrigin() string {
	path, err := SystemConfigPath()
	if err != nil {
		path = ""
	}
	return policyOriginDescription(loadPlatformPolicy().DisableUpdate, platformPolicyDescription(), path)
}

// policyOriginDescription names where a boolean policy setting came from,
// given the value the platform-native store holds for it.
//
// It takes its inputs rather than reading them so that every branch is
// reachable from a test on any OS. Resolved in place, the registry branch is
// dead code on Linux and macOS and needs a registry write on Windows, which is
// how a message nobody can exercise ends up asserting nothing.
func policyOriginDescription(platformValue *bool, platformDescription, systemConfigPath string) string {
	if platformValue != nil && *platformValue && platformDescription != "" {
		return platformDescription
	}
	if strings.TrimSpace(systemConfigPath) == "" {
		return "the system configuration file"
	}
	return "the system configuration file " + systemConfigPath
}

// matchStoredHost finds the stored profile that genuinely corresponds to
// runtimeURL: an exact host match, a configured alias of that host, or the same
// host stored over http and asked for over https. It never guesses.
//
// This is deliberately separate from the default-host fallback below. Callers
// that hand credentials to another program must be able to ask "do I have
// credentials for *this* host" and get a truthful no.
func matchStoredHost(stored StoredConfig, runtimeURL string) (string, StoredProfile, bool) {
	key := hostKey(runtimeURL)
	if profile, ok := stored.Hosts[key]; ok {
		return key, profile, true
	}

	if matched, found, _ := resolveStoredHostAlias(stored, runtimeURL); found {
		aliasKey := hostKey(matched.Host)
		if profile, ok := stored.Hosts[aliasKey]; ok {
			return aliasKey, profile, true
		}
	}

	// A login made before the server had a certificate still answers for it
	// once it has one: http stored, https asked for. Never the other way. A
	// credential stored for https://host sent to http://host crosses the
	// network in the clear, and the scheme is set by the same inputs an
	// attacker reaches -- a .env in a parent directory, a cloned repository's
	// .bb/config.yaml -- so matching it would make any of them a way to read
	// the user's token off the wire (#730).
	if upgraded := hostKeyOverHTTP(runtimeURL); upgraded != "" {
		if profile, ok := stored.Hosts[upgraded]; ok {
			return upgraded, profile, true
		}
	}

	return "", StoredProfile{}, false
}

// resolveWorkspaceProfile matches a host profile from the workspace file and
// takes its username, and nothing that acts as the user.
//
// The workspace file arrives with a clone, so its author decides what it says.
// A profile there may describe a host the repository works with, but which
// stored secret bb releases, and which client certificate it presents, are the
// user's own file's to decide. Reading them through a workspace profile let
// the author key a profile to their own host with its url pointing at the
// user's Bitbucket, or claim their host as an alias of the user's, and so
// receive the token stored for the user's Bitbucket; or name the user's client
// certificate for their host.
func resolveWorkspaceProfile(hosts map[string]StoredProfile, runtimeURL string) (AppConfig, bool) {
	_, profile, ok := matchStoredHost(StoredConfig{Hosts: hosts}, runtimeURL)
	if !ok {
		return AppConfig{}, false
	}

	return AppConfig{BitbucketURL: normalizeURL(profile.URL), BitbucketUsername: profile.Username}, true
}

// resolveStoredCredentialsStrict resolves credentials only for a host that is
// actually configured, with no default-host fallback.
func resolveStoredCredentialsStrict(stored StoredConfig, runtimeURL string) (AppConfig, bool) {
	if len(stored.Hosts) == 0 {
		return AppConfig{}, false
	}

	key, profile, ok := matchStoredHost(stored, runtimeURL)
	if !ok {
		return AppConfig{}, false
	}

	return credentialsForStoredHost(stored, key, profile), true
}

func credentialsForStoredHost(stored StoredConfig, key string, profile StoredProfile) AppConfig {
	resolved := AppConfig{
		BitbucketURL:      normalizeURL(profile.URL),
		BitbucketUsername: profile.Username,
		ClientCertFile:    profile.ClientCert,
		ClientKeyFile:     profile.ClientKey,
	}

	token, password := storedSecrets(profile.URL, key)
	if token != "" {
		resolved.BitbucketToken = token
	}
	if password != "" {
		resolved.BitbucketPassword = password
	}

	if resolved.BitbucketToken == "" || resolved.BitbucketPassword == "" {
		if insecure, ok := stored.InsecureSecrets[key]; ok {
			// Flag only when a plaintext secret is actually adopted. A stale
			// entry left beside a working keyring must not make every command
			// report insecure storage.
			if resolved.BitbucketToken == "" && strings.TrimSpace(insecure.Token) != "" {
				resolved.BitbucketToken = insecure.Token
				resolved.UsedInsecureStorage = true
			}
			if resolved.BitbucketPassword == "" && strings.TrimSpace(insecure.Password) != "" {
				resolved.BitbucketPassword = insecure.Password
				resolved.UsedInsecureStorage = true
			}
		}
	}

	return resolved
}

// The keyring surface is indirected so tests can exercise the
// keyring-unavailable path — the whole point of the fallback and of
// BB_REQUIRE_KEYRING — without depending on the machine they run on.
//
// go-keyring ships a mock, but it swaps a package-level provider with no way to
// restore the real one, which would make the behaviour of every later test in
// the binary depend on ordering. These are swapped and restored per test
// instead.
// The credential store, which is the real one outside a test binary.
//
// keyring.Set writes to the operating system: the Windows Credential Manager,
// the macOS keychain, the Secret Service. Everything bb stores goes under one
// service name with a key built from the host, so two tests using the same
// host share one entry -- and `go test ./...` runs packages as concurrent
// processes, so they overwrite and read each other's. That was a flake in
// TestResolveCloneHTTPAuthFallbackBranches, which passed alone and on its own
// package and failed once in a full run.
//
// It was also the unit suite writing bb credentials into the developer's own
// credential store, and leaving them there. A test has no business in it.
var (
	keyringSet    = keyring.Set
	keyringGet    = keyring.Get
	keyringDelete = keyring.Delete
)

// memoryKeyring stands in for the operating system inside a test binary.
//
// Per process, so concurrent packages no longer share one store, and gone when
// the process is. testing.Testing() decides it, the same way the system config
// path already does.
type keyringEntry struct{ service, key string }

var memoryKeyring sync.Map // keyringEntry -> secret

func init() {
	if !testing.Testing() {
		return
	}

	keyringSet = func(service, key, secret string) error {
		memoryKeyring.Store(keyringEntry{service, key}, secret)

		return nil
	}
	keyringGet = func(service, key string) (string, error) {
		value, ok := memoryKeyring.Load(keyringEntry{service, key})
		if !ok {
			return "", keyring.ErrNotFound
		}
		secret, _ := value.(string)

		return secret, nil
	}
	keyringDelete = func(service, key string) error {
		memoryKeyring.Delete(keyringEntry{service, key})

		return nil
	}
}

// policyWarningWriter is where administrative policy warnings go.
//
// Guarded, because it is a package-level destination that one test replaces
// while another reads it. That is an unsynchronised write against a concurrent
// read as soon as any test in the process is parallel, and the read happens on
// every configuration load rather than somewhere rare. It was safe only for as
// long as nothing ran at the same time as anything else.
var (
	policyWarningWriterMu sync.RWMutex
	policyWarningWriter   io.Writer
)

func getPolicyWarningWriter() io.Writer {
	policyWarningWriterMu.RLock()
	defer policyWarningWriterMu.RUnlock()

	if policyWarningWriter != nil {
		return policyWarningWriter
	}

	return os.Stderr
}

// SetPolicyWarningWriter sets an explicit destination for administrative policy warnings.
// Passing nil restores writing to os.Stderr.
func SetPolicyWarningWriter(w io.Writer) {
	policyWarningWriterMu.Lock()
	defer policyWarningWriterMu.Unlock()

	policyWarningWriter = w
}

// RequireKeyring reports whether the operator has mandated keyring-backed
// credential storage via BB_REQUIRE_KEYRING or administrative policy.
func RequireKeyring() (bool, error) {
	return requireKeyringPolicy(false)
}

func requireKeyringPolicy(requestedByFlag bool) (bool, error) {
	policy, err := LoadPolicy()
	if err != nil {
		return false, err
	}
	if policy.RequireKeyring != nil && *policy.RequireKeyring {
		if raw := strings.TrimSpace(os.Getenv("BB_REQUIRE_KEYRING")); raw != "" {
			if b, parseErr := strconv.ParseBool(raw); parseErr == nil && !b {
				fmt.Fprintf(getPolicyWarningWriter(), "warning: BB_REQUIRE_KEYRING=%s is ignored; keyring-backed storage is mandated by administrative policy\n", raw)
			}
		}
		return true, nil
	}

	fromEnv, err := envBoolOrDefault("BB_REQUIRE_KEYRING", false)
	if err != nil {
		return false, apperrors.New(apperrors.KindValidation, "BB_REQUIRE_KEYRING must be a boolean", err)
	}

	return requestedByFlag || fromEnv, nil
}

// refuseStoredPlaintext applies the keyring requirement to a credential read
// from the plaintext fallback: nil when nothing requires the keyring, and the
// refusal, worded by the reader, when something does. A reader states the
// remedy because the remedies differ: a command can take BITBUCKET_TOKEN in
// place of the stored credential, and git's credential helper cannot.
func refuseStoredPlaintext(message string) error {
	requireKeyring, err := RequireKeyring()
	if err != nil {
		return err
	}
	if !requireKeyring {
		return nil
	}

	return apperrors.New(apperrors.KindPermanent, message, nil)
}

// keyringUnavailableError reports a mandated keyring that could not be used.
//
// Classified permanent rather than transient: retrying the same command on the
// same host changes nothing, and a caller should surface it rather than loop.
func keyringUnavailableError(cause error) error {
	policy, _ := LoadPolicy()
	if policy.RequireKeyring != nil && *policy.RequireKeyring {
		return apperrors.New(
			apperrors.KindPermanent,
			"OS keyring is unavailable and keyring-backed storage is required by administrative policy; supply credentials through BITBUCKET_TOKEN instead of storing them",
			cause,
		)
	}

	return apperrors.New(
		apperrors.KindPermanent,
		"OS keyring is unavailable and keyring-backed storage is required; to keep the secret in the config file in plaintext, unset BB_REQUIRE_KEYRING or drop --require-keyring and pass --allow-insecure-storage, or supply credentials through BITBUCKET_TOKEN instead of storing them",
		cause,
	)
}

// ErrSecretNotStored is in the chain of a login refused because the OS keyring
// could not hold the secret and plaintext was not allowed. Nothing was written,
// so a caller that holds the secret for one use, as a clone that prompted for a
// token does, can still use it once.
var ErrSecretNotStored = errors.New("the secret was not stored")

// plaintextRefusal decides whether a secret the OS keyring could not hold may
// go to the config file in plaintext, and returns the refusal when it may not.
//
// A keyring requirement wins over the request: an operator who mandates the
// keyring has decided for the user, and the flag cannot undo that.
func plaintextRefusal(requireKeyring, allowInsecureStorage bool, cause error) error {
	cause = errors.Join(ErrSecretNotStored, cause)
	if requireKeyring {
		return keyringUnavailableError(cause)
	}
	if !allowInsecureStorage {
		return apperrors.New(
			apperrors.KindPermanent,
			"OS keyring is unavailable, so the credential was not stored; pass --allow-insecure-storage to bb auth login to keep it in the config file in plaintext, or set BITBUCKET_TOKEN in the environment instead of logging in",
			cause,
		)
	}

	return nil
}

// LoadStoredAuthForHostStrict resolves credentials for exactly the given host.
//
// There is no other kind, and the name keeps saying so. A lookup that fell back
// to the configured default host used to exist for bb's own commands, and it
// answered for whichever host the caller had been pointed at: one named by a
// cloned repository's .env or .bb/config.yaml, by a URL given to `bb api`, or
// by --host. Aliases, and a host stored over http asked for over https, are
// matches, not fallbacks, and still resolve.
//
// git's credential helper and a clone read their credential here rather than
// through LoadWithOverrides, so the keyring requirement is applied here as
// well (ADR-047: it holds where a credential is read). A plaintext credential
// under the requirement is an error rather than "not found", so the reader can
// say why it has nothing.
//
// BB_DISABLE_STORED_CONFIG=1 finds nothing, without reading the file, as the
// configuration load does: the variable promises that no stored credential is
// read, and git runs its credential helper with the environment of whoever ran
// git.
func LoadStoredAuthForHostStrict(runtimeURL string) (AppConfig, bool, error) {
	if os.Getenv("BB_DISABLE_STORED_CONFIG") == "1" {
		return AppConfig{}, false, nil
	}

	stored, err := LoadStoredConfig()
	if err != nil {
		return AppConfig{}, false, err
	}

	resolved, ok := resolveStoredCredentialsStrict(stored, runtimeURL)
	if ok && resolved.UsedInsecureStorage {
		host := resolved.BitbucketURL
		if err := refuseStoredPlaintext(fmt.Sprintf(
			"the credential stored for %s is held in plaintext in the configuration file and keyring-backed storage is required; run 'bb auth login %s' again where the OS keyring works",
			host, host,
		)); err != nil {
			return AppConfig{}, false, err
		}
	}

	return resolved, ok, nil
}

func (config AppConfig) Validate() error {
	parsedURL, err := url.Parse(config.BitbucketURL)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return apperrors.New(
			apperrors.KindValidation,
			fmt.Sprintf("BITBUCKET_URL is invalid: %q", config.BitbucketURL),
			err,
		)
	}

	projectKey := strings.TrimSpace(config.ProjectKey)
	if projectKey == "" {
		return apperrors.New(apperrors.KindValidation, "BITBUCKET_PROJECT_KEY cannot be empty", nil)
	}

	if len(projectKey) > 20 {
		return apperrors.New(apperrors.KindValidation, "BITBUCKET_PROJECT_KEY cannot exceed 20 characters", nil)
	}

	if config.RequestTimeout <= 0 {
		return apperrors.New(apperrors.KindValidation, config.nameFor(settingRequestTimeout)+" must be greater than 0", nil)
	}

	if config.RetryCount < 0 {
		return apperrors.New(apperrors.KindValidation, config.nameFor(settingRetryCount)+" must be greater than or equal to 0", nil)
	}

	if config.RetryBackoff <= 0 {
		return apperrors.New(apperrors.KindValidation, config.nameFor(settingRetryBackoff)+" must be greater than 0", nil)
	}

	levelToValidate := strings.TrimSpace(config.LogLevel)
	if levelToValidate == "" {
		levelToValidate = defaultLogLevel
	}
	if _, err := diagnostics.ParseLevel(levelToValidate); err != nil {
		return apperrors.New(apperrors.KindValidation, "BB_LOG_LEVEL must be one of: error,warn,info,debug", err)
	}

	formatToValidate := strings.TrimSpace(config.LogFormat)
	if formatToValidate == "" {
		formatToValidate = defaultLogFormat
	}
	if _, err := diagnostics.ParseFormat(formatToValidate); err != nil {
		return apperrors.New(apperrors.KindValidation, "BB_LOG_FORMAT must be one of: text,jsonl", err)
	}

	if config.CAFile != "" {
		info, err := os.Stat(config.CAFile)
		if err != nil {
			return apperrors.New(apperrors.KindValidation, fmt.Sprintf("%s is invalid: %q", config.nameFor(settingCAFile), config.CAFile), err)
		}
		if info.IsDir() {
			return apperrors.New(apperrors.KindValidation, config.nameFor(settingCAFile)+" must be a file path", nil)
		}
	}

	if config.ClientCertFile != "" || config.ClientKeyFile != "" {
		if config.ClientCertFile == "" || config.ClientKeyFile == "" {
			return apperrors.New(apperrors.KindValidation, config.nameFor(settingClientCert)+" and "+config.nameFor(settingClientKey)+" must be set together", nil)
		}
		certInfo, err := os.Stat(config.ClientCertFile)
		if err != nil {
			return apperrors.New(apperrors.KindValidation, fmt.Sprintf("%s is invalid: %q", config.nameFor(settingClientCert), config.ClientCertFile), err)
		}
		if certInfo.IsDir() {
			return apperrors.New(apperrors.KindValidation, config.nameFor(settingClientCert)+" must be a file path", nil)
		}
		keyInfo, err := os.Stat(config.ClientKeyFile)
		if err != nil {
			return apperrors.New(apperrors.KindValidation, fmt.Sprintf("%s is invalid: %q", config.nameFor(settingClientKey), config.ClientKeyFile), err)
		}
		if keyInfo.IsDir() {
			return apperrors.New(apperrors.KindValidation, config.nameFor(settingClientKey)+" must be a file path", nil)
		}
	}

	if config.BitbucketToken == "" && (config.BitbucketUsername == "") != (config.BitbucketPassword == "") {
		return apperrors.New(
			apperrors.KindValidation,
			"BITBUCKET_USERNAME and BITBUCKET_PASSWORD must be set together",
			nil,
		)
	}

	return nil
}

func (config AppConfig) AuthMode() string {
	if config.BitbucketToken != "" {
		return "token"
	}

	if config.BitbucketUsername != "" && config.BitbucketPassword != "" {
		return "basic"
	}

	return "none"
}

// CredentialStorage names where the credential in use is held, so an operator
// auditing a machine can see it without grepping the config file.
func (config AppConfig) CredentialStorage() string {
	if config.AuthMode() == "none" {
		return "none"
	}

	// Plaintext wins over the AuthSource label. AuthSource only records that the
	// environment supplied something; if a secret was genuinely adopted from the
	// config file, saying "environment" would hide the exposure being reported.
	switch {
	case config.UsedInsecureStorage:
		return "config-file-plaintext"
	case config.AuthSource == "env" || config.AuthSource == "env/default":
		return "environment"
	default:
		return "keyring"
	}
}

func envOrDefault(key string, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}

	return value
}

func normalizeURL(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return trimmed
	}

	if strings.Contains(trimmed, "://") {
		return trimmed
	}

	return "https://" + trimmed
}

func normalizeAlias(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", apperrors.New(apperrors.KindValidation, "alias is required", nil)
	}

	if strings.HasPrefix(trimmed, "git@") {
		at := strings.LastIndex(trimmed, "@")
		colon := strings.Index(trimmed[at+1:], ":")
		if at >= 0 && colon >= 0 {
			host := strings.TrimSpace(trimmed[at+1 : at+1+colon])
			if host != "" {
				return strings.ToLower(host + ":22"), nil
			}
		}
	}

	parseTarget := trimmed
	if !strings.Contains(parseTarget, "://") {
		parseTarget = "https://" + parseTarget
	}

	parsed, err := url.Parse(parseTarget)
	if err != nil || strings.TrimSpace(parsed.Hostname()) == "" {
		return "", apperrors.New(apperrors.KindValidation, fmt.Sprintf("alias %q is invalid", value), err)
	}

	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	port := parsed.Port()
	if port == "" {
		switch strings.ToLower(parsed.Scheme) {
		case "http":
			port = "80"
		case "ssh":
			port = "22"
		default:
			port = "443"
		}
	}

	return host + ":" + port, nil
}

func normalizeAliases(values []string) ([]string, error) {
	if len(values) == 0 {
		return []string{}, nil
	}

	result := make([]string, 0, len(values))
	seen := map[string]struct{}{}
	for _, value := range values {
		normalized, err := normalizeAlias(value)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}

	return result, nil
}

func normalizeStoredAliases(values []string) []string {
	normalized, err := normalizeAliases(values)
	if err != nil {
		return []string{}
	}
	return normalized
}

func ensureAliasOwnership(stored StoredConfig, ownerKey string, aliases []string) error {
	for key, profile := range stored.Hosts {
		if key == ownerKey {
			continue
		}
		for _, existing := range normalizeStoredAliases(profile.Aliases) {
			for _, alias := range aliases {
				if existing == alias {
					return apperrors.New(apperrors.KindConflict, fmt.Sprintf("alias %s is already configured for %s", alias, normalizeURL(profile.URL)), nil)
				}
			}
		}
	}

	return nil
}

func resolveStoredHostAlias(stored StoredConfig, runtimeURL string) (AliasMatch, bool, error) {
	normalizedRuntime, err := normalizeAlias(runtimeURL)
	if err != nil {
		return AliasMatch{}, false, nil
	}

	for _, profile := range stored.Hosts {
		for _, alias := range normalizeStoredAliases(profile.Aliases) {
			if alias == normalizedRuntime {
				return AliasMatch{Host: normalizeURL(profile.URL), Endpoint: alias}, true, nil
			}
		}
	}

	return AliasMatch{}, false, nil
}

func hostKey(hostURL string) string {
	parsed, err := url.Parse(normalizeURL(hostURL))
	if err != nil {
		return normalizeURL(hostURL)
	}

	return strings.ToLower(parsed.Scheme + "://" + parsed.Host)
}

// hostKeyOverHTTP returns the hostKey an https URL's host has over plain http,
// the one a credential stored before the server had TLS is kept under. It is
// empty for any URL that is not https, and for one that does not parse.
func hostKeyOverHTTP(hostURL string) string {
	parsed, err := url.Parse(normalizeURL(hostURL))
	if err != nil || parsed.Host == "" || !strings.EqualFold(parsed.Scheme, "https") {
		return ""
	}

	return "http://" + strings.ToLower(parsed.Host)
}

func envBoolOrDefault(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, err
	}

	return parsed, nil
}

func envIntOrDefault(key string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, err
	}

	return parsed, nil
}

func envDurationOrDefault(key string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}

	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, err
	}

	return parsed, nil
}

// mergeAliases appends the additions that are not already present, preserving
// the order of both.
func mergeAliases(existing []string, additions []string) []string {
	merged := append([]string{}, existing...)
	seen := make(map[string]struct{}, len(merged))
	for _, alias := range merged {
		seen[alias] = struct{}{}
	}

	for _, alias := range additions {
		if _, present := seen[alias]; present {
			continue
		}
		seen[alias] = struct{}{}
		merged = append(merged, alias)
	}

	return merged
}

// nameOf reports which spelling to blame for a setting: the flag when the
// value came from one, the environment variable otherwise.
//
// A flag written into BB_* loses its origin, and validation then reported the
// variable: `bb --retry-count -5` said "BB_RETRY_COUNT must be greater than or
// equal to 0", sending the user to look for something they never set. ADR-073
// asks for a message naming the flag; this is what lets one exist.
func nameOf(sourced map[string]bool, setting runtimeSetting) string {
	if sourced[setting.environment] {
		return setting.flag
	}
	return setting.environment
}

// resolveString picks a setting's value, recording a flag as its source.
//
// An override outranks the environment for this invocation only. Writing the
// flag into the variable, as this used to, destroyed the user's own value
// rather than outranking it, and left nothing able to tell the two apart.
func resolveString(sourced map[string]bool, setting runtimeSetting, override *string) string {
	if override != nil {
		sourced[setting.environment] = true
		return strings.TrimSpace(*override)
	}
	return strings.TrimSpace(os.Getenv(setting.environment))
}

// resolveDuration is resolveString for a duration, falling back to a default.
func resolveDuration(sourced map[string]bool, setting runtimeSetting, override *string, fallback time.Duration) (time.Duration, error) {
	if override == nil {
		return envDurationOrDefault(setting.environment, fallback)
	}

	sourced[setting.environment] = true
	raw := strings.TrimSpace(*override)
	if raw == "" {
		return fallback, nil
	}
	return time.ParseDuration(raw)
}

// resolveInt is resolveString for an integer, falling back to a default.
func resolveInt(sourced map[string]bool, setting runtimeSetting, override *int, fallback int) (int, error) {
	if override == nil {
		return envIntOrDefault(setting.environment, fallback)
	}

	sourced[setting.environment] = true
	return *override, nil
}

// resolveBool is resolveString for a boolean, falling back to a default.
func resolveBool(sourced map[string]bool, setting runtimeSetting, override *bool, fallback bool) (bool, error) {
	if override == nil {
		return envBoolOrDefault(setting.environment, fallback)
	}

	sourced[setting.environment] = true
	return *override, nil
}

// ResolveRequestTimeoutWith resolves the HTTP request timeout, honouring a
// --request-timeout flag ahead of BB_REQUEST_TIMEOUT.
//
// It exists for the same reason as ResolveTLSSettingsWith: bb update runs
// without a configured host, so it cannot go through LoadWithOverrides, and
// parsing the variable itself meant the flag stopped reaching it once flags
// became values.
func ResolveRequestTimeoutWith(overrides Overrides, fallback time.Duration) (time.Duration, error) {
	sourced := map[string]bool{}

	timeout, err := resolveDuration(sourced, settingRequestTimeout, overrides.RequestTimeout, fallback)
	if err != nil {
		return 0, apperrors.New(apperrors.KindValidation,
			nameOf(sourced, settingRequestTimeout)+" must be a valid duration (example: 20s)", err)
	}
	if timeout <= 0 {
		return 0, apperrors.New(apperrors.KindValidation,
			nameOf(sourced, settingRequestTimeout)+" must be greater than 0", nil)
	}
	return timeout, nil
}

// ResolveRetriesWith resolves how often a transient failure is retried and the
// backoff between attempts, honouring --retry-count and --retry-backoff ahead of
// BB_RETRY_COUNT and BB_RETRY_BACKOFF, for bb update as ResolveRequestTimeoutWith
// does the timeout.
func ResolveRetriesWith(overrides Overrides) (int, time.Duration, error) {
	sourced := map[string]bool{}

	count, err := resolveInt(sourced, settingRetryCount, overrides.RetryCount, defaultRetryCount)
	if err != nil {
		return 0, 0, apperrors.New(apperrors.KindValidation,
			nameOf(sourced, settingRetryCount)+" must be a non-negative integer", err)
	}
	if count < 0 {
		return 0, 0, apperrors.New(apperrors.KindValidation,
			nameOf(sourced, settingRetryCount)+" must be greater than or equal to 0", nil)
	}

	backoff, err := resolveDuration(sourced, settingRetryBackoff, overrides.RetryBackoff, defaultRetryBackoff)
	if err != nil {
		return 0, 0, apperrors.New(apperrors.KindValidation,
			nameOf(sourced, settingRetryBackoff)+" must be a valid duration (example: 250ms)", err)
	}
	if backoff <= 0 {
		return 0, 0, apperrors.New(apperrors.KindValidation,
			nameOf(sourced, settingRetryBackoff)+" must be greater than 0", nil)
	}

	return count, backoff, nil
}

// suppliedCredentialToken is BITBUCKET_TOKEN, unless the caller named a user.
//
// The token and the username/password pair are two answers to "who is this
// call as", and the client prefers the token when it has one. So an override
// naming a user would be ignored whenever the environment also held a token --
// which is exactly the case it exists for, and it would fail silently by
// acting as somebody else rather than by reporting anything.
func suppliedCredentialToken(overrides Overrides) string {
	if strings.TrimSpace(overrides.Username) != "" && strings.TrimSpace(overrides.Password) != "" {
		return ""
	}

	return envOrDefault("BITBUCKET_TOKEN", "")
}

// UseOSKeyring puts a test binary back on the operating system's credential
// store.
//
// A test binary uses an in-memory one by default, so packages running as
// concurrent processes cannot overwrite each other's entries and so the unit
// suite stops writing bb credentials into the developer's own store. The live
// suite is the exception that needs the real thing: it runs `bb auth login` in
// the test process and then spawns a separately built bb as git's credential
// helper, which is another process and can only find the credential where the
// operating system keeps it.
//
// A no-op outside a test binary, so nothing a user runs can reach it.
func UseOSKeyring() {
	if !testing.Testing() {
		return
	}

	keyringSet, keyringGet, keyringDelete = keyring.Set, keyring.Get, keyring.Delete
}

// UseUnavailableKeyring makes every call to the credential store fail with
// cause until the test ends, as on a machine with no keyring: a headless
// server, a container, WSL without gnome-keyring.
//
// For tests outside this package, which cannot reach the indirection. It swaps
// package state, so a test calling it cannot run in parallel. A no-op outside a
// test binary.
func UseUnavailableKeyring(tb testing.TB, cause error) {
	if !testing.Testing() {
		return
	}
	tb.Helper()

	originalSet, originalGet, originalDelete := keyringSet, keyringGet, keyringDelete
	keyringSet = func(string, string, string) error { return cause }
	keyringGet = func(string, string) (string, error) { return "", cause }
	keyringDelete = func(string, string) error { return cause }

	tb.Cleanup(func() {
		keyringSet, keyringGet, keyringDelete = originalSet, originalGet, originalDelete
	})
}

// unreadableConfig says which file bb could not read, and does not suggest a
// remedy that would destroy it.
//
// The message this replaces was "no Bitbucket host configured: set
// BITBUCKET_URL or run 'bb auth login <host>'", produced for every config
// fault alike: missing file, malformed YAML, a path pointing at a directory,
// wrong-typed values, a file the user can write but not read. It could not
// tell "you never logged in" from "your config is damaged", and in the second
// case the action it recommended was the one that deleted the other hosts.
//
// So this names the file and stops. Repairing it is the reader's decision,
// with the path in front of them, rather than a suggestion from the tool that
// has already misread it once. It points at bb doctor, which reports every
// problem in every file where this reports the first.
//
// Permanent, exit 1. Nothing about the invocation is wrong and running it
// again reads the same file; validation, exit 2, told a script its command
// line was at fault. The system file is not the reader's to remove: it
// carries the administrator's policy and fails closed so that damaging it
// cannot switch the policy off, so it is theirs to repair.
func unreadableConfig(pathOf func() (string, error), what string, cause error) error {
	remedy := "Fix or remove that file; bb will not rewrite a file it could not read"
	if what == "system configuration" {
		remedy = "It carries your administrator's policy, so bb stops rather than run without it; ask them to repair it"
	}

	// The cause's kind is dropped from how it reads: this error says what kind
	// of failure it is, and the parse error carried "validation:" into the
	// middle of the sentence.
	cause = kindless{cause}

	const doctor = "run 'bb doctor' to list every problem in it"

	path, pathErr := pathOf()
	if pathErr != nil || strings.TrimSpace(path) == "" {
		return apperrors.New(apperrors.KindPermanent, fmt.Sprintf("the %s could not be read; %s. %s", what, doctor, remedy), cause)
	}

	return apperrors.New(apperrors.KindPermanent, fmt.Sprintf("the %s at %s could not be read; %s. %s", what, path, doctor, remedy), cause)
}

// kindless reads as its cause without the kind prefix, and unwraps to it.
type kindless struct{ error }

func (cause kindless) Error() string { return apperrors.MessageOf(cause.error) }

func (cause kindless) Unwrap() error { return cause.error }

// credentialKey scopes a keyring entry to the config file it belongs to.
//
// The entry used to be keyed by host alone, so logging in as a second identity
// against the same Bitbucket host silently evicted the first -- even with a
// separate BB_CONFIG_PATH, because the path did not reach the key. Anyone
// keeping a personal account and a service account on one corporate host lost
// one of them without being told (#587).
//
// The config path is what distinguishes the two, so it is what scopes the key.
// It is hashed rather than embedded: the path can be long, can contain
// characters a credential store treats specially, and is not something to
// publish into an entry name that other software can list.
func credentialKey(host string) string {
	base := hostKey(host)

	path, err := ConfigPath()
	if err != nil || strings.TrimSpace(path) == "" {
		return base
	}

	sum := sha256.Sum256([]byte(canonicalConfigPath(path)))

	return base + "#" + hex.EncodeToString(sum[:8])
}

// canonicalConfigPath is one spelling for one file.
//
// BB_CONFIG_PATH is taken as written, so one file arrived as a relative path,
// an absolute one, or in another case on a file system that ignores case, and
// each spelling digested to its own key: a credential saved under one was not
// found under another, and config.yaml in two directories shared a key and
// evicted each other (#587). The directory's symlinks are resolved rather than
// the file's, because at the first login the file does not exist yet and the
// directory does.
func canonicalConfigPath(path string) string {
	canonical := filepath.Clean(path)
	if absolute, err := filepath.Abs(canonical); err == nil {
		canonical = absolute
	}
	if directory, err := filepath.EvalSymlinks(filepath.Dir(canonical)); err == nil {
		canonical = filepath.Join(directory, filepath.Base(canonical))
	}
	// Windows keys have always been lowercase, and changing them would lose the
	// credentials stored under them. Everywhere else the file system decides.
	if runtime.GOOS == "windows" {
		return strings.ToLower(canonical)
	}

	return spelledOnDisk(canonical)
}

// spelledOnDisk is an absolute path with each part as the file system holds
// it, as far as the path exists.
//
// macOS ignores case by default, as Windows does, so ~/Config.yaml and
// ~/config.yaml open one file and would otherwise digest to two keys.
// Lowercasing, as Windows does, would change the key of every path that is not
// lowercase already -- bb's own default on macOS is under Library/Application
// Support -- and every credential stored under one would stop being found. A
// path already spelled as it is on disk comes back unchanged and keeps its key,
// and so does every path on a file system that respects case, where each
// existing part is found exactly. A part that does not exist yet is kept as
// written.
func spelledOnDisk(path string) string {
	if !filepath.IsAbs(path) {
		return path
	}

	separator := string(filepath.Separator)
	volume := filepath.VolumeName(path)
	spelled := volume + separator
	parts := strings.Split(strings.TrimLeft(path[len(volume):], separator), separator)
	for index, part := range parts {
		if part == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(spelled, part)); err != nil {
			return filepath.Join(append([]string{spelled}, parts[index:]...)...)
		}
		spelled = filepath.Join(spelled, nameOnDisk(spelled, part))
	}

	return spelled
}

// nameOnDisk is the entry in directory that name refers to: name itself when it
// is there exactly, and otherwise the entry that differs from it only in case.
func nameOnDisk(directory, name string) string {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return name
	}

	onDisk := name
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), name) {
			onDisk = entry.Name()
			if onDisk == name {
				break
			}
		}
	}

	return onDisk
}

// storedSecrets reads the token and password stored for a host.
//
// Entries written before credentialKey existed are keyed by host alone, and a
// user who has one should not have to log in again to keep it. But every
// config file on the machine sees that entry, and only one of them wrote it.
// So it answers only for a config that has nothing of its own: once this config
// holds a scoped token or password, the host-only entry is another config's,
// or this one's from before, superseded. Reading it anyway let a token stored
// before the upgrade override a username and password logged in since, and let
// a second config act as the first (#587).
//
// legacyKeys carries the map key the profile is filed under. For anything bb
// wrote that equals hostKey(profile.URL), but a hand-edited config can hold a
// profile whose URL and key disagree, and reading only by URL would lose a
// credential that is sitting right there.
//
// Aliases need nothing here: resolveStoredHostAlias maps an alias onto the
// canonical profile.URL before any key is built, so an alias never becomes a
// key, and ensureAliasOwnership already refuses to let two hosts in one file
// claim the same one.
func storedSecrets(host string, legacyKeys ...string) (string, string) {
	scoped := credentialKey(host)
	if token, password := keyringValue(scoped, "token"), keyringValue(scoped, "password"); token != "" || password != "" {
		return token, password
	}

	for _, candidate := range append([]string{hostKey(host)}, legacyKeys...) {
		if strings.TrimSpace(candidate) == "" {
			continue
		}
		if token, password := keyringValue(candidate, "token"), keyringValue(candidate, "password"); token != "" || password != "" {
			return token, password
		}
	}

	return "", ""
}

// keyringValue reads one keyring entry, and nothing for one that is absent or
// blank.
func keyringValue(key, suffix string) string {
	secret, err := keyringGet(keyringServiceName, key+":"+suffix)
	if err != nil || strings.TrimSpace(secret) == "" {
		return ""
	}

	return secret
}
