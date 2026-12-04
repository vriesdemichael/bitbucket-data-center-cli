package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// What bb relies on go-sdk for on the wire, where its own types cannot show
// it: resultType is unexported, and go-sdk's client never declares a version
// the server negotiates down. Both were wrong in go-sdk v1.8.0 (go-sdk#1225,
// go-sdk#1258), so these read the messages themselves.

// wireLog collects what a logging transport writes, one message per line.
type wireLog struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (w *wireLog) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.data.Write(p)
}

// received is each message the client read, decoded.
func (w *wireLog) received(t *testing.T) []map[string]any {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()

	var messages []map[string]any
	for _, line := range strings.Split(w.data.String(), "\n") {
		raw, found := strings.CutPrefix(line, "read: ")
		if !found {
			continue
		}
		var message map[string]any
		if err := json.Unmarshal([]byte(raw), &message); err != nil {
			t.Fatalf("a logged message is not JSON: %v\n%s", err, raw)
		}
		messages = append(messages, message)
	}

	return messages
}

// A call outside the scope is answered by the governance middleware, without
// the call being dispatched. The 2026-07-28 revision requires resultType on
// every result, and go-sdk v1.8.0 added it only when it dispatched a call, so
// a scope denial went out without one.
func TestAScopeDenialCarriesAResultType(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := NewServer(ServerOptions{
		Name: "bb", Version: "test", Clients: testClients(t),
		Scope: Scope{ProjectKey: "PROJ"},
	}).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Wait() })

	log := &wireLog{}
	client := mcp.NewClient(&mcp.Implementation{Name: "bb-test", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcp.LoggingTransport{Transport: clientTransport, Writer: log}, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_pull_request",
		Arguments: map[string]any{"project": "OTHER", "repo": "payments", "pr_id": 1},
	})
	if err != nil {
		t.Fatalf("get_pull_request: %v", err)
	}
	if !result.IsError || !strings.Contains(resultText(result), "OTHER") {
		t.Fatalf("a call outside the scope should be denied, naming the project; got %q", resultText(result))
	}

	var denial map[string]any
	for _, message := range log.received(t) {
		answer, _ := message["result"].(map[string]any)
		if answer["isError"] == true {
			denial = answer
		}
	}
	if denial == nil {
		t.Fatalf("the denial is not among what the client read: %v", log.received(t))
	}
	if denial["resultType"] != "complete" {
		t.Errorf("the scope denial went out with resultType %v, want complete: %v", denial["resultType"], denial)
	}
}

// wire is a client that writes its messages by hand, for what go-sdk's own
// client never sends.
type wire struct {
	t    *testing.T
	conn mcp.Connection
}

func (w wire) send(message string) {
	w.t.Helper()
	decoded, err := jsonrpc.DecodeMessage([]byte(message))
	if err != nil {
		w.t.Fatalf("the message to send is not JSON-RPC: %v\n%s", err, message)
	}
	if err := w.conn.Write(context.Background(), decoded); err != nil {
		w.t.Fatalf("send: %v", err)
	}
}

func (w wire) receive() map[string]any {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	message, err := w.conn.Read(ctx)
	if err != nil {
		w.t.Fatalf("receive: %v", err)
	}
	encoded, err := jsonrpc.EncodeMessage(message)
	if err != nil {
		w.t.Fatalf("encode what was received: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		w.t.Fatalf("what was received is not JSON: %v\n%s", err, encoded)
	}

	return decoded
}

// A client that declares 2026-07-28 in initialize is negotiated down to a
// handshake-era revision, which has no input_required result. A tool that asks
// has to reach it through elicitation/create. go-sdk v1.8.0 served the session
// by the version the client declared, and answered input_required.
func TestASessionNegotiatedDownIsAskedThroughElicitation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := NewServer(testServer(t)).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Wait() })
	conn, err := clientTransport.Connect(ctx)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := wire{t: t, conn: conn}

	client.send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28",` +
		`"capabilities":{"elicitation":{"form":{}}},"clientInfo":{"name":"bb-wire","version":"test"}}}`)
	initialized, _ := client.receive()["result"].(map[string]any)
	negotiated, _ := initialized["protocolVersion"].(string)
	if negotiated == "" || negotiated >= "2026-07-28" {
		t.Fatalf("initialize answered protocol %q, want a handshake-era revision: %v", negotiated, initialized)
	}
	client.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	arguments, _ := json.Marshal(tagArguments)
	client.send(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_tag","arguments":` + string(arguments) + `}}`)

	asked := client.receive()
	if asked["method"] != "elicitation/create" {
		t.Fatalf("the server answered %v, want it to ask through elicitation/create", asked)
	}
	question, _ := asked["params"].(map[string]any)
	if message, _ := question["message"].(string); !strings.Contains(message, `"v1.2.3"`) {
		t.Errorf("the question is %q, want it to name v1.2.3", message)
	}

	id, _ := json.Marshal(asked["id"])
	client.send(`{"jsonrpc":"2.0","id":` + string(id) + `,"result":{"action":"accept","content":{"` + confirmKey + `":true}}}`)

	answer := client.receive()
	result, _ := answer["result"].(map[string]any)
	if _, labelled := result["resultType"]; labelled {
		t.Errorf("the answer carries a resultType, which %s does not have: %v", negotiated, result)
	}
	content, _ := json.Marshal(result["content"])
	if result["isError"] != true || !strings.Contains(string(content), createTagRan) {
		t.Errorf("an accepted create_tag should have run, and failed at the transport; got %v", answer)
	}
}
