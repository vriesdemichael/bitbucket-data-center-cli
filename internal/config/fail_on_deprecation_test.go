package config

import (
	"os"
	"path/filepath"
	"testing"
)

// BB_FAIL_ON_DEPRECATION is decided before most commands load their
// configuration, so FailOnDeprecation reads the .env itself. The environment
// still wins over it, and reading it leaves the environment as it was.
//
// Not parallel: it changes the working directory and the environment.
func TestFailOnDeprecationReadsTheEnvironmentThenTheDotenv(t *testing.T) {
	repoRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoRoot, "go.mod"), []byte("module example.com/testrepo\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoRoot, ".env"), []byte("BB_FAIL_ON_DEPRECATION=true\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	t.Chdir(repoRoot)

	testCases := []struct {
		name        string
		environment *string
		want        bool
	}{
		{name: "unset, so the .env's true", environment: nil, want: true},
		{name: "empty in the environment, which a .env does not override", environment: ptr(""), want: false},
		{name: "0 in the environment", environment: ptr("0"), want: false},
		{name: "1 in the environment", environment: ptr("1"), want: true},
		{name: "TRUE in the environment", environment: ptr("TRUE"), want: true},
		{name: "a value it does not take", environment: ptr("yes"), want: false},
	}
	for _, testCase := range testCases {
		t.Setenv("BB_FAIL_ON_DEPRECATION", "")
		if testCase.environment == nil {
			if err := os.Unsetenv("BB_FAIL_ON_DEPRECATION"); err != nil {
				t.Fatalf("unset: %v", err)
			}
		} else {
			t.Setenv("BB_FAIL_ON_DEPRECATION", *testCase.environment)
		}

		if got := FailOnDeprecation(); got != testCase.want {
			t.Errorf("%s: FailOnDeprecation() = %v, want %v", testCase.name, got, testCase.want)
		}
		if testCase.environment == nil {
			if _, set := os.LookupEnv("BB_FAIL_ON_DEPRECATION"); set {
				t.Errorf("%s: reading the .env set the variable in the environment", testCase.name)
			}
		}
	}
}

func ptr(value string) *string { return &value }
