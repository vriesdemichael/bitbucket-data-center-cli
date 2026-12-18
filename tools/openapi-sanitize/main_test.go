package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// collidingSpec has many endpoints sharing the operationId "get", plus one that
// already carries the suffix the sanitizer would otherwise hand out.
func collidingSpec(t *testing.T) string {
	t.Helper()

	paths := map[string]any{}
	for index := 0; index < 12; index++ {
		paths[fmt.Sprintf("/api/latest/thing%02d", index)] = map[string]any{
			"get": map[string]any{"operationId": "get", "responses": map[string]any{}},
		}
	}
	// Already named get_2, so blind suffixing collides with it.
	paths["/api/latest/preclaimed"] = map[string]any{
		"get": map[string]any{"operationId": "get_2", "responses": map[string]any{}},
	}

	spec := map[string]any{
		"openapi":    "3.0.1",
		"info":       map[string]any{"title": "test", "version": "10.2"},
		"paths":      paths,
		"components": map[string]any{"schemas": map[string]any{}},
	}

	dir := t.TempDir()
	input := filepath.Join(dir, "in.json")
	encoded, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	if err := os.WriteFile(input, encoded, 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	return input
}

func sanitizeToMapping(t *testing.T, input string, output string) map[string]string {
	t.Helper()

	if err := sanitize(input, output); err != nil {
		t.Fatalf("sanitize: %v", err)
	}

	content, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}

	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(content, &spec); err != nil {
		t.Fatalf("decode output: %v", err)
	}

	mapping := map[string]string{}
	for path, methods := range spec.Paths {
		for method, op := range methods {
			mapping[op.OperationID] = method + " " + path
		}
	}

	return mapping
}

// Suffixes used to be assigned while ranging over the paths map, and Go
// randomises map iteration, so the same spec produced a different
// operationId-to-endpoint mapping on every run. That silently decided which
// endpoint a generated method such as Get3WithResponse actually called.
func TestSanitizeIsDeterministic(t *testing.T) {
	t.Parallel()

	input := collidingSpec(t)
	dir := t.TempDir()

	first := sanitizeToMapping(t, input, filepath.Join(dir, "out1.json"))
	if len(first) < 13 {
		t.Fatalf("expected every operation to survive, got %d", len(first))
	}

	for run := 2; run <= 8; run++ {
		next := sanitizeToMapping(t, input, filepath.Join(dir, fmt.Sprintf("out%d.json", run)))
		if len(next) != len(first) {
			t.Fatalf("run %d produced %d operations, first run produced %d", run, len(next), len(first))
		}
		for id, endpoint := range first {
			if next[id] != endpoint {
				t.Fatalf("run %d mapped %q to %q, first run mapped it to %q", run, id, next[id], endpoint)
			}
		}
	}
}

// Every operation must end up with a distinct operationId, including when the
// spec already uses the suffix the sanitizer would hand out.
func TestSanitizeProducesUniqueOperationIDs(t *testing.T) {
	t.Parallel()

	input := collidingSpec(t)
	output := filepath.Join(t.TempDir(), "out.json")

	if err := sanitize(input, output); err != nil {
		t.Fatalf("sanitize: %v", err)
	}

	content, err := os.ReadFile(output)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}

	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(content, &spec); err != nil {
		t.Fatalf("decode output: %v", err)
	}

	seen := map[string]string{}
	total := 0
	for path, methods := range spec.Paths {
		for method, op := range methods {
			total++
			canonical := canonicalOperationID(op.OperationID)
			if previous, duplicate := seen[canonical]; duplicate {
				t.Fatalf("operationId %q (canonical %q) reused by %s %s and %s", op.OperationID, canonical, method, path, previous)
			}
			seen[canonical] = method + " " + path
		}
	}

	if total != 13 {
		t.Fatalf("expected 13 operations, got %d", total)
	}
}

func TestUniqueOperationIDSkipsClaimedSuffixes(t *testing.T) {
	t.Parallel()

	seen := map[string]int{
		canonicalOperationID("get"):   1,
		canonicalOperationID("get_2"): 1,
		canonicalOperationID("get_3"): 1,
	}

	if got := uniqueOperationID("get", seen); got != "get_4" {
		t.Fatalf("uniqueOperationID = %q, want %q", got, "get_4")
	}
}

