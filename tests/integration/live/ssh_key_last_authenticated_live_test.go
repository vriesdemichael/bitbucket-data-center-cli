//go:build live

package live_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/vriesdemichael/bitbucket-data-center-cli/internal/testsupport"
	"golang.org/x/crypto/ssh"
)

// TestLiveSSHKeyListingsReportTheLastAuthentication covers #913.
//
// Bitbucket records when a key last authenticated, and sends it as a number of
// milliseconds where the published contract declares a string. bb decoded it as
// the string, so every listing failed once one of its keys had been used: a key
// nobody had used yet listed fine, which is why the lifecycle tests, which never
// use their keys, stayed green. Each kind of key logs in once here, over SSH,
// and its listing is read after.
//
// The time is bounded by the server's own clock, read from its Date header on
// either side of the logins, not by this machine's: the instance runs in a
// virtual machine whose clock can drift from the host's.
func TestLiveSSHKeyListingsReportTheLastAuthentication(t *testing.T) {
	t.Parallel()

	harness := newLiveHarness(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	seeded, err := harness.seedRepo(ctx, repoSeed{})
	if err != nil {
		t.Fatalf("seed project with repositories failed: %v", err)
	}
	repo := seeded.Repos[0]
	repoRef := seeded.Key + "/" + repo.Slug
	configureLiveCLIEnv(t, harness, seeded.Key, repo.Slug)
	address := liveSSHAddress(ctx, t, harness, seeded.Key, repo.Slug)

	// The personal key belongs to the user the suite runs as, and the access
	// keys reach the seeded repository with the read permission they get by
	// default: each can list the repository's branches.
	kinds := []*usedKey{
		{
			name:        "personal key",
			add:         func(keyText string) []string { return []string{"ssh-key", "add", keyText} },
			list:        []string{"ssh-key", "list", "--all"},
			remove:      func(id string) []string { return []string{"ssh-key", "remove", id, "--yes"} },
			bitbucketAt: "/rest/ssh/latest/keys?limit=1000",
		},
		{
			name: "repository access key",
			add: func(keyText string) []string {
				return []string{"repo", "ssh-key", "add", keyText, "--repo", repoRef}
			},
			list: []string{"repo", "ssh-key", "list", "--repo", repoRef},
			remove: func(id string) []string {
				return []string{"repo", "ssh-key", "remove", id, "--repo", repoRef, "--yes"}
			},
			bitbucketAt: "/rest/keys/latest/projects/" + seeded.Key + "/repos/" + repo.Slug + "/ssh?limit=1000",
		},
		{
			name: "project access key",
			add: func(keyText string) []string {
				return []string{"repo", "ssh-key", "add", keyText, "--project", seeded.Key}
			},
			list: []string{"repo", "ssh-key", "list", "--project", seeded.Key},
			remove: func(id string) []string {
				return []string{"repo", "ssh-key", "remove", id, "--project", seeded.Key, "--yes"}
			},
			bitbucketAt: "/rest/keys/latest/projects/" + seeded.Key + "/ssh?limit=1000",
		},
	}

	for _, kind := range kinds {
		var keyText string
		keyText, kind.signer = generateSSHKey(t, testsupport.UniqueName("live-suite-comment-"))
		label := testsupport.UniqueName("live-suite-used-")

		added, err := executeLiveCLIUnscoped(t, append([]string{"--json"}, append(kind.add(keyText), "--label", label)...)...)
		if err != nil {
			t.Fatalf("adding the %s failed: %v\n%s", kind.name, err, added)
		}
		addData := decodeJSONMap(t, added)
		keyObject, ok := addData["key"].(map[string]any)
		if !ok {
			keyObject = addData
		}
		kind.id, ok = numericOrStringID(keyObject["id"])
		if !ok {
			t.Fatalf("expected a key id in the add output: %s", added)
		}
		removal := kind.remove(kind.id)
		t.Cleanup(func() {
			_, _ = executeLiveCLIUnscoped(t, append([]string{"--json"}, removal...)...)
		})

		// Unused, the key has no time to report. Without this a time read
		// later could be a leftover rather than this login's.
		unused := listedKey(t, kind.list, kind.id)
		if value, present := unused["lastAuthenticated"]; present {
			t.Fatalf("the %s nobody has used reports lastAuthenticated %v", kind.name, value)
		}
	}

	notBefore := serverTime(ctx, t, harness)
	for _, kind := range kinds {
		authenticateOverSSH(t, address, kind.signer, seeded.Key, repo.Slug)
	}
	notAfter := serverTime(ctx, t, harness).Add(time.Second)

	// Bitbucket keeps logins in memory and writes them down on a schedule, every
	// 60 seconds unless plugin.ssh.last.authenticated.interval says otherwise,
	// so a listing read straight after a login does not have it yet. Wait for
	// Bitbucket to have written each one, read without bb.
	for _, kind := range kinds {
		kind.sent = awaitLastAuthenticated(ctx, t, harness, kind)
	}

	for _, kind := range kinds {
		t.Run(kind.name, func(t *testing.T) {
			used := listedKey(t, kind.list, kind.id)
			reported, ok := used["lastAuthenticated"].(float64)
			if !ok {
				t.Fatalf("lastAuthenticated = %#v after the key logged in, want a number of milliseconds", used["lastAuthenticated"])
			}
			if int64(reported) != kind.sent {
				t.Errorf("bb reports lastAuthenticated %d, Bitbucket sent %d", int64(reported), kind.sent)
			}

			at := time.UnixMilli(int64(reported))
			if at.Before(notBefore) || at.After(notAfter) {
				t.Errorf("lastAuthenticated is %s, outside the logins, which the server timed between %s and %s",
					at.UTC().Format(time.RFC3339Nano), notBefore.UTC().Format(time.RFC3339), notAfter.UTC().Format(time.RFC3339))
			}
		})
	}
}

// usedKey is one kind of SSH key the test logs in with, and what it learns.
type usedKey struct {
	name        string
	add         func(keyText string) []string
	list        []string
	remove      func(id string) []string
	bitbucketAt string // where Bitbucket lists this kind of key, read without bb

	signer ssh.Signer
	id     string
	sent   int64 // lastAuthenticated as Bitbucket sent it
}

// awaitLastAuthenticated reads the key from Bitbucket, without bb, until it
// carries the time of its last login, and returns that time as Bitbucket sent
// it: a number of milliseconds.
func awaitLastAuthenticated(ctx context.Context, t *testing.T, harness *liveHarness, key *usedKey) int64 {
	t.Helper()

	// Two of Bitbucket's 60-second intervals and some: a login can land just
	// after one write.
	deadline := time.Now().Add(150 * time.Second)
	for {
		raw, err := harness.liveJSON(ctx, http.MethodGet, key.bitbucketAt, nil)
		if err != nil {
			t.Fatalf("reading the %s from Bitbucket failed: %v", key.name, err)
		}
		stored, ok := findByID(raw["values"], key.id)
		if !ok {
			t.Fatalf("the %s %s is not in Bitbucket's own listing: %v", key.name, key.id, raw)
		}
		if value, present := stored["lastAuthenticated"]; present {
			sent, ok := value.(float64)
			if !ok {
				t.Fatalf("Bitbucket sent the %s's lastAuthenticated as %#v", key.name, value)
			}
			return int64(sent)
		}
		if time.Now().After(deadline) {
			t.Fatalf("Bitbucket had not recorded the %s's login after %s: %v", key.name, 150*time.Second, stored)
		}

		select {
		case <-ctx.Done():
			t.Fatalf("waiting for Bitbucket to record the %s's login: %v", key.name, ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
}

// listedKey runs a key listing and returns the key with the id given.
func listedKey(t *testing.T, args []string, keyID string) map[string]any {
	t.Helper()

	output, err := executeLiveCLIUnscoped(t, append([]string{"--json"}, args...)...)
	if err != nil {
		t.Fatalf("bb %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}
	key, ok := listedKeyByID(t, output, keyID)
	if !ok {
		t.Fatalf("key %s is not in bb %s: %s", keyID, strings.Join(args, " "), output)
	}

	return key
}

// generateSSHKey returns a fresh authorized_keys line and the private key that
// logs in with it.
func generateSSHKey(t *testing.T, comment string) (string, ssh.Signer) {
	t.Helper()

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key failed: %v", err)
	}
	sshPublicKey, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatalf("convert to ssh public key failed: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatalf("make a signer from the private key failed: %v", err)
	}

	line := fmt.Sprintf("%s %s %s",
		sshPublicKey.Type(),
		base64.StdEncoding.EncodeToString(sshPublicKey.Marshal()),
		comment,
	)

	return line, signer
}

// authenticateOverSSH logs in to the instance's SSH server with the key and
// lists the repository's branches, as `git ls-remote` does.
//
// It is Go's SSH client rather than git's, so the test needs no ssh binary and
// runs the same on every system.
func authenticateOverSSH(t *testing.T, address string, signer ssh.Signer, projectKey, repositorySlug string) {
	t.Helper()

	client, err := ssh.Dial("tcp", address, &ssh.ClientConfig{
		User: "git",
		Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		// The instance's host key is made when it is provisioned, so there is
		// none to know in advance; the test is about the client key.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         30 * time.Second,
	})
	if err != nil {
		t.Fatalf("logging in over SSH at %s with the key failed: %v", address, err)
	}
	defer func() { _ = client.Close() }()

	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("opening an SSH session failed: %v", err)
	}
	defer func() { _ = session.Close() }()

	// A flush packet after the advertisement: the branches are all this asks
	// for, as ls-remote does, so the server ends the upload there.
	session.Stdin = strings.NewReader("0000")
	advertisement, err := session.Output(fmt.Sprintf("git-upload-pack '/%s/%s.git'", strings.ToLower(projectKey), repositorySlug))
	if err != nil {
		t.Fatalf("listing the repository over SSH failed: %v\n%s", err, advertisement)
	}
	if !strings.Contains(string(advertisement), "refs/heads/") {
		t.Fatalf("the repository advertised no branch over SSH: %q", advertisement)
	}
}

// serverTime is the instance's clock, to the second, from its Date header.
func serverTime(ctx context.Context, t *testing.T, harness *liveHarness) time.Time {
	t.Helper()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(harness.config.BitbucketURL, "/")+"/status", nil)
	if err != nil {
		t.Fatalf("build the status request: %v", err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("reading the server's clock failed: %v", err)
	}
	_ = response.Body.Close()

	at, err := http.ParseTime(response.Header.Get("Date"))
	if err != nil {
		t.Fatalf("the server's Date header %q is not a time: %v", response.Header.Get("Date"), err)
	}

	return at
}

// liveSSHAddress is where this machine reaches the instance's SSH server, as
// host:port.
//
// This checkout's own instance is reached on the port Docker mapped, which
// scripts/stack.sh records: in a linked worktree it is not the 7999 Bitbucket
// names in its links. Any other server is reached where its SSH clone link
// says.
func liveSSHAddress(ctx context.Context, t *testing.T, harness *liveHarness, projectKey, repositorySlug string) string {
	t.Helper()

	if judgesStackInstance(liveInstanceURL(), os.Getenv(stackInstanceURLVariable)) {
		recorded := strings.TrimSpace(os.Getenv(stackInstanceSSHVariable))
		if recorded == "" {
			t.Fatalf("this checkout's instance file records no SSH address; run 'task stack:up', which writes it")
		}
		return hostPort(t, recorded)
	}

	repository, err := harness.liveJSON(ctx, http.MethodGet,
		"/rest/api/latest/projects/"+projectKey+"/repos/"+repositorySlug, nil)
	if err != nil {
		t.Fatalf("reading the repository's clone links failed: %v", err)
	}
	links, _ := repository["links"].(map[string]any)
	clones, _ := links["clone"].([]any)
	for _, clone := range clones {
		link, _ := clone.(map[string]any)
		if link["name"] == "ssh" {
			if href, ok := link["href"].(string); ok {
				return hostPort(t, href)
			}
		}
	}

	t.Fatalf("the server advertises no SSH clone link, so it has SSH access turned off: %v", clones)
	return ""
}

// hostPort reads host:port from an ssh:// URL, with SSH's own port when it
// names none.
func hostPort(t *testing.T, raw string) string {
	t.Helper()

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		t.Fatalf("%q is not an SSH address: %v", raw, err)
	}
	if port := parsed.Port(); port != "" {
		return net.JoinHostPort(parsed.Hostname(), port)
	}

	return net.JoinHostPort(parsed.Hostname(), "22")
}
