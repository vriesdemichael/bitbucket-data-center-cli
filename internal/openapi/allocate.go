package openapi

// Allocate returns a new zero value of the type a pointer field points to.
//
// oapi-codegen declares an object nested in a schema inline, as an anonymous
// struct, so its type has no name to write. A request that sets one field of
// it would otherwise restate the whole struct, and break each time Atlassian
// adds a property to it: body.Project = openapi.Allocate(body.Project) says
// the same without repeating it.
func Allocate[T any](_ *T) *T {
	return new(T)
}
