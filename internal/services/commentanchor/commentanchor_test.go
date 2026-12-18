package commentanchor

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	apperrors "github.com/vriesdemichael/bitbucket-data-center-cli/internal/domain/errors"
	openapigenerated "github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi/generated"
)

func TestValidateRules(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		options Options
		names   Names
		want    string
	}{
		{
			name:    "line without path",
			options: Options{Line: 10},
			names:   APINames,
			want:    "line requires path for an inline comment",
		},
		{
			name:    "path without line",
			options: Options{Path: "a.go"},
			names:   APINames,
			want:    "path requires a positive line for an inline comment",
		},
		{
			name:    "negative line",
			options: Options{Path: "a.go", Line: -3},
			names:   APINames,
			want:    "path requires a positive line for an inline comment",
		},
		{
			name:    "parent with anchor",
			options: Options{Path: "a.go", Line: 1, ParentID: 7},
			names:   APINames,
			want:    "parent_id cannot be combined with path/line",
		},
		{
			name:    "line type without anchor",
			options: Options{LineType: "ADDED"},
			names:   APINames,
			want:    "line_type only applies to inline comments",
		},
		{
			name:    "parent with blocker",
			options: Options{ParentID: 7, Blocker: true},
			names:   APINames,
			want:    "parent_id cannot be combined with blocker",
		},
		{
			name:    "unknown line type",
			options: Options{Path: "a.go", Line: 1, LineType: "SIDEWAYS"},
			names:   APINames,
			want:    "line_type must be ADDED, REMOVED, or CONTEXT",
		},
		// The CLI says --line-type and --parent-id, the API says line_type and
		// parent_id. Same rules, the caller's vocabulary.
		{
			name:    "cli names on line type",
			options: Options{LineType: "ADDED"},
			names:   CLINames,
			want:    "line-type only applies to inline comments",
		},
		{
			name:    "cli names on parent",
			options: Options{ParentID: 7, Blocker: true},
			names:   CLINames,
			want:    "parent-id cannot be combined with blocker",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := Validate(testCase.options, testCase.names)
			if err == nil {
				t.Fatalf("expected a validation error for %#v", testCase.options)
			}
			if !apperrors.IsKind(err, apperrors.KindValidation) {
				t.Fatalf("expected a validation kind, got %v", err)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("expected %q, got %q", testCase.want, err.Error())
			}
		})
	}
}

func TestValidateAccepts(t *testing.T) {
	t.Parallel()

	for _, options := range []Options{
		{},                      // plain pull-request comment
		{ParentID: 7},           // reply
		{Path: "a.go", Line: 1}, // anchor, default line type
		{Path: "pkg/a.go", Line: 12, LineType: "removed"}, // case-insensitive
		{Path: "a.go", Line: 1, Blocker: true},            // anchored task
		{Path: "a.go", Line: 1, LineType: "  CONTEXT  "},  // padded
	} {
		if err := Validate(options, APINames); err != nil {
			t.Errorf("expected %#v to be accepted, got %v", options, err)
		}
	}
}

func TestPayloadShape(t *testing.T) {
	t.Parallel()

	// anchor.path must be a plain string. The generated model describes the
	// object Bitbucket returns, and building the request from that shape leaves
	// the comment unanchored.
	fields, err := Payload(Options{Path: " pkg/foo/bar.go ", Line: 42}, APINames)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	anchor, ok := fields["anchor"].(map[string]any)
	if !ok {
		t.Fatalf("expected an anchor, got %#v", fields)
	}
	if anchor["path"] != "pkg/foo/bar.go" {
		t.Fatalf("expected a trimmed string path, got %#v", anchor["path"])
	}
	if anchor["line"] != 42 || anchor["lineType"] != "ADDED" || anchor["fileType"] != "TO" || anchor["diffType"] != "EFFECTIVE" {
		t.Fatalf("unexpected anchor: %#v", anchor)
	}
	if _, exists := fields["parent"]; exists {
		t.Fatalf("an anchor must not carry a parent: %#v", fields)
	}

	// A removed line only exists in the original file, so it anchors against the
	// FROM side.
	fields, err = Payload(Options{Path: "a.go", Line: 5, LineType: "REMOVED"}, APINames)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if anchor := fields["anchor"].(map[string]any); anchor["fileType"] != "FROM" {
		t.Fatalf("expected fileType FROM for a removed line, got %#v", anchor)
	}

	fields, err = Payload(Options{ParentID: 55}, APINames)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	parent, ok := fields["parent"].(map[string]any)
	if !ok || parent["id"] != int64(55) {
		t.Fatalf("expected a parent id, got %#v", fields)
	}
	if _, exists := fields["anchor"]; exists {
		t.Fatalf("a reply must not carry an anchor: %#v", fields)
	}

	// A plain comment adds nothing to the body.
	fields, err = Payload(Options{}, APINames)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fields != nil {
		t.Fatalf("expected no extra fields for a plain comment, got %#v", fields)
	}

	if _, err := Payload(Options{Path: "a.go"}, APINames); err == nil {
		t.Fatal("Payload must reject what Validate rejects")
	}
}

