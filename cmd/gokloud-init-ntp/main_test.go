package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestResolveNTPExecArgs(t *testing.T) {
	t.Run("defaults to cli args when no state file", func(t *testing.T) {
		root := t.TempDir()
		args, disabled, err := resolveNTPExecArgs(root, []string{"-n", "pool.ntp.org"})
		if err != nil {
			t.Fatalf("resolveNTPExecArgs() error = %v", err)
		}
		if disabled {
			t.Fatalf("resolveNTPExecArgs() disabled = true, want false")
		}
		want := []string{"-n", "pool.ntp.org"}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args = %v, want %v", args, want)
		}
	})

	t.Run("uses persisted servers when present", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "ntp-servers"), []byte("0.pool.ntp.org\n1.pool.ntp.org\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(ntp-servers): %v", err)
		}
		args, disabled, err := resolveNTPExecArgs(root, []string{"-n", "cli.pool.ntp.org"})
		if err != nil {
			t.Fatalf("resolveNTPExecArgs() error = %v", err)
		}
		if disabled {
			t.Fatalf("resolveNTPExecArgs() disabled = true, want false")
		}
		want := []string{"0.pool.ntp.org", "1.pool.ntp.org"}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args = %v, want %v", args, want)
		}
	})

	t.Run("marks startup disabled", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "ntp-servers"), []byte("__disabled__\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(ntp-servers): %v", err)
		}
		args, disabled, err := resolveNTPExecArgs(root, []string{"-n", "cli.pool.ntp.org"})
		if err != nil {
			t.Fatalf("resolveNTPExecArgs() error = %v", err)
		}
		if !disabled {
			t.Fatalf("resolveNTPExecArgs() disabled = false, want true")
		}
		if len(args) != 0 {
			t.Fatalf("args = %v, want none when disabled", args)
		}
	})

	t.Run("propagates invalid state format", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "ntp-servers"), []byte("a\n__disabled__\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(ntp-servers): %v", err)
		}
		args, disabled, err := resolveNTPExecArgs(root, nil)
		if err != nil {
			t.Fatalf("resolveNTPExecArgs() error = %v", err)
		}
		if disabled {
			t.Fatalf("resolveNTPExecArgs() disabled = true, want false")
		}
		want := []string{"a", "__disabled__"}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args = %v, want %v", args, want)
		}
	})

	t.Run("propagates state read errors", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, "ntp-servers"), 0o755); err != nil {
			t.Fatalf("Mkdir(ntp-servers dir): %v", err)
		}
		_, _, err := resolveNTPExecArgs(root, nil)
		if err == nil {
			t.Fatalf("resolveNTPExecArgs() error = nil, want read error")
		}
		if !strings.Contains(err.Error(), "is a directory") {
			t.Fatalf("resolveNTPExecArgs() error = %v, want read error", err)
		}
	})
}
