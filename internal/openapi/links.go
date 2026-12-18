package openapi

import openapigenerated "github.com/vriesdemichael/bitbucket-data-center-cli/internal/openapi/generated"

// Links is the links object Bitbucket attaches to a repository, a project, a
// user, a pull request and the like: its web page under self, and for a
// repository the URLs it is cloned from.
//
// The generator declares it inline on every schema that carries it, as the same
// anonymous struct, so this alias names the type they all share.
type Links = struct {
	Clone       *[]openapigenerated.RestNamedLink `json:"clone,omitempty"`
	MirrorClone *[]openapigenerated.RestNamedLink `json:"mirrorClone,omitempty"`
	Self        *[]openapigenerated.RestNamedLink `json:"self,omitempty"`
}