// Path parameters present in the URL template but missing from the operation
// are what OPENAPI-001 exists to repair.
func TestSanitizeInjectsMissingPathParameters(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	input := filepath.Join(dir, "in.json")
	spec := map[string]any{
		"openapi": "3.0.1",
		"info":    map[string]any{"title": "test", "version": "10.2"},
		"paths": map[string]any{
			"/api/latest/projects/{projectKey}/repos/{repositorySlug}/thing": map[string]any{
				"get": map[string]any{"operationId": "getThing", "responses": map[string]any{}},
			},
		},
	}
	encoded, _ := json.Marshal(spec)
	if err := os.WriteFile(input, encoded, 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	output := filepath.Join(dir, "out.json")
	if err := sanitize(input, output); err != nil {
		t.Fatalf("sanitize: %v", err)
	}

	content, _ := os.ReadFile(output)
	var decoded struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name     string `json:"name"`
				In       string `json:"in"`
				Required bool   `json:"required"`
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(content, &decoded); err != nil {
		t.Fatalf("decode output: %v", err)
	}

	params := decoded.Paths["/api/latest/projects/{projectKey}/repos/{repositorySlug}/thing"]["get"].Parameters
	names := map[string]bool{}
	for _, p := range params {
		if p.In == "path" && p.Required {
			names[p.Name] = true
		}
	}
	for _, want := range []string{"projectKey", "repositorySlug"} {
		if !names[want] {
			t.Fatalf("expected required path parameter %q, got %#v", want, params)
		}
	}
}

func TestFixEpochMillisFieldsRewritesNestedAndArrayShapes(t *testing.T) {
	t.Parallel()

	// createdDate appears inline inside request and response bodies as well as
	// in named schemas, so the walk has to reach through nested objects and
	// arrays. Missing one occurrence leaves otherwise-identical anonymous
	// structs incompatible and generation stops compiling.
	spec := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"Outer": map[string]any{
					"properties": map[string]any{
						"createdDate": map[string]any{"type": "string", "format": "date-time"},
						"nested": map[string]any{
							"properties": map[string]any{
								"createdDate": map[string]any{"type": "string", "format": "date-time"},
							},
						},
					},
				},
			},
		},
		"paths": []any{
			map[string]any{
				"createdDate": map[string]any{"type": "string", "format": "date-time"},
			},
		},
	}

	if fixed := fixEpochMillisFields(spec); fixed != 3 {
		t.Fatalf("expected 3 rewrites across nested and array shapes, got %d", fixed)
	}
}

func TestFixEpochMillisFieldsRewritesAPlainStringLastAuthenticated(t *testing.T) {
	t.Parallel()

	// The spec's declaration, verbatim: a string, with the number in quotes as
	// its example.
	lastAuthenticated := map[string]any{"type": "string", "example": "1630041546434", "readOnly": true}
	spec := map[string]any{
		"RestSshKey": map[string]any{
			"properties": map[string]any{"lastAuthenticated": lastAuthenticated},
		},
		// Another field declared a plain string is out of scope.
		"RestOther": map[string]any{
			"properties": map[string]any{"label": map[string]any{"type": "string"}},
		},
	}

	if fixed := fixEpochMillisFields(spec); fixed != 1 {
		t.Fatalf("expected 1 rewrite, got %d", fixed)
	}
	if lastAuthenticated["type"] != "integer" || lastAuthenticated["format"] != "int64" {
		t.Fatalf("lastAuthenticated = %v, want integer/int64", lastAuthenticated)
	}
	if _, kept := lastAuthenticated["example"]; kept {
		t.Fatalf("the quoted example was kept on an integer: %v", lastAuthenticated)
	}
	if lastAuthenticated["readOnly"] != true {
		t.Fatalf("readOnly was lost: %v", lastAuthenticated)
	}
}

