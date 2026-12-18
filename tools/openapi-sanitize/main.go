package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var pathParameterPattern = regexp.MustCompile(`\{([^{}]+)\}`)
var nonAlnumPattern = regexp.MustCompile(`[^a-zA-Z0-9]+`)

func main() {
	inputPath := flag.String("in", "", "input OpenAPI JSON path")
	outputPath := flag.String("out", "", "output OpenAPI JSON path")
	flag.Parse()

	if *inputPath == "" || *outputPath == "" {
		exitWithErr(errors.New("both -in and -out are required"))
	}

	if err := sanitize(*inputPath, *outputPath); err != nil {
		exitWithErr(err)
	}
}

func sanitize(inputPath, outputPath string) error {
	payload, err := os.ReadFile(inputPath)
	if err != nil {
		return fmt.Errorf("read input: %w", err)
	}

	var spec map[string]any
	if err := json.Unmarshal(payload, &spec); err != nil {
		return fmt.Errorf("unmarshal spec: %w", err)
	}

	paths, ok := spec["paths"].(map[string]any)
	if !ok {
		return errors.New("spec paths missing or invalid")
	}

	fixedOperations := 0
	renamedOperationIDs := 0
	seenOperationIDs := map[string]int{}

	// Iterate paths in sorted order. Collision suffixes are assigned in
	// iteration order, so ranging over the map directly made the generated
	// client nondeterministic: the same spec produced different
	// operationId-to-endpoint mappings on every run, silently rewiring which
	// endpoint a suffixed method such as Get3WithResponse actually calls.
	// Nothing caught it because models:verify and client:verify are not run by
	// CI.
	sortedPaths := make([]string, 0, len(paths))
	for rawPath := range paths {
		sortedPaths = append(sortedPaths, rawPath)
	}
	sort.Strings(sortedPaths)

	for _, rawPath := range sortedPaths {
		rawPathItem := paths[rawPath]
		pathItem, ok := rawPathItem.(map[string]any)
		if !ok {
			continue
		}

		requiredParams := requiredPathParams(rawPath)

		for _, method := range []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"} {
			rawOp, exists := pathItem[method]
			if !exists {
				continue
			}

			op, ok := rawOp.(map[string]any)
			if !ok {
				continue
			}

			operationID, _ := op["operationId"].(string)
			if operationID == "" {
				operationID = operationIDFromPath(method, rawPath)
				op["operationId"] = operationID
			}

			canonicalID := canonicalOperationID(operationID)
			if seenOperationIDs[canonicalID] > 0 {
				renamedOperationIDs++
				operationID = uniqueOperationID(operationID, seenOperationIDs)
				op["operationId"] = operationID
				canonicalID = canonicalOperationID(operationID)
			}
			seenOperationIDs[canonicalID]++

			declared := declaredPathParamNames(op["parameters"])
			added := false
			for _, name := range requiredParams {
				if _, present := declared[name]; present {
					continue
				}
				op["parameters"] = appendParameter(op["parameters"], name)
				declared[name] = struct{}{}
				added = true
			}
			if added {
				fixedOperations++
			}
		}
	}

	mergedAnyOfs, err := mergeAnyOfObjects(spec)
	if err != nil {
		return fmt.Errorf("merge anyOf: %w", err)
	}
	brokenSelfReferences := breakSelfReferences(spec)
	fixedSchemaFields := fixEpochMillisFields(spec)
	fixedPathParams := fixContentEncodedPathParams(spec)
	renamedProperties := fixSchemaPropertyNames(spec)
	fixedArrayProperties := fixArrayTypedProperties(spec)
	fixedArrayResponses := fixArrayTypedResponses(spec)
	fixedScalarItems := fixScalarItemProperties(spec)
	removedIgnoredProperties := removeIgnoredRequestProperties(spec)
	removedUnsentProperties := removeUnsentResponseProperties(spec)
	requiredProperties := requireRequestProperties(spec)
	omittedNullables := omitUnsetNullableProperties(spec)

	output, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal sanitized spec: %w", err)
	}

	if err := os.WriteFile(outputPath, output, 0o644); err != nil {
		return fmt.Errorf("write output: %w", err)
	}

	fmt.Printf(
		"sanitized OpenAPI spec; fixed operations=%d renamed operationIds=%d merged anyOfs=%d broken self references=%d fixed schema fields=%d fixed path params=%d renamed properties=%d fixed array properties=%d fixed array responses=%d fixed scalar items=%d removed ignored properties=%d removed unsent properties=%d required properties=%d omitted nullables=%d\n",
		fixedOperations, renamedOperationIDs, mergedAnyOfs, brokenSelfReferences, fixedSchemaFields, fixedPathParams, renamedProperties, fixedArrayProperties, fixedArrayResponses, fixedScalarItems, removedIgnoredProperties, removedUnsentProperties, requiredProperties, omittedNullables,
	)
	return nil
}

