package cloudinit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeWritePathRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	permDir := filepath.Join(root, "perm")
	runDir := filepath.Join(root, "run")
	tmpDir := filepath.Join(root, "tmp")
	outsideDir := filepath.Join(root, "outside")
	for _, dir := range []string{permDir, runDir, tmpDir, outsideDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", dir, err)
		}
	}
	if err := os.Symlink(outsideDir, filepath.Join(permDir, "escape")); err != nil {
		t.Fatalf("Symlink(escape): %v", err)
	}

	prevAllowed := allowedWritePrefixes
	allowedWritePrefixes = []string{permDir, runDir, tmpDir}
	t.Cleanup(func() {
		allowedWritePrefixes = prevAllowed
	})

	_, err := sanitizeWritePath(filepath.Join(permDir, "escape", "payload.txt"))
	if err == nil {
		t.Fatalf("sanitizeWritePath() error = nil, want symlink-escape rejection")
	}
	if !strings.Contains(err.Error(), "resolves to") {
		t.Fatalf("sanitizeWritePath() error = %v, want resolved-path rejection", err)
	}
}

func TestWriteConfiguredFileAllowsSymlinkWithinAllowedRoot(t *testing.T) {
	root := t.TempDir()
	permDir := filepath.Join(root, "perm")
	runDir := filepath.Join(root, "run")
	tmpDir := filepath.Join(root, "tmp")
	for _, dir := range []string{permDir, runDir, tmpDir, filepath.Join(permDir, "data")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", dir, err)
		}
	}
	if err := os.Symlink(filepath.Join(permDir, "data"), filepath.Join(permDir, "link")); err != nil {
		t.Fatalf("Symlink(link): %v", err)
	}

	prevAllowed := allowedWritePrefixes
	allowedWritePrefixes = []string{permDir, runDir, tmpDir}
	t.Cleanup(func() {
		allowedWritePrefixes = prevAllowed
	})

	item := writeFileItem{
		Path:    filepath.Join(permDir, "link", "allowed.txt"),
		Content: "hello\n",
	}
	if err := writeConfiguredFile(item); err != nil {
		t.Fatalf("writeConfiguredFile() error = %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(permDir, "data", "allowed.txt"))
	if err != nil {
		t.Fatalf("ReadFile(allowed target): %v", err)
	}
	if string(raw) != "hello\n" {
		t.Fatalf("allowed target content = %q, want %q", string(raw), "hello\n")
	}
}

func TestWriteConfiguredFileRejectsAppendEscapeViaSymlink(t *testing.T) {
	root := t.TempDir()
	permDir := filepath.Join(root, "perm")
	runDir := filepath.Join(root, "run")
	tmpDir := filepath.Join(root, "tmp")
	outsideDir := filepath.Join(root, "outside")
	for _, dir := range []string{permDir, runDir, tmpDir, outsideDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", dir, err)
		}
	}
	if err := os.Symlink(outsideDir, filepath.Join(permDir, "escape")); err != nil {
		t.Fatalf("Symlink(escape): %v", err)
	}

	prevAllowed := allowedWritePrefixes
	allowedWritePrefixes = []string{permDir, runDir, tmpDir}
	t.Cleanup(func() {
		allowedWritePrefixes = prevAllowed
	})

	targetPath := filepath.Join(permDir, "escape", "append.txt")
	err := writeConfiguredFile(writeFileItem{
		Path:    targetPath,
		Content: "forbidden\n",
		Append:  true,
	})
	if err == nil {
		t.Fatalf("writeConfiguredFile() error = nil, want append symlink-escape rejection")
	}
	if !strings.Contains(err.Error(), "resolves to") {
		t.Fatalf("writeConfiguredFile() error = %v, want resolved-path rejection", err)
	}
	if _, statErr := os.Stat(filepath.Join(outsideDir, "append.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("outside file exists or stat error unexpected: %v", statErr)
	}
}