func TestFixEpochMillisFieldsLeavesCorrectDeclarationsAlone(t *testing.T) {
	t.Parallel()

	// The rewrite is guarded on the broken shape so an upstream correction is
	// respected rather than forced back to the workaround.
	spec := map[string]any{
		"createdDate": map[string]any{"type": "integer", "format": "int64"},
		"other": map[string]any{
			"expiryDate": map[string]any{"type": "string", "format": "date-time"},
		},
	}

	if fixed := fixEpochMillisFields(spec); fixed != 0 {
		t.Fatalf("expected no rewrites, got %d", fixed)
	}

	// expiryDate must be untouched: its encoding has not been verified.
	other := spec["other"].(map[string]any)
	expiry := other["expiryDate"].(map[string]any)
	if expiry["type"] != "string" {
		t.Fatalf("expiryDate was rewritten despite being out of scope: %v", expiry)
	}
}

func TestFixContentEncodedPathParamsRewritesToSchema(t *testing.T) {
	t.Parallel()

	spec := map[string]any{
		"paths": map[string]any{
			"/branches/info/{commitId}": map[string]any{
				"get": map[string]any{
					"parameters": []any{
						map[string]any{
							"in":   "path",
							"name": "commitId",
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{"type": "string", "maxLength": float64(40)},
								},
							},
						},
					},
				},
			},
		},
	}

	if fixed := fixContentEncodedPathParams(spec); fixed != 1 {
		t.Fatalf("fixed = %d, want 1", fixed)
	}

	param := spec["paths"].(map[string]any)["/branches/info/{commitId}"].(map[string]any)["get"].(map[string]any)["parameters"].([]any)[0].(map[string]any)
	if _, present := param["content"]; present {
		t.Fatal("content map should be removed, or oapi-codegen still emits a json.Marshal")
	}
	schema, ok := param["schema"].(map[string]any)
	if !ok {
		t.Fatalf("schema = %v, want the schema lifted out of the content map", param["schema"])
	}
	if schema["type"] != "string" || schema["maxLength"] != float64(40) {
		t.Fatalf("schema = %v, want the original schema preserved intact", schema)
	}
}

// Parameters that already declare a schema, and parameters outside the path, are
// left exactly as they are: the rewrite is only sound for a path segment.
func TestFixContentEncodedPathParamsLeavesOtherParamsAlone(t *testing.T) {
	t.Parallel()

	spec := map[string]any{
		"paths": map[string]any{
			"/thing/{id}": map[string]any{
				"get": map[string]any{
					"parameters": []any{
						map[string]any{
							"in":      "path",
							"name":    "id",
							"schema":  map[string]any{"type": "string"},
							"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "integer"}}},
						},
						map[string]any{
							"in":      "query",
							"name":    "filter",
							"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "string"}}},
						},
					},
				},
			},
		},
	}

	if fixed := fixContentEncodedPathParams(spec); fixed != 0 {
		t.Fatalf("fixed = %d, want 0", fixed)
	}

	params := spec["paths"].(map[string]any)["/thing/{id}"].(map[string]any)["get"].(map[string]any)["parameters"].([]any)
	pathParam := params[0].(map[string]any)
	if schema := pathParam["schema"].(map[string]any); schema["type"] != "string" {
		t.Fatalf("existing schema was overwritten: %v", schema)
	}
	if _, present := params[1].(map[string]any)["content"]; !present {
		t.Fatal("query parameter content map should be untouched")
	}
}

func TestFixArrayTypedPropertiesWrapsObjectInArray(t *testing.T) {
	t.Parallel()

	spec := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"RestRefSyncStatus": map[string]any{
					"properties": map[string]any{
						"aheadRefs": map[string]any{
							"type":       "object",
							"readOnly":   true,
							"properties": map[string]any{"id": map[string]any{"type": "string"}},
						},
						"enabled": map[string]any{"type": "boolean"},
					},
				},
			},
		},
	}

	if fixed := fixArrayTypedProperties(spec); fixed != 1 {
		t.Fatalf("fixed = %d, want 1 (only the listed property)", fixed)
	}

	properties := spec["components"].(map[string]any)["schemas"].(map[string]any)["RestRefSyncStatus"].(map[string]any)["properties"].(map[string]any)
	wrapped, ok := properties["aheadRefs"].(map[string]any)
	if !ok || wrapped["type"] != "array" {
		t.Fatalf("aheadRefs = %v, want an array schema", properties["aheadRefs"])
	}
	// readOnly describes the field, not the element, so it must not be left behind
	// on the item schema where it would describe each ref instead.
	items, ok := wrapped["items"].(map[string]any)
	if !ok || items["type"] != "object" {
		t.Fatalf("items = %v, want the original object schema", wrapped["items"])
	}
	if wrapped["readOnly"] != true {
		t.Fatal("readOnly should move up to the array")
	}
	if _, present := items["readOnly"]; present {
		t.Fatal("readOnly should not remain on the item schema")
	}
	if enabled := properties["enabled"].(map[string]any); enabled["type"] != "boolean" {
		t.Fatalf("unlisted property was rewritten: %v", enabled)
	}
}