// epochMillisSchemaFields lists schema properties that Atlassian's spec declares
// as string/date-time but which the server actually returns as epoch
// milliseconds.
//
// The mismatch is not cosmetic: oapi-codegen emits *time.Time for a date-time
// field, and time.Time.UnmarshalJSON only accepts an RFC 3339 string, so every
// response carrying the field fails to decode with
// "Time.UnmarshalJSON: input is not a JSON string". For RestAccessToken this
// made `bb auth token create` fail outright against a real server even though
// the request succeeded.
//
// Every other createdDate in the spec is already declared as an integer, so
// these entries are upstream inconsistencies rather than a deliberate encoding.
// Only schemas whose encoding has been confirmed against a running Bitbucket
// are listed. Roughly twenty other schemas declare string/date-time fields with
// the same suspect shape, but each needs verifying against a real response
// before being rewritten — see the follow-up issue referenced in
// docs/openapi/fixes.yaml.
// epochMillisFieldNames lists property names that Bitbucket always encodes as
// epoch milliseconds, applied wherever they appear in the spec.
//
// Scope is a field name rather than a schema path for two reasons. The spec
// declares createdDate as an integer in 16 places and as string/date-time in 11
// — the date-time declarations are the inconsistency, not a distinct encoding.
// And the same object shape appears inline in several request and response
// bodies, which oapi-codegen emits as anonymous structs; rewriting only some of
// them makes otherwise-identical shapes incompatible and the generated code
// stops compiling.
//
// Only names whose encoding has been observed against a running Bitbucket are
// listed. Other date fields in the spec (expiryDate, lastSeenDate,
// lockAcquireTime and similar) are left alone until someone confirms what the
// server actually sends for them.
//
// lastSync is here for the second reason rather than the first: the spec types
// it as a bare number, and bb decoded it as one for a year. A float32 mantissa
// is 24 bits, so an epoch millisecond quantises to 131072 ms steps -- every fork
// sync time bb reported was up to a minute out, and nothing said so.
//
// lastAuthenticated, an SSH key's last use, is declared a plain string whose
// example is an epoch millisecond in quotes. The server sends the number, so a
// listing failed to decode as soon as one of its keys had been used (OPENAPI-039).
var epochMillisFieldNames = map[string]struct{}{
	"createdDate":       {},
	"lastAuthenticated": {},
	"lastSync":          {},
}

// fixEpochMillisFields rewrites the listed properties to integer/int64 so the
// generated models match what the server sends.
func fixEpochMillisFields(node any) int {
	fixed := 0

	switch typed := node.(type) {
	case map[string]any:
		for key, value := range typed {
			property, isObject := value.(map[string]any)
			if isObject {
				if _, targeted := epochMillisFieldNames[key]; targeted {
					// Only rewrite the shapes this fix targets. If Atlassian
					// corrects the spec upstream, leave their declaration alone
					// rather than forcing it back to the workaround.
					switch {
					case property["type"] == "string" && property["format"] == "date-time":
						property["type"] = "integer"
						property["format"] = "int64"
						property["description"] = "Epoch milliseconds. Upstream spec declares string/date-time; the server returns a number."
						fixed++
					case property["type"] == "number":
						// A bare number becomes float32, whose 24-bit mantissa
						// cannot hold an epoch millisecond: the value is
						// rounded to the nearest ~4.4 minutes on decode, so
						// RestInsightReport.createdDate came back off by
						// minutes with nothing saying so.
						property["type"] = "integer"
						property["format"] = "int64"
						property["description"] = "Epoch milliseconds. Upstream spec declares a bare number, which does not survive a float32 round trip."
						fixed++
					case property["type"] == "string" && property["format"] == nil:
						// A plain string fails to decode the number the
						// server sends. Its example is the number in quotes,
						// which an integer no longer matches.
						property["type"] = "integer"
						property["format"] = "int64"
						property["description"] = "Epoch milliseconds. Upstream spec declares a string; the server returns a number."
						delete(property, "example")
						fixed++
					}
				}
			}

			fixed += fixEpochMillisFields(value)
		}
	case []any:
		for _, item := range typed {
			fixed += fixEpochMillisFields(item)
		}
	}

	return fixed
}