func TestNormalizeLineType(t *testing.T) {
	t.Parallel()

	for input, want := range map[string]string{
		"":          "ADDED",
		"  ":        "ADDED",
		"added":     "ADDED",
		"REMOVED":   "REMOVED",
		" context ": "CONTEXT",
	} {
		got, err := NormalizeLineType(input, APINames)
		if err != nil {
			t.Errorf("NormalizeLineType(%q): unexpected error %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("NormalizeLineType(%q) = %q, want %q", input, got, want)
		}
	}

	if _, err := NormalizeLineType("SIDEWAYS", APINames); err == nil {
		t.Fatal("expected an error for an unknown line type")
	}
}

func TestExplainRejection(t *testing.T) {
	t.Parallel()

	anchored := Options{Path: "pkg/foo/bar.go", Line: 157}
	serverErr := apperrors.New(apperrors.KindValidation, "bitbucket API returned 400: anchor invalid", nil)

	explained := ExplainRejection(serverErr, anchored)
	if explained == nil {
		t.Fatal("expected an error back")
	}
	for _, want := range []string{
		"pkg/foo/bar.go:157",
		"line type ADDED",
		"only accepted on a line that appears in the pull request diff",
		"anchor invalid", // the server's own words survive as the cause
	} {
		if !strings.Contains(explained.Error(), want) {
			t.Errorf("expected %q in %q", want, explained.Error())
		}
	}
	if !errors.Is(explained, serverErr) {
		t.Error("the original error must remain in the chain")
	}

	if ExplainRejection(nil, anchored) != nil {
		t.Error("a nil error must stay nil")
	}

	// Nothing to do with the anchor: a plain comment, or a failure that is not
	// the server rejecting the anchor. Dressing either up in anchor advice
	// sends the reader the wrong way.
	plain := ExplainRejection(serverErr, Options{})
	// Identity, not matching: "left alone" means the same error value, and
	// errors.Is would accept a wrapped one.
	//nolint:errorlint // deliberate identity comparison
	if plain != serverErr {
		t.Error("a non-inline comment must be left alone")
	}
	transient := apperrors.New(apperrors.KindTransient, "connection reset", nil)
	//nolint:errorlint // deliberate identity comparison, as above
	if ExplainRejection(transient, anchored) != transient {
		t.Error("a non-validation failure must be left alone")
	}
}

func TestNormalizeResponsePaths(t *testing.T) {
	t.Parallel()

	raw := json.RawMessage(`{
		"id": 1,
		"anchor": {"line": 4, "path": {"components": ["pkg", "foo", "bar.go"], "name": "bar.go", "parent": "pkg/foo"},
		           "srcPath": {"name": "old.go", "parent": "pkg/foo"}},
		"comments": [
			{"id": 2, "anchor": {"path": {"components": ["nested", "reply.go"]}}}
		]
	}`)

	normalized, err := NormalizeResponsePaths(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(normalized, &decoded); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	anchor := decoded["anchor"].(map[string]any)
	if anchor["path"] != "pkg/foo/bar.go" {
		t.Fatalf("path = %#v, want the components joined", anchor["path"])
	}
	if anchor["srcPath"] != "pkg/foo/old.go" {
		t.Fatalf("srcPath = %#v, want parent and name joined", anchor["srcPath"])
	}

	// Replies carry anchors of their own, and one bad one fails the whole decode.
	reply := decoded["comments"].([]any)[0].(map[string]any)
	if path := reply["anchor"].(map[string]any)["path"]; path != "nested/reply.go" {
		t.Fatalf("expected nested replies to be rewritten, got %#v", reply)
	}

	// String paths, which is what Bitbucket sends, are left exactly as they are.
	stringForm := json.RawMessage(`{"anchor":{"path":"a.go","srcPath":"b/a.go"}}`)
	unchanged, err := NormalizeResponsePaths(stringForm)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(unchanged) != string(stringForm) {
		t.Fatalf("expected the string form to be untouched, got %s", unchanged)
	}
}

func TestPathStringFromObject(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		name   string
		object map[string]any
		want   string
		whole  bool
	}{
		{"components win", map[string]any{"components": []any{"a", "b", "c.go"}, "name": "other.go", "parent": "x"}, "a/b/c.go", true},
		{"parent and name", map[string]any{"name": "c.go", "parent": "a/b"}, "a/b/c.go", true},
		{"a file at the root", map[string]any{"name": "README", "parent": ""}, "README", true},
		{"a bare name is not a path", map[string]any{"name": "c.go"}, "", false},
		{"nothing to go on", map[string]any{}, "", false},
		{"components that are not strings", map[string]any{"components": []any{1, 2}}, "", false},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			got, whole := PathStringFromObject(testCase.object)
			if got != testCase.want || whole != testCase.whole {
				t.Fatalf("PathStringFromObject(%v) = %q, %v; want %q, %v", testCase.object, got, whole, testCase.want, testCase.whole)
			}
		})
	}
}