func TestFixArrayTypedResponsesWrapsSchemaInArray(t *testing.T) {
	t.Parallel()

	spec := map[string]any{
		"paths": map[string]any{
			"/gpg/latest/keys": map[string]any{
				"post": map[string]any{
					"operationId": "addKey",
					"responses": map[string]any{
						"200": map[string]any{
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{"$ref": "#/components/schemas/RestGpgKey"},
								},
							},
						},
						"400": map[string]any{
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{"type": "object"},
								},
							},
						},
					},
				},
				"get": map[string]any{
					"operationId": "getKeys",
					"responses": map[string]any{
						"200": map[string]any{
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{"$ref": "#/components/schemas/RestGpgKey"},
								},
							},
						},
					},
				},
			},
		},
	}

	if fixed := fixArrayTypedResponses(spec); fixed != 1 {
		t.Fatalf("fixed = %d, want 1", fixed)
	}

	post := spec["paths"].(map[string]any)["/gpg/latest/keys"].(map[string]any)["post"].(map[string]any)
	responses := post["responses"].(map[string]any)
	ok200 := responses["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	if ok200["type"] != "array" {
		t.Fatalf("200 schema = %v, want an array", ok200)
	}
	if items, _ := ok200["items"].(map[string]any); items["$ref"] != "#/components/schemas/RestGpgKey" {
		t.Fatalf("items = %v, want the original ref", ok200["items"])
	}

	// Only the listed status on the listed operation moves; error responses and
	// other operations on the same path stay as they are.
	bad400 := responses["400"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	if bad400["type"] != "object" {
		t.Fatalf("400 schema was rewritten: %v", bad400)
	}
	get := spec["paths"].(map[string]any)["/gpg/latest/keys"].(map[string]any)["get"].(map[string]any)
	getSchema := get["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	if getSchema["$ref"] != "#/components/schemas/RestGpgKey" {
		t.Fatalf("an unlisted operation was rewritten: %v", getSchema)
	}
}

func restrictionRequestSpec() map[string]any {
	return map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"RestRestrictionRequest": map[string]any{
					"required": []any{"accessKeyIds", "groupNames", "type", "userSlugs"},
					"properties": map[string]any{
						"users":        map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/RestApplicationUser"}},
						"accessKeys":   map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/RestSshAccessKey"}},
						"groups":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"userSlugs":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"groupNames":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"accessKeyIds": map[string]any{"type": "array", "items": map[string]any{"type": "integer", "format": "int32"}},
						"type":         map[string]any{"type": "string"},
					},
				},
			},
		},
	}
}

func TestFixScalarItemPropertiesRewritesObjectItems(t *testing.T) {
	t.Parallel()

	spec := restrictionRequestSpec()
	if fixed := fixScalarItemProperties(spec); fixed != 2 {
		t.Fatalf("fixed = %d, want 2 (users and accessKeys)", fixed)
	}

	properties := schemaProperties(spec, "RestRestrictionRequest")
	users := properties["users"].(map[string]any)["items"].(map[string]any)
	if users["type"] != "string" || users["$ref"] != nil {
		t.Fatalf("users items = %v, want plain strings", users)
	}
	keys := properties["accessKeys"].(map[string]any)["items"].(map[string]any)
	if keys["type"] != "integer" || keys["format"] != "int32" {
		t.Fatalf("accessKeys items = %v, want int32", keys)
	}
	if groups := properties["groups"].(map[string]any)["items"].(map[string]any); groups["type"] != "string" {
		t.Fatalf("groups was rewritten: %v", groups)
	}

	// A spec that already declares scalars is left as it is.
	if fixed := fixScalarItemProperties(spec); fixed != 0 {
		t.Fatalf("second pass fixed = %d, want 0", fixed)
	}
}

