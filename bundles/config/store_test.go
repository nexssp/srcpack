package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nexssp/srcpack/bundles/config"
)

func TestConfigStoreMutatePreservesSourceMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), config.ConfigFileName)
	if err := os.WriteFile(path, []byte("source_mode: local\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := config.NewConfigStore(path)
	if _, err := store.Mutate(false, func(cfg *config.UserConfig) error {
		cfg.Editor = "zed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	got, err := store.LoadRaw()
	if err != nil {
		t.Fatal(err)
	}
	if got.SourceMode != "local" {
		t.Fatalf("source_mode after config mutation = %q, want local", got.SourceMode)
	}
}