func operationIDFromPath(method, path string) string {
	normalizedPath := nonAlnumPattern.ReplaceAllString(path, "_")
	normalizedPath = strings.Trim(normalizedPath, "_")
	if normalizedPath == "" {
		normalizedPath = "root"
	}
	return fmt.Sprintf("%s_%s", strings.ToLower(method), normalizedPath)
}

// uniqueOperationID picks a suffixed operationId that no earlier operation has
// claimed.
//
// Suffixing blindly is not enough: Bitbucket 10.2 ships an operation already
// named "get_2", so renaming a second "get" to "get_2" produced two operations
// with the same id and the generated client failed to compile with duplicate
// Get2 declarations. Keep incrementing until the canonical form is free.
func uniqueOperationID(operationID string, seen map[string]int) string {
	for suffix := 2; ; suffix++ {
		candidate := fmt.Sprintf("%s_%d", operationID, suffix)
		if seen[canonicalOperationID(candidate)] == 0 {
			return candidate
		}
	}
}

func canonicalOperationID(operationID string) string {
	normalized := nonAlnumPattern.ReplaceAllString(operationID, "")
	return strings.ToLower(normalized)
}

func requiredPathParams(path string) []string {
	matches := pathParameterPattern.FindAllStringSubmatch(path, -1)
	if len(matches) == 0 {
		return nil
	}

	params := make([]string, 0, len(matches))
	seen := map[string]struct{}{}
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		name := match[1]
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}
		params = append(params, name)
	}
	return params
}

func declaredPathParamNames(rawParameters any) map[string]struct{} {
	declared := map[string]struct{}{}

	parameters, ok := rawParameters.([]any)
	if !ok {
		return declared
	}

	for _, rawParameter := range parameters {
		parameter, ok := rawParameter.(map[string]any)
		if !ok {
			continue
		}
		if parameter["in"] != "path" {
			continue
		}
		name, ok := parameter["name"].(string)
		if !ok || name == "" {
			continue
		}
		declared[name] = struct{}{}
	}

	return declared
}

func appendParameter(rawParameters any, name string) []any {
	parameter := map[string]any{
		"name":     name,
		"in":       "path",
		"required": true,
		"schema": map[string]any{
			"type": "string",
		},
	}

	if rawParameters == nil {
		return []any{parameter}
	}

	parameters, ok := rawParameters.([]any)
	if !ok {
		return []any{parameter}
	}

	return append(parameters, parameter)
}