func TestRemoveIgnoredRequestPropertiesDropsThemFromRequired(t *testing.T) {
	t.Parallel()

	spec := restrictionRequestSpec()
	if removed := removeIgnoredRequestProperties(spec); removed != 3 {
		t.Fatalf("removed = %d, want 3", removed)
	}

	properties := schemaProperties(spec, "RestRestrictionRequest")
	for _, name := range []string{"userSlugs", "groupNames", "accessKeyIds"} {
		if _, present := properties[name]; present {
			t.Errorf("%s is still declared", name)
		}
	}
	for _, name := range []string{"users", "groups", "accessKeys", "type"} {
		if _, present := properties[name]; !present {
			t.Errorf("%s was removed, and it is not on the list", name)
		}
	}

	required := spec["components"].(map[string]any)["schemas"].(map[string]any)["RestRestrictionRequest"].(map[string]any)["required"]
	if got, _ := json.Marshal(required); string(got) != `["type"]` {
		t.Fatalf("required = %s, want [\"type\"]", got)
	}

	if removed := removeIgnoredRequestProperties(spec); removed != 0 {
		t.Fatalf("second pass removed = %d, want 0", removed)
	}
}

// commentSpec declares a comment the way the published spec does: pending,
// anchored and reply read-only on the comment and on the parent it declares
// inline, the same object inline again as the comment a reaction answers with,
// and a thread whose anchored flag is not read-only.
func commentSpec() map[string]any {
	commentProperties := func() map[string]any {
		return map[string]any{
			"text":     map[string]any{"type": "string"},
			"pending":  map[string]any{"type": "boolean", "readOnly": true},
			"anchored": map[string]any{"type": "boolean", "readOnly": true},
			"reply":    map[string]any{"type": "boolean", "readOnly": true},
		}
	}
	withParent := func() map[string]any {
		properties := commentProperties()
		properties["parent"] = map[string]any{"type": "object", "properties": commentProperties()}

		return properties
	}

	return map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"RestComment": map[string]any{"type": "object", "properties": withParent()},
				"RestUserReaction": map[string]any{"type": "object", "properties": map[string]any{
					"comment": map[string]any{"type": "object", "properties": withParent()},
				}},
				"CommentThread": map[string]any{"type": "object", "properties": map[string]any{
					"anchored": map[string]any{"type": "boolean"},
				}},
			},
		},
	}
}

func TestRemoveUnsentResponsePropertiesReachesInlineCopies(t *testing.T) {
	t.Parallel()

	spec := commentSpec()
	// pending and anchored on the comment and its parent, twice over.
	if removed := removeUnsentResponseProperties(spec); removed != 8 {
		t.Fatalf("removed = %d, want 8", removed)
	}

	comment := schemaProperties(spec, "RestComment")
	reaction := schemaProperties(spec, "RestUserReaction")["comment"].(map[string]any)["properties"].(map[string]any)
	for name, properties := range map[string]map[string]any{
		"comment":                 comment,
		"comment parent":          comment["parent"].(map[string]any)["properties"].(map[string]any),
		"reaction comment":        reaction,
		"reaction comment parent": reaction["parent"].(map[string]any)["properties"].(map[string]any),
	} {
		for _, gone := range []string{"pending", "anchored"} {
			if _, present := properties[gone]; present {
				t.Errorf("%s still declares %s", name, gone)
			}
		}
		for _, kept := range []string{"text", "reply"} {
			if _, present := properties[kept]; !present {
				t.Errorf("%s lost %s, which is not on the list", name, kept)
			}
		}
	}

	if _, present := schemaProperties(spec, "CommentThread")["anchored"]; !present {
		t.Error("CommentThread lost anchored, and it is not on the list")
	}

	// A property a request can set is not read-only, and stays.
	writable := map[string]any{"properties": map[string]any{"pending": map[string]any{"type": "boolean"}}}
	if removed := removeReadOnlyProperty(writable, "pending"); removed != 0 {
		t.Fatalf("removed a writable pending: %v", writable)
	}

	if removed := removeUnsentResponseProperties(spec); removed != 0 {
		t.Fatalf("second pass removed = %d, want 0", removed)
	}
}

