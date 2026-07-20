package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSSHStartupDisabled(t *testing.T) {
	t.Run("defaults to enabled when state file is missing", func(t *testing.T) {
		root := t.TempDir()
		disabled, err := sshStartupDisabled(root)
		if err != nil {
			t.Fatalf("sshStartupDisabled() error = %v", err)
		}
		if disabled {
			t.Fatalf("sshStartupDisabled() = true, want false")
		}
	})

	t.Run("reports disabled when persisted state requests disable", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "ssh-state"), []byte("__disabled__\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(ssh-state): %v", err)
		}
		disabled, err := sshStartupDisabled(root)
		if err != nil {
			t.Fatalf("sshStartupDisabled() error = %v", err)
		}
		if !disabled {
			t.Fatalf("sshStartupDisabled() = false, want true")
		}
	})

	t.Run("propagates invalid ssh state", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "ssh-state"), []byte("invalid\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(ssh-state): %v", err)
		}
		_, err := sshStartupDisabled(root)
		if err == nil {
			t.Fatalf("sshStartupDisabled() error = nil, want validation error")
		}
		if !strings.Contains(err.Error(), "invalid ssh state value") {
			t.Fatalf("sshStartupDisabled() error = %v, want validation error", err)
		}
	})
}