func exitWithErr(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// fixContentEncodedPathParams rewrites path parameters declared with a `content`
// map into the equivalent plain `schema`.
//
// A parameter carrying `content: {application/json: {schema: ...}}` asks for the
// value to be serialised as JSON, which is what oapi-codegen emits: a
// json.Marshal of the argument rather than the usual style-based encoding. For a
// string parameter that yields a path segment wrapped in literal double quotes,
// and Bitbucket passes the quotes straight through to git:
//
//	git branch --contains "\"<sha>\"" ... -> malformed object name
//
// Bitbucket 10.2 declares exactly one parameter this way, commitId on the
// branches/info endpoint, and it is plainly unintentional -- the same commit id
// is a plain string schema on every other endpoint that takes one. The endpoint
// answers correctly when the id is sent unquoted.
func fixContentEncodedPathParams(spec map[string]any) int {
	paths, ok := spec["paths"].(map[string]any)
	if !ok {
		return 0
	}

	fixed := 0
	for _, rawPathItem := range paths {
		pathItem, ok := rawPathItem.(map[string]any)
		if !ok {
			continue
		}
		for _, rawOp := range pathItem {
			op, ok := rawOp.(map[string]any)
			if !ok {
				continue
			}
			rawParams, ok := op["parameters"].([]any)
			if !ok {
				continue
			}
			for _, rawParam := range rawParams {
				param, ok := rawParam.(map[string]any)
				if !ok {
					continue
				}
				if location, _ := param["in"].(string); location != "path" {
					continue
				}
				if _, alreadyHasSchema := param["schema"]; alreadyHasSchema {
					continue
				}
				content, ok := param["content"].(map[string]any)
				if !ok {
					continue
				}
				mediaType, ok := content["application/json"].(map[string]any)
				if !ok {
					continue
				}
				schema, ok := mediaType["schema"]
				if !ok {
					continue
				}
				param["schema"] = schema
				delete(param, "content")
				fixed++
			}
		}
	}

	return fixed
}

// schemaPropertyRename records a property whose name in the spec is not its
// name on the wire: one the server reads under another name in a request, or
// sends under another name in a response.
type schemaPropertyRename struct {
	schema       string
	from         string
	to           string
	alsoRequired bool
}

// schemaPropertyRenames lists those renames.
//
// Only properties whose wire name has been confirmed against a running Bitbucket
// belong here. A rename is not a workaround for an awkward name: it exists only
// where sending the documented name fails and sending the other one works, or
// where the server answers with the other name and never the documented one.
var schemaPropertyRenames = []schemaPropertyRename{
	{
		// The apply-suggestion endpoint reads the commit message from `message`.
		// Sending the documented `commitMessage` is rejected with
		// "'message' cannot be null or empty", the same answer as sending
		// nothing at all, so the field is also required rather than optional.
		schema:       "RestApplySuggestionRequest",
		from:         "commitMessage",
		to:           "message",
		alsoRequired: true,
	},
	{
		// A branch listing marks the default branch with `isDefault`. The
		// documented `default` is never sent, so the field read as unset for
		// every branch, the default one included (OPENAPI-035).
		schema: "RestBranch",
		from:   "default",
		to:     "isDefault",
	},
}

// fixSchemaPropertyNames applies the confirmed renames to the component schemas.
func fixSchemaPropertyNames(spec map[string]any) int {
	components, ok := spec["components"].(map[string]any)
	if !ok {
		return 0
	}
	schemas, ok := components["schemas"].(map[string]any)
	if !ok {
		return 0
	}

	renamed := 0
	for _, rename := range schemaPropertyRenames {
		schema, ok := schemas[rename.schema].(map[string]any)
		if !ok {
			continue
		}
		properties, ok := schema["properties"].(map[string]any)
		if !ok {
			continue
		}
		property, present := properties[rename.from]
		if !present {
			continue
		}
		if _, taken := properties[rename.to]; taken {
			continue
		}

		delete(properties, rename.from)
		properties[rename.to] = property
		renamed++

		if !rename.alsoRequired {
			continue
		}
		required, _ := schema["required"].([]any)
		alreadyRequired := false
		for _, name := range required {
			if text, ok := name.(string); ok && text == rename.to {
				alreadyRequired = true
				break
			}
		}
		if !alreadyRequired {
			schema["required"] = append(required, rename.to)
		}
	}

	return renamed
}

// schemaArrayProperty names a property the spec declares as a single object but
// the server returns as an array of that object.
type schemaArrayProperty struct {
	schema   string
	property string
}

// schemaArrayProperties lists those properties.
//
// The generated model for a bare object cannot decode a JSON array, so every
// response carrying one fails with "cannot unmarshal array into Go struct
// field". Only properties whose encoding has been confirmed against a running
// Bitbucket are listed here; a plural name on its own is a hint, not evidence.
var schemaArrayProperties = []schemaArrayProperty{
	// A fork's ref synchronization status reports three collections of refs. The
	// GET omits them entirely while synchronization is off, which is why only the
	// call that enables it -- and so gets a populated body back -- failed.
	{schema: "RestRefSyncStatus", property: "aheadRefs"},
	{schema: "RestRefSyncStatus", property: "divergedRefs"},
	{schema: "RestRefSyncStatus", property: "orphanedRefs"},
}

// fixArrayTypedProperties rewrites the listed properties into arrays of the
// object they already describe.
func fixArrayTypedProperties(spec map[string]any) int {
	components, ok := spec["components"].(map[string]any)
	if !ok {
		return 0
	}
	schemas, ok := components["schemas"].(map[string]any)
	if !ok {
		return 0
	}

	fixed := 0
	for _, entry := range schemaArrayProperties {
		schema, ok := schemas[entry.schema].(map[string]any)
		if !ok {
			continue
		}
		properties, ok := schema["properties"].(map[string]any)
		if !ok {
			continue
		}
		property, ok := properties[entry.property].(map[string]any)
		if !ok {
			continue
		}
		if propertyType, _ := property["type"].(string); propertyType != "object" {
			continue
		}

		// readOnly describes the field rather than its element type, so it moves
		// up to the array and does not stay on the item schema.
		wrapper := map[string]any{"type": "array", "items": property}
		if readOnly, present := property["readOnly"]; present {
			wrapper["readOnly"] = readOnly
			delete(property, "readOnly")
		}

		properties[entry.property] = wrapper
		fixed++
	}

	return fixed
}

// arrayTypedResponse names an operation response the spec describes as a single
// object but the server sends as an array of that object.
type arrayTypedResponse struct {
	operationID string
	status      string
}

// arrayTypedResponses lists those responses.
//
// Same rule as the property list: an entry belongs here only where the encoding
// has been seen coming back from a running Bitbucket.
var arrayTypedResponses = []arrayTypedResponse{
	// Adding a GPG key answers with every key the submitted block contained, so
	// even the ordinary one-key case comes back wrapped in an array. The
	// description says "the GPG key that was just created", singular, which is
	// what the schema was written from.
	{operationID: "addKey", status: "200"},
}

// fixArrayTypedResponses rewrites the listed responses into arrays.
func fixArrayTypedResponses(spec map[string]any) int {
	paths, ok := spec["paths"].(map[string]any)
	if !ok {
		return 0
	}

	wanted := map[string]map[string]struct{}{}
	for _, entry := range arrayTypedResponses {
		if wanted[entry.operationID] == nil {
			wanted[entry.operationID] = map[string]struct{}{}
		}
		wanted[entry.operationID][entry.status] = struct{}{}
	}

	fixed := 0
	for _, rawPathItem := range paths {
		pathItem, ok := rawPathItem.(map[string]any)
		if !ok {
			continue
		}
		for _, rawOp := range pathItem {
			op, ok := rawOp.(map[string]any)
			if !ok {
				continue
			}
			operationID, _ := op["operationId"].(string)
			statuses, present := wanted[operationID]
			if !present {
				continue
			}
			responses, ok := op["responses"].(map[string]any)
			if !ok {
				continue
			}
			for status := range statuses {
				response, ok := responses[status].(map[string]any)
				if !ok {
					continue
				}
				content, ok := response["content"].(map[string]any)
				if !ok {
					continue
				}
				mediaType, ok := content["application/json"].(map[string]any)
				if !ok {
					continue
				}
				schema, ok := mediaType["schema"].(map[string]any)
				if !ok {
					continue
				}
				if schemaType, _ := schema["type"].(string); schemaType == "array" {
					continue
				}
				mediaType["schema"] = map[string]any{"type": "array", "items": schema}
				fixed++
			}
		}
	}

	return fixed
}

// scalarItemProperty names a request property the spec declares as an array of
// objects but the server reads as an array of those objects' identifiers.
type scalarItemProperty struct {
	schema     string
	property   string
	itemType   string
	itemFormat string
}

// scalarItemProperties lists those properties.
//
// Same rule as the lists above: an entry belongs here only where a running
// Bitbucket has refused the declared shape and stored the scalar one.
var scalarItemProperties = []scalarItemProperty{
	// A branch restriction names the users and SSH access keys it exempts. On
	// 10.4.3, users sent as {"name": "admin"} answered 400 "{name=admin} is not
	// a valid user" and access keys sent as {"key": {"id": 6}} answered 500,
	// while ["admin"] and [6] were stored. bb followed the declaration, so
	// --user and --access-key-id on a restriction had never worked.
	{schema: "RestRestrictionRequest", property: "users", itemType: "string"},
	{schema: "RestRestrictionRequest", property: "accessKeys", itemType: "integer", itemFormat: "int32"},
}

// fixScalarItemProperties rewrites the listed properties into arrays of
// identifiers. A property whose items are already scalar is left alone, so a
// corrected spec is not forced back to this.
func fixScalarItemProperties(spec map[string]any) int {
	fixed := 0
	for _, entry := range scalarItemProperties {
		properties := schemaProperties(spec, entry.schema)
		property, ok := properties[entry.property].(map[string]any)
		if !ok {
			continue
		}
		if propertyType, _ := property["type"].(string); propertyType != "array" {
			continue
		}
		items, ok := property["items"].(map[string]any)
		if !ok {
			continue
		}
		_, isReference := items["$ref"]
		if itemType, _ := items["type"].(string); !isReference && itemType != "object" {
			continue
		}

		replacement := map[string]any{"type": entry.itemType}
		if entry.itemFormat != "" {
			replacement["format"] = entry.itemFormat
		}
		property["items"] = replacement
		fixed++
	}

	return fixed
}

// ignoredRequestProperty names a request property the server accepts and then
// discards.
type ignoredRequestProperty struct {
	schema   string
	property string
}

// ignoredRequestProperties lists those properties. They are removed rather
// than left in the generated models, where a caller could set one and believe
// it had an effect.
var ignoredRequestProperties = []ignoredRequestProperty{
	// Declared required on a restriction request. On 10.4.3 a create carrying
	// only one of them answered 200 and stored no user, group or access key.
	{schema: "RestRestrictionRequest", property: "accessKeyIds"},
	{schema: "RestRestrictionRequest", property: "groupNames"},
	{schema: "RestRestrictionRequest", property: "userSlugs"},
}

// removeIgnoredRequestProperties deletes the listed properties and takes them
// out of their schema's required list.
func removeIgnoredRequestProperties(spec map[string]any) int {
	removed := 0
	for _, entry := range ignoredRequestProperties {
		schema := componentSchema(spec, entry.schema)
		properties, _ := schema["properties"].(map[string]any)
		if _, present := properties[entry.property]; !present {
			continue
		}
		delete(properties, entry.property)
		removed++

		required, ok := schema["required"].([]any)
		if !ok {
			continue
		}
		kept := make([]any, 0, len(required))
		for _, name := range required {
			if name != entry.property {
				kept = append(kept, name)
			}
		}
		if len(kept) == 0 {
			delete(schema, "required")
		} else {
			schema["required"] = kept
		}
	}

	return removed
}

// unsentResponseProperty names a read-only property the spec says a response
// carries and the server never sends.
type unsentResponseProperty struct {
	schema   string
	property string
}

// unsentResponseProperties lists those properties. They are removed rather than
// left in the generated models, where reading one gives its zero value on every
// response, and a false there reads as an answer.
//
// OPENAPI-033: a comment's pending and anchored flags. On 10.4.3 no
// comment read carries either -- a single comment, the path-scoped and blocker
// listings, the activity timeline, the review and the comment a reaction
// answers with -- so bb published every draft as pending false and every
// inline comment as anchored false. The state and the anchor say the same and
// are always sent.
var unsentResponseProperties = []unsentResponseProperty{
	{schema: "RestComment", property: "anchored"},
	{schema: "RestComment", property: "pending"},
	// The comment a reaction answers with, declared inline rather than by
	// reference.
	{schema: "RestUserReaction", property: "anchored"},
	{schema: "RestUserReaction", property: "pending"},
}

// removeUnsentResponseProperties deletes the listed properties from their
// schema and from every object declared inline beneath it, which is where a
// comment's parent is. Only a read-only declaration is removed, so a property a
// request can set is never taken away.
func removeUnsentResponseProperties(spec map[string]any) int {
	removed := 0
	for _, entry := range unsentResponseProperties {
		removed += removeReadOnlyProperty(componentSchema(spec, entry.schema), entry.property)
	}

	return removed
}

// removeReadOnlyProperty deletes a read-only property from every properties
// map in an inline schema tree. A $ref is not followed: the schema it names is
// listed on its own or left alone.
func removeReadOnlyProperty(node any, property string) int {
	removed := 0
	switch typed := node.(type) {
	case map[string]any:
		if properties, ok := typed["properties"].(map[string]any); ok {
			if declared, ok := properties[property].(map[string]any); ok && declared["readOnly"] == true {
				delete(properties, property)
				removed++
			}
		}
		for _, child := range typed {
			removed += removeReadOnlyProperty(child, property)
		}
	case []any:
		for _, child := range typed {
			removed += removeReadOnlyProperty(child, property)
		}
	}

	return removed
}

// requiredRequestProperty names a request property the spec leaves optional
// and the server refuses a write without.
type requiredRequestProperty struct {
	schema   string
	property string
}

// requiredRequestProperties lists those properties. Declared required, they are
// always in the generated request, so no caller can build a body the server is
// bound to refuse.
var requiredRequestProperties = []requiredRequestProperty{
	// The auto-decline settings, of a repository and of a project alike. On
	// 10.4.3 {"enabled": false} answered 400 "The parameter 'inactivityWeeks' is
	// required", and {"inactivityWeeks": 8} the same for enabled. bb sent the
	// weeks only when enabling, so it could not switch the policy off
	// (OPENAPI-034).
	{schema: "RestAutoDeclineSettingsRequest", property: "enabled"},
	{schema: "RestAutoDeclineSettingsRequest", property: "inactivityWeeks"},
	// The commit message of an applied suggestion. A request without one is
	// refused with "'message' cannot be null or empty", the answer to
	// sending nothing at all (OPENAPI-015). Where the specification still
	// calls the field commitMessage, the rename above requires it instead.
	{schema: "RestApplySuggestionRequest", property: "message"},
}

// requireRequestProperties adds the listed properties to their schema's
// required list. A property the schema does not declare, or one it already
// requires, is left alone.
func requireRequestProperties(spec map[string]any) int {
	added := 0
	for _, entry := range requiredRequestProperties {
		schema := componentSchema(spec, entry.schema)
		properties, _ := schema["properties"].(map[string]any)
		if _, declared := properties[entry.property]; !declared {
			continue
		}
		required, _ := schema["required"].([]any)
		if slices.Contains(required, any(entry.property)) {
			continue
		}
		schema["required"] = append(required, entry.property)
		added++
	}

	return added
}

// omitUnsetNullableProperties marks every optional nullable property
// x-omitempty, wherever it appears, inline copies included.
//
// oapi-codegen drops omitempty from a nullable property, so a request built
// from the generated model sends an unset field as an explicit null rather than
// leaving it out. The published document declared no property nullable until
// Bitbucket 10.5, which declares nearly two hundred, so bb had only ever been
// tested leaving unset fields out. Whether a release reads null as absent is
// up to the release and the field. A property the schema requires is left
// alone: it is always sent.
func omitUnsetNullableProperties(node any) int {
	marked := 0
	switch value := node.(type) {
	case map[string]any:
		if properties, ok := value["properties"].(map[string]any); ok {
			required, _ := value["required"].([]any)
			for name, rawProperty := range properties {
				property, ok := rawProperty.(map[string]any)
				if !ok || property["nullable"] != true || slices.Contains(required, any(name)) {
					continue
				}
				if _, set := property["x-omitempty"]; set {
					continue
				}
				property["x-omitempty"] = true
				marked++
			}
		}
		for _, child := range value {
			marked += omitUnsetNullableProperties(child)
		}
	case []any:
		for _, child := range value {
			marked += omitUnsetNullableProperties(child)
		}
	}

	return marked
}

// componentSchema returns a component schema, or nil when it is missing.
func componentSchema(spec map[string]any, name string) map[string]any {
	components, ok := spec["components"].(map[string]any)
	if !ok {
		return nil
	}
	schemas, ok := components["schemas"].(map[string]any)
	if !ok {
		return nil
	}
	schema, _ := schemas[name].(map[string]any)
	return schema
}

// schemaProperties returns a component schema's properties, or nil when the
// schema or its properties are missing.
func schemaProperties(spec map[string]any, name string) map[string]any {
	properties, _ := componentSchema(spec, name)["properties"].(map[string]any)
	return properties
}

// mergeAnyOfObjects replaces every anyOf whose alternatives are all objects
// with one object that declares the properties of every alternative.
//
// Bitbucket 11.0 declares a repository's project as either a project or a
// personal project, a commit's author as either a person or an application
// user, and a few more the same way, where earlier releases declared one
// object. oapi-codegen turns an anyOf into an opaque union that is read through
// an accessor per alternative, so a field that decoded directly before would
// have to be asked for by guessing which alternative arrived. Each alternative
// here is a base object and its extensions, so the merged object decodes
// whichever one the server sends, with every field it carries.
//
// A property two alternatives declare differently cannot be merged without
// choosing one, so the sanitizer fails on it rather than choose. A property is
// required only where every alternative requires it.
func mergeAnyOfObjects(spec map[string]any) (int, error) {
	merged := 0
	var walk func(node any, at string) error
	walk = func(node any, at string) error {
		switch typed := node.(type) {
		case map[string]any:
			if alternatives, ok := typed["anyOf"].([]any); ok {
				object, err := mergeAlternatives(spec, alternatives)
				if err != nil {
					return fmt.Errorf("%s: %w", at, err)
				}
				delete(typed, "anyOf")
				for key, value := range object {
					typed[key] = value
				}
				merged++
			}
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				if err := walk(typed[key], at+"/"+key); err != nil {
					return err
				}
			}
		case []any:
			for index, child := range typed {
				if err := walk(child, fmt.Sprintf("%s/%d", at, index)); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if err := walk(spec, "#"); err != nil {
		return 0, err
	}

	return merged, nil
}

// mergeAlternatives builds the one object an anyOf of objects stands for.
func mergeAlternatives(spec map[string]any, alternatives []any) (map[string]any, error) {
	properties := map[string]any{}
	declaredBy := map[string]string{}
	var required []any

	for index, alternative := range alternatives {
		schema, name, err := resolveObjectSchema(spec, alternative)
		if err != nil {
			return nil, err
		}
		if name == "" {
			name = fmt.Sprintf("alternative %d", index)
		}

		alternativeProperties, _ := schema["properties"].(map[string]any)
		for property, declaration := range alternativeProperties {
			if existing, seen := properties[property]; seen {
				if !sameDeclaration(existing, declaration) {
					return nil, fmt.Errorf("anyOf alternatives %s and %s declare %q differently; merge them by hand", declaredBy[property], name, property)
				}
				continue
			}
			copied, err := deepCopy(declaration)
			if err != nil {
				return nil, err
			}
			properties[property] = copied
			declaredBy[property] = name
		}

		alternativeRequired, _ := schema["required"].([]any)
		if index == 0 {
			required = slices.Clone(alternativeRequired)
			continue
		}
		required = slices.DeleteFunc(required, func(name any) bool {
			return !slices.Contains(alternativeRequired, name)
		})
	}

	object := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		object["required"] = required
	}

	return object, nil
}

// resolveObjectSchema returns the object schema an anyOf alternative names,
// following a reference to a component schema.
func resolveObjectSchema(spec map[string]any, alternative any) (map[string]any, string, error) {
	schema, ok := alternative.(map[string]any)
	if !ok {
		return nil, "", errors.New("an anyOf alternative is not a schema")
	}

	name := ""
	if reference, isReference := schema["$ref"].(string); isReference {
		name = strings.TrimPrefix(reference, "#/components/schemas/")
		schema = componentSchema(spec, name)
		if schema == nil {
			return nil, "", fmt.Errorf("anyOf alternative %s is not a component schema", reference)
		}
	}

	if _, hasProperties := schema["properties"].(map[string]any); !hasProperties {
		return nil, "", fmt.Errorf("anyOf alternative %q is not an object with properties", name)
	}

	return schema, name, nil
}

// sameDeclaration reports whether two property declarations describe the same
// value, ignoring the prose and the example that only document it.
func sameDeclaration(left, right any) bool {
	return declarationKey(left) == declarationKey(right)
}

func declarationKey(declaration any) string {
	copied, err := deepCopy(declaration)
	if err != nil {
		return fmt.Sprintf("unencodable %p", &declaration)
	}
	if object, ok := copied.(map[string]any); ok {
		delete(object, "description")
		delete(object, "example")
	}
	encoded, err := json.Marshal(copied)
	if err != nil {
		return fmt.Sprintf("unencodable %p", &declaration)
	}

	return string(encoded)
}

// deepCopy returns a copy of a decoded JSON value that shares nothing with it,
// so a merged object can be rewritten later without reaching the schema it was
// copied from.
func deepCopy(value any) (any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var copied any
	if err := json.Unmarshal(encoded, &copied); err != nil {
		return nil, err
	}

	return copied, nil
}

// selfReference names an array property whose items are the schema that
// declares it, and the schema its items are read as instead.
type selfReference struct {
	schema   string
	property string
	itemsAs  string
}

// selfReferences lists those properties.
//
// Bitbucket 11.0 declares a commit's parents as whole commits, which makes
// RestCommit contain itself. Go holds that, but bb publishes the commit as part
// of the output schema of its MCP tools, and a JSON schema built from a type
// that contains itself cannot be written out: the server refused to start.
// A parent is read for its id alone, and a listing sends no more than that, so
// the parents are read as the minimal commit earlier releases declared.
var selfReferences = []selfReference{
	{schema: "RestCommit", property: "parents", itemsAs: "RestMinimalCommit"},
}

// breakSelfReferences points each listed property's items at the schema they
// are read as. A property whose items are not the declaring schema is left
// alone, so a specification that no longer recurses is not rewritten.
func breakSelfReferences(spec map[string]any) int {
	broken := 0
	for _, entry := range selfReferences {
		property, ok := schemaProperties(spec, entry.schema)[entry.property].(map[string]any)
		if !ok {
			continue
		}
		items, ok := property["items"].(map[string]any)
		if !ok || items["$ref"] != "#/components/schemas/"+entry.schema {
			continue
		}
		property["items"] = map[string]any{"$ref": "#/components/schemas/" + entry.itemsAs}
		broken++
	}

	return broken
}
