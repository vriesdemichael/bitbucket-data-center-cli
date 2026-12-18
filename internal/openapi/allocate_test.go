package openapi

import "testing"

func TestAllocateReturnsAFreshValueOfTheFieldsType(t *testing.T) {
	t.Parallel()

	var body struct {
		Project *struct {
			Key *string `json:"key,omitempty"`
		}
	}

	body.Project = Allocate(body.Project)
	if body.Project == nil {
		t.Fatal("Allocate returned nil for a nil field")
	}
	if body.Project.Key != nil {
		t.Fatalf("the allocated value is not zero: %+v", body.Project)
	}

	first := body.Project
	if second := Allocate(first); second == first {
		t.Fatal("Allocate returned the pointer it was given rather than a new value")
	}
}
