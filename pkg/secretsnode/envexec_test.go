package secretsnode

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSealedSecretsBecomeVariablesAndReplaceOnesOfTheSameName(t *testing.T) {
	dir := t.TempDir()
	for name, value := range map[string]string{"DATABASE_URL": "postgres://a", "API_KEY": "s3cret", "not-a-name": "x", ".hidden": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "refs"), 0o700); err != nil {
		t.Fatal(err)
	}
	env, err := SecretsEnv(dir, []string{"PATH=/bin", "API_KEY=old", "PORT=8080"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(env)
	want := []string{"API_KEY=s3cret", "DATABASE_URL=postgres://a", "PATH=/bin", "PORT=8080"}
	if !slices.Equal(env, want) {
		t.Fatalf("got %v, want %v", env, want)
	}
}