func TestRequireRequestPropertiesAddsThemToRequired(t *testing.T) {
	t.Parallel()

	spec := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"RestAutoDeclineSettingsRequest": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"enabled":         map[string]any{"type": "boolean"},
						"inactivityWeeks": map[string]any{"type": "integer", "format": "int32"},
					},
				},
			},
		},
	}
	if added := requireRequestProperties(spec); added != 2 {
		t.Fatalf("added = %d, want 2 (enabled and inactivityWeeks)", added)
	}
	if got, _ := json.Marshal(componentSchema(spec, "RestAutoDeclineSettingsRequest")["required"]); string(got) != `["enabled","inactivityWeeks"]` {
		t.Fatalf("required = %s, want both properties", got)
	}

	// A spec that already requires them is left as it is.
	if added := requireRequestProperties(spec); added != 0 {
		t.Fatalf("second pass added = %d, want 0", added)
	}

	// And one that does not declare the schema gains nothing.
	if added := requireRequestProperties(map[string]any{}); added != 0 {
		t.Fatalf("added = %d to a spec without the schema, want 0", added)
	}
}

func TestOmitUnsetNullablePropertiesKeepsUnsetFieldsOutOfTheRequest(t *testing.T) {
	t.Parallel()

	spec := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"RestWebhook": map[string]any{
					"type":     "object",
					"required": []any{"name"},
					"properties": map[string]any{
						"active": map[string]any{"type": "boolean", "nullable": true},
						"name":   map[string]any{"type": "string", "nullable": true},
						"url":    map[string]any{"type": "string"},
						"author": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"emailAddress": map[string]any{"type": "string", "nullable": true},
							},
						},
					},
				},
			},
		},
	}
	if marked := omitUnsetNullableProperties(spec); marked != 2 {
		t.Fatalf("marked = %d, want 2 (active and the inline emailAddress)", marked)
	}
	properties := schemaProperties(spec, "RestWebhook")
	if properties["active"].(map[string]any)["x-omitempty"] != true {
		t.Fatal("an optional nullable property is not marked x-omitempty")
	}
	inline := properties["author"].(map[string]any)["properties"].(map[string]any)
	if inline["emailAddress"].(map[string]any)["x-omitempty"] != true {
		t.Fatal("an inline optional nullable property is not marked x-omitempty")
	}
	if _, set := properties["name"].(map[string]any)["x-omitempty"]; set {
		t.Fatal("a required nullable property is marked x-omitempty; it must always be sent")
	}
	if _, set := properties["url"].(map[string]any)["x-omitempty"]; set {
		t.Fatal("a property that is not nullable is marked x-omitempty")
	}

	if marked := omitUnsetNullableProperties(spec); marked != 0 {
		t.Fatalf("second pass marked = %d, want 0", marked)
	}
}

func TestFixSchemaPropertyNamesReadsTheDefaultBranchFlagAsItIsSent(t *testing.T) {
	t.Parallel()

	spec := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"RestBranch": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"default":   map[string]any{"type": "boolean"},
						"displayId": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
	fixSchemaPropertyNames(spec)

	properties, _ := componentSchema(spec, "RestBranch")["properties"].(map[string]any)
	if _, renamed := properties["isDefault"]; !renamed {
		t.Errorf("RestBranch has no isDefault, which is the name Bitbucket sends: %v", properties)
	}
	if _, kept := properties["default"]; kept {
		t.Errorf("RestBranch still declares default, which Bitbucket never sends: %v", properties)
	}
	if _, untouched := properties["displayId"]; !untouched {
		t.Errorf("a property that was not renamed went missing: %v", properties)
	}
}

