package adapter

import (
	"os"
	"path/filepath"
	"testing"
)

// The Hermes installer points HERMES_HOME at its own directory and Hermes
// reads config.yaml from there; ~/.hermes/config.yaml may be a stale leftover.
// Shendu must write hooks where Hermes actually reads them.
func TestHermesConfigPathPrefersHermesHomeOverLegacyHome(t *testing.T) {
	t.Setenv("HERMES_CONFIG", "")
	t.Setenv("HERMES_HOME", filepath.Join(t.TempDir(), "hermes-home"))
	if got, want := HermesConfigPath(), filepath.Join(os.Getenv("HERMES_HOME"), "config.yaml"); got != want {
		t.Fatalf("HermesConfigPath() = %q, want %q", got, want)
	}
	t.Setenv("HERMES_CONFIG", filepath.Join(t.TempDir(), "explicit.yaml"))
	if got := HermesConfigPath(); !filepath.IsAbs(got) || filepath.Base(got) != "explicit.yaml" {
		t.Fatalf("explicit HERMES_CONFIG must win: %q", got)
	}
}
