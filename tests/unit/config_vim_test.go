package unit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iadvize/idz-k8s/internal/config"
)

// TestConfigVimRoundTrip: `vim: true` in the file selects the vim keymap at
// startup (FR-038). It is off by default and stays out of the file then, so
// saving preferences never turns the mode on or writes it down.
func TestConfigVimRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")

	if config.Defaults().Vim {
		t.Fatal("vim mode must be off by default")
	}
	if err := config.Save(path, config.Defaults()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "vim") {
		t.Fatalf("the default config must not mention vim:\n%s", data)
	}

	if err := os.WriteFile(path, []byte("schemaVersion: 1\nvim: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil || !cfg.Vim {
		t.Fatalf("vim: true must load (vim=%v err=%v)", cfg.Vim, err)
	}
	// A save (the app persists the last context on every switch) keeps it.
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	if again, _ := config.Load(path); !again.Vim {
		t.Fatal("vim: true must survive a save")
	}
}