// anyOfSpec declares a repository whose project is a project or a personal
// project, as Bitbucket 11.0 does, the personal one adding an owner.
func anyOfSpec() map[string]any {
	return map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"RestProject": map[string]any{
					"type":     "object",
					"required": []any{"key", "name"},
					"properties": map[string]any{
						"key":  map[string]any{"type": "string", "description": "The project key."},
						"name": map[string]any{"type": "string"},
					},
				},
				"RestPersonalProject": map[string]any{
					"type":     "object",
					"required": []any{"key"},
					"properties": map[string]any{
						"key":   map[string]any{"type": "string", "description": "Worded differently.", "example": "~ALICE"},
						"name":  map[string]any{"type": "string"},
						"owner": map[string]any{"$ref": "#/components/schemas/RestApplicationUser"},
					},
				},
				"RestRepository": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"project": map[string]any{
							"type":        "object",
							"description": "The repository's project.",
							"anyOf": []any{
								map[string]any{"$ref": "#/components/schemas/RestProject"},
								map[string]any{"$ref": "#/components/schemas/RestPersonalProject"},
							},
						},
					},
				},
			},
		},
	}
}

func TestMergeAnyOfObjectsDeclaresEveryAlternativesProperties(t *testing.T) {
	t.Parallel()

	spec := anyOfSpec()
	merged, err := mergeAnyOfObjects(spec)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if merged != 1 {
		t.Fatalf("merged = %d, want 1", merged)
	}

	project := schemaProperties(spec, "RestRepository")["project"].(map[string]any)
	if _, still := project["anyOf"]; still {
		t.Fatalf("the anyOf is still there: %v", project)
	}
	if project["type"] != "object" || project["description"] != "The repository's project." {
		t.Fatalf("the merged object lost its own declaration: %v", project)
	}
	properties := project["properties"].(map[string]any)
	for _, name := range []string{"key", "name", "owner"} {
		if _, declared := properties[name]; !declared {
			t.Errorf("%s is not declared on the merged object: %v", name, properties)
		}
	}
	// Required only where both alternatives require it: a personal project
	// sent without a name must still decode.
	if required, _ := project["required"].([]any); len(required) != 1 || required[0] != "key" {
		t.Errorf("required = %v, want only key", project["required"])
	}

	// The merged properties are copies: rewriting them later, as the other
	// rules do, must not reach the component schema they came from.
	properties["name"].(map[string]any)["type"] = "integer"
	if schemaProperties(spec, "RestProject")["name"].(map[string]any)["type"] != "string" {
		t.Error("the merged object shares its properties with the component schema")
	}
}

func TestMergeAnyOfObjectsRefusesAPropertyDeclaredTwoWays(t *testing.T) {
	t.Parallel()

	spec := anyOfSpec()
	schemaProperties(spec, "RestPersonalProject")["name"] = map[string]any{"type": "integer"}

	_, err := mergeAnyOfObjects(spec)
	if err == nil {
		t.Fatal("two declarations of name were merged by choosing one")
	}
	for _, want := range []string{"RestRepository/properties/project", `"name"`, "RestProject", "RestPersonalProject"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %s: %v", want, err)
		}
	}
}

func TestMergeAnyOfObjectsRefusesAnAlternativeThatIsNotAnObject(t *testing.T) {
	t.Parallel()

	spec := anyOfSpec()
	project := schemaProperties(spec, "RestRepository")["project"].(map[string]any)
	project["anyOf"] = append(project["anyOf"].([]any), map[string]any{"type": "string"})

	if _, err := mergeAnyOfObjects(spec); err == nil {
		t.Fatal("an anyOf with a string alternative was merged as objects")
	}
}

func TestBreakSelfReferencesReadsACommitsParentsAsMinimalCommits(t *testing.T) {
	t.Parallel()

	spec := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"RestCommit": map[string]any{
					"properties": map[string]any{
						"parents": map[string]any{
							"type":  "array",
							"items": map[string]any{"$ref": "#/components/schemas/RestCommit"},
						},
					},
				},
			},
		},
	}

	if broken := breakSelfReferences(spec); broken != 1 {
		t.Fatalf("broken = %d, want 1", broken)
	}
	items := schemaProperties(spec, "RestCommit")["parents"].(map[string]any)["items"].(map[string]any)
	if items["$ref"] != "#/components/schemas/RestMinimalCommit" {
		t.Fatalf("items = %v, want RestMinimalCommit", items)
	}

	// A specification whose parents are not commits again is left alone.
	if broken := breakSelfReferences(spec); broken != 0 {
		t.Fatalf("a second pass rewrote %d properties", broken)
	}
}
