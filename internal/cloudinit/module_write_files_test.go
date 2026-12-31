package cloudinit

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

func TestWriteConfiguredFileRejectsExistingFileViaParentSymlinkEscape(t *testing.T) {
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

	existingOutside := filepath.Join(outsideDir, "existing.txt")
	if err := os.WriteFile(existingOutside, []byte("outside\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(existing outside): %v", err)
	}

	prevAllowed := allowedWritePrefixes
	allowedWritePrefixes = []string{permDir, runDir, tmpDir}
	t.Cleanup(func() {
		allowedWritePrefixes = prevAllowed
	})

	err := writeConfiguredFile(writeFileItem{
		Path:    filepath.Join(permDir, "escape", "existing.txt"),
		Content: "new-content\n",
	})
	if err == nil {
		t.Fatalf("writeConfiguredFile() error = nil, want existing-file symlink-escape rejection")
	}
	if !strings.Contains(err.Error(), "resolves to") {
		t.Fatalf("writeConfiguredFile() error = %v, want resolved-path rejection", err)
	}

	raw, readErr := os.ReadFile(existingOutside)
	if readErr != nil {
		t.Fatalf("ReadFile(existing outside): %v", readErr)
	}
	if string(raw) != "outside\n" {
		t.Fatalf("outside file content = %q, want %q", string(raw), "outside\n")
	}
}

func TestOpenFileNoFollowRejectsSymlinkTarget(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "perm")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatalf("MkdirAll(parent): %v", err)
	}
	target := filepath.Join(parent, "target.txt")
	if err := os.WriteFile(target, []byte("original\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(target): %v", err)
	}
	linkPath := filepath.Join(parent, "link.txt")
	if err := os.Symlink(target, linkPath); err != nil {
		t.Fatalf("Symlink(link): %v", err)
	}

	_, err := openFileNoFollow(linkPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		t.Fatalf("openFileNoFollow() error = nil, want symlink rejection")
	}
	if !strings.Contains(err.Error(), "too many levels of symbolic links") && !strings.Contains(err.Error(), syscall.ELOOP.Error()) {
		t.Fatalf("openFileNoFollow() error = %v, want ELOOP-like error", err)
	}
}

func TestWriteFileAtomicNoFollowRejectsSwappedParentSymlink(t *testing.T) {
	root := t.TempDir()
	permDir := filepath.Join(root, "perm")
	parent := filepath.Join(permDir, "parent")
	outsideDir := filepath.Join(root, "outside")
	for _, dir := range []string{parent, outsideDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prevAllowed := allowedWritePrefixes
	allowedWritePrefixes = []string{permDir}
	t.Cleanup(func() {
		allowedWritePrefixes = prevAllowed
	})

	path, err := sanitizeWritePath(filepath.Join(parent, "payload"))
	if err != nil {
		t.Fatalf("sanitizeWritePath() error = %v", err)
	}
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, parent); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomicNoFollow(path, []byte("forbidden"), 0o600); err == nil {
		t.Fatal("writeFileAtomicNoFollow() error = nil, want swapped-parent rejection")
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "payload")); !os.IsNotExist(err) {
		t.Fatalf("outside payload exists or stat error unexpected: %v", err)
	}
}

func TestWriteConfiguredFileAppendAppliesPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.txt")
	if err := os.WriteFile(path, []byte("existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	item := writeFileItem{
		Path:        path,
		Content:     "appended\n",
		Permissions: "0600",
		Append:      true,
	}
	prevAllowed := allowedWritePrefixes
	allowedWritePrefixes = []string{dir}
	t.Cleanup(func() {
		allowedWritePrefixes = prevAllowed
	})

	if err := writeConfiguredFile(item); err != nil {
		t.Fatalf("writeConfiguredFile() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %#o, want 0600", info.Mode().Perm())
	}
}

func TestWriteFilesAppendIsNotRepeatedAfterLaterFailure(t *testing.T) {
	root := t.TempDir()
	permDir := filepath.Join(root, "perm")
	target := filepath.Join(permDir, "existing.txt")
	if err := os.MkdirAll(permDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prevAllowed := allowedWritePrefixes
	allowedWritePrefixes = []string{permDir}
	t.Cleanup(func() {
		allowedWritePrefixes = prevAllowed
	})

	doc := cloudConfigDoc{WriteFiles: []writeFileItem{
		{Path: target, Content: "once\n", Append: true},
		{Path: filepath.Join(root, "outside.txt"), Content: "invalid"},
	}}
	opts := Options{StateDir: filepath.Join(root, "state")}
	handler := writeFilesHandler{}
	for attempt := 0; attempt < 2; attempt++ {
		err := handler.Apply(NewModuleContext(opts, doc, &Result{}))
		if err == nil {
			t.Fatal("Apply() error = nil, want later path validation failure")
		}
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "existing\nonce\n" {
		t.Fatalf("appended content = %q, want one append", content)
	}
}