// TestNormalizeAnchorPathsDropsAPartialObject keeps a bare file name from being
// published as a repository-relative path.
func TestNormalizeAnchorPathsDropsAPartialObject(t *testing.T) {
	t.Parallel()

	anchor := map[string]any{"line": 3.0, "path": map[string]any{"name": "root.go"}}
	if !NormalizeAnchorPaths(anchor) {
		t.Fatal("a partial object was reported as unchanged")
	}
	if _, present := anchor["path"]; present {
		t.Fatalf("path = %#v, want it removed", anchor["path"])
	}
	if anchor["line"] != 3.0 {
		t.Fatalf("the rest of the anchor was touched: %#v", anchor)
	}
}

// TestNormalizeResponsePathsRepairsAPageOfComments covers the shape a listing
// has: every entry, and every reply nested in one, is reached.
func TestNormalizeResponsePathsRepairsAPageOfComments(t *testing.T) {
	t.Parallel()

	page := []byte(`{"isLastPage":true,"values":[
		{"id":1,"anchor":{"path":{"components":["internal","cli","root.go"]},"srcPath":{"components":["internal","cli","old.go"]},"line":4},
		 "comments":[{"id":2,"anchor":{"path":{"components":["internal","cli","root.go"]}}}]},
		{"id":3,"text":"no anchor at all"},
		{"id":4,"anchor":{"path":"docs/README.md","line":1}}
	]}`)

	normalized, err := NormalizeResponsePaths(page)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}

	// The page decodes into the generated model, which is the point.
	var typed struct {
		Values []openapigenerated.RestComment `json:"values"`
	}
	if err := json.Unmarshal(normalized, &typed); err != nil {
		t.Fatalf("the repaired page still does not decode: %v", err)
	}
	if len(typed.Values) != 3 {
		t.Fatalf("typed values = %+v", typed.Values)
	}

	first := typed.Values[0]
	if first.Anchor == nil || first.Anchor.Path == nil || *first.Anchor.Path != "internal/cli/root.go" {
		t.Fatalf("first anchor = %+v", first.Anchor)
	}
	// srcPath too: a renamed file carries both, and only repairing one leaves
	// the decode failing on the other.
	if first.Anchor.SrcPath == nil || *first.Anchor.SrcPath != "internal/cli/old.go" {
		t.Errorf("srcPath = %v", first.Anchor.SrcPath)
	}
	replies := first.Comments
	if replies == nil || len(*replies) != 1 || (*replies)[0].Anchor == nil || (*replies)[0].Anchor.Path == nil ||
		*(*replies)[0].Anchor.Path != "internal/cli/root.go" {
		t.Errorf("a nested reply's anchor was not rewritten: %+v", replies)
	}

	if last := typed.Values[2]; last.Anchor == nil || last.Anchor.Path == nil || *last.Anchor.Path != "docs/README.md" {
		t.Errorf("a string path did not survive the repair: %+v", last.Anchor)
	}
}

// TestNormalizeResponsePathsLeavesUntouchedPayloadsAlone keeps the repair from
// rewriting what is already correct.
func TestNormalizeResponsePathsLeavesUntouchedPayloadsAlone(t *testing.T) {
	t.Parallel()

	// Already a string: re-encoding it would reorder keys for no reason.
	already := []byte(`{"id":1,"anchor":{"path":"internal/cli/root.go"}}`)
	normalized, err := NormalizeResponsePaths(already)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if string(normalized) != string(already) {
		t.Errorf("an already-correct payload was rewritten:\n got %s\nwant %s", normalized, already)
	}

	// An empty page has nothing to repair.
	empty := []byte(`{"isLastPage":true,"values":[]}`)
	if normalized, err := NormalizeResponsePaths(empty); err != nil || string(normalized) != string(empty) {
		t.Errorf("empty page = %s, %v", normalized, err)
	}

	// A JSON array is not a comment or a page, and is returned as it came.
	array := []byte(`[1,2,3]`)
	if normalized, err := NormalizeResponsePaths(array); err != nil || string(normalized) != string(array) {
		t.Errorf("array = %s, %v", normalized, err)
	}

	if _, err := NormalizeResponsePaths([]byte(`not json`)); err == nil {
		t.Error("invalid JSON was accepted")
	}
}
