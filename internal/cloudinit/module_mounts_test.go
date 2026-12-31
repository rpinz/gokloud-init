package cloudinit

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBuildMountEntriesCanonicalOrderingAndReconciliation(t *testing.T) {
	entries, err := buildMountEntries([][]any{
		{"UUID=first", "/perm/data", "ext4", "ro", "0", "2"},
		{"UUID=logs", "/perm/logs", "ext4", "defaults", "0", "2"},
		{"UUID=second", "/perm/data", "ext4", "rw,noatime", "0", "2"},
	})
	if err != nil {
		t.Fatalf("buildMountEntries() error = %v", err)
	}
	want := []mountEntry{
		{
			Source:  "UUID=second",
			Target:  "/perm/data",
			FSType:  "ext4",
			Options: "rw,nosuid,nodev,noatime,nofail",
			Freq:    0,
			PassNo:  2,
		},
		{
			Source:  "UUID=logs",
			Target:  "/perm/logs",
			FSType:  "ext4",
			Options: "defaults,nosuid,nodev,nofail",
			Freq:    0,
			PassNo:  2,
		},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("buildMountEntries() = %#v, want %#v", entries, want)
	}
}

func TestBuildMountEntriesRejectsUnsafeForms(t *testing.T) {
	tests := []struct {
		name       string
		mounts     [][]any
		wantErrSub string
	}{
		{
			name:       "target-outside-allowlist",
			mounts:     [][]any{{"UUID=data", "/etc", "ext4", "defaults", "0", "2"}},
			wantErrSub: `outside allowed mount targets`,
		},
		{
			name:       "unsafe-option-exec",
			mounts:     [][]any{{"UUID=data", "/perm/data", "ext4", "exec", "0", "2"}},
			wantErrSub: `option "exec" is unsupported`,
		},
		{
			name:       "unsupported-option-bind",
			mounts:     [][]any{{"UUID=data", "/perm/data", "ext4", "bind", "0", "2"}},
			wantErrSub: `option "bind" is unsupported`,
		},
		{
			name:       "passno-too-large",
			mounts:     [][]any{{"UUID=data", "/perm/data", "ext4", "defaults", "0", "3"}},
			wantErrSub: `must be <= 2`,
		},
		{
			name:       "source-whitespace",
			mounts:     [][]any{{"UUID=data disk", "/perm/data", "ext4", "defaults", "0", "2"}},
			wantErrSub: `must not contain whitespace`,
		},
		{
			name:       "target-whitespace",
			mounts:     [][]any{{"UUID=data", "/perm/data dir", "ext4", "defaults", "0", "2"}},
			wantErrSub: `must not contain whitespace`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildMountEntries(tc.mounts)
			if err == nil {
				t.Fatalf("buildMountEntries() error = nil, want substring %q", tc.wantErrSub)
			}
			if !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("buildMountEntries() error = %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}

func TestMountsHandlerReconcilesStateIdempotently(t *testing.T) {
	mounted := map[string]bool{}
	mountCalls := stubMountOperations(t, mounted)
	stateDir := filepath.Join(t.TempDir(), "state")
	opts := Options{StateDir: stateDir}
	doc := cloudConfigDoc{
		Mounts: [][]any{
			{"UUID=logs", "/perm/logs", "ext4", "defaults", "0", "2"},
			{"UUID=data", "/perm/data", "ext4", "rw,noatime", "0", "2"},
		},
	}

	handler := mountsHandler{}
	result := &Result{}
	if err := handler.Apply(NewModuleContext(opts, doc, result)); err != nil {
		t.Fatalf("Apply() first run error = %v", err)
	}
	if got := result.ModulesApplied; !reflect.DeepEqual(got, []string{moduleMounts}) {
		t.Fatalf("first run ModulesApplied = %v, want [%s]", got, moduleMounts)
	}

	statePath := filepath.Join(stateDir, mountsStateFile)
	wantState := "" +
		"UUID=data\t/perm/data\text4\trw,nosuid,nodev,noatime,nofail\t0\t2\n" +
		"UUID=logs\t/perm/logs\text4\tdefaults,nosuid,nodev,nofail\t0\t2\n"
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("ReadFile(state): %v", err)
	}
	if string(raw) != wantState {
		t.Fatalf("state content = %q, want %q", string(raw), wantState)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "modules", moduleMounts+".done")); err != nil {
		t.Fatalf("mounts module marker missing: %v", err)
	}

	second := &Result{}
	if err := handler.Apply(NewModuleContext(opts, doc, second)); err != nil {
		t.Fatalf("Apply() second run error = %v", err)
	}
	if len(second.ModulesApplied) != 0 {
		t.Fatalf("second run ModulesApplied = %v, want none", second.ModulesApplied)
	}

	for target := range mounted {
		mounted[target] = false
	}
	if err := os.WriteFile(statePath, []byte("UUID=logs\t/perm/logs\text4\tdefaults,nosuid,nodev,nofail\t0\t2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(tampered): %v", err)
	}
	third := &Result{}
	if err := handler.Apply(NewModuleContext(opts, doc, third)); err != nil {
		t.Fatalf("Apply() third run error = %v", err)
	}
	if got := third.ModulesApplied; !reflect.DeepEqual(got, []string{moduleMounts}) {
		t.Fatalf("third run ModulesApplied = %v, want [%s]", got, moduleMounts)
	}
	raw, err = os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("ReadFile(state after reconcile): %v", err)
	}
	if string(raw) != wantState {
		t.Fatalf("reconciled state content = %q, want %q", string(raw), wantState)
	}
	if *mountCalls != 4 {
		t.Fatalf("mount calls = %d, want four after unmounting and reconciling", *mountCalls)
	}
}

func TestParseUserDataRejectsUnsafeMountPolicies(t *testing.T) {
	tests := []struct {
		name       string
		userData   string
		wantErrSub string
	}{
		{
			name: "mount-target-outside-allowlist",
			userData: `#cloud-config
mounts:
  - [ "UUID=data", "/etc", "ext4", "defaults", "0", "2" ]
`,
			wantErrSub: `outside allowed mount targets`,
		},
		{
			name: "mount-option-unsafe",
			userData: `#cloud-config
mounts:
  - [ "UUID=data", "/perm/data", "ext4", "exec", "0", "2" ]
`,
			wantErrSub: `option "exec" is unsupported`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			seed := filepath.Join(t.TempDir(), "seed")
			if err := os.MkdirAll(seed, 0o755); err != nil {
				t.Fatalf("MkdirAll(seed): %v", err)
			}
			if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(tc.userData), 0o600); err != nil {
				t.Fatalf("WriteFile(user-data): %v", err)
			}
			_, err := parseUserData(seed)
			if err == nil {
				t.Fatalf("parseUserData() error = nil, want substring %q", tc.wantErrSub)
			}
			if !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("parseUserData() error = %v, want substring %q", err, tc.wantErrSub)
			}
		})
	}
}

func TestMountsHandlerRemovesPersistedStateWhenMountsEmpty(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "state")
	statePath := filepath.Join(stateDir, mountsStateFile)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		t.Fatalf("MkdirAll(state path dir): %v", err)
	}
	if err := os.WriteFile(statePath, []byte("UUID=stale\t/perm/stale\text4\tdefaults,nosuid,nodev,nofail\t0\t2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(stale state): %v", err)
	}

	stubMountOperations(t, map[string]bool{})
	opts := Options{StateDir: stateDir}
	doc := cloudConfigDoc{Mounts: [][]any{}}
	handler := mountsHandler{}

	first := &Result{}
	if err := handler.Apply(NewModuleContext(opts, doc, first)); err != nil {
		t.Fatalf("Apply() first run error = %v", err)
	}
	if got := first.ModulesApplied; !reflect.DeepEqual(got, []string{moduleMounts}) {
		t.Fatalf("first run ModulesApplied = %v, want [%s]", got, moduleMounts)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("mounts state file still exists or stat error unexpected: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "modules", moduleMounts+".done")); err != nil {
		t.Fatalf("mounts module marker missing: %v", err)
	}

	second := &Result{}
	if err := handler.Apply(NewModuleContext(opts, doc, second)); err != nil {
		t.Fatalf("Apply() second run error = %v", err)
	}
	if len(second.ModulesApplied) != 0 {
		t.Fatalf("second run ModulesApplied = %v, want none", second.ModulesApplied)
	}
}

func TestMountsHandlerAppliesConfiguredMountOnce(t *testing.T) {
	mounted := map[string]bool{}
	mountCalls := stubMountOperations(t, mounted)
	stateDir := filepath.Join(t.TempDir(), "state")
	opts := Options{StateDir: stateDir}
	doc := cloudConfigDoc{Mounts: [][]any{
		{"UUID=data", "/perm/data", "ext4", "rw", "0", "2"},
	}}
	handler := mountsHandler{}

	first := &Result{}
	if err := handler.Apply(NewModuleContext(opts, doc, first)); err != nil {
		t.Fatalf("Apply() first run error = %v", err)
	}
	if *mountCalls != 1 || !mounted["/perm/data"] {
		t.Fatalf("mount calls/status = %d/%t, want 1/true", *mountCalls, mounted["/perm/data"])
	}

	second := &Result{}
	if err := handler.Apply(NewModuleContext(opts, doc, second)); err != nil {
		t.Fatalf("Apply() second run error = %v", err)
	}
	if *mountCalls != 1 {
		t.Fatalf("mount calls = %d, want one mount across repeated applies", *mountCalls)
	}
}

func stubMountOperations(t *testing.T, mounted map[string]bool) *int {
	t.Helper()
	previousMounted := mountTargetIsMounted
	previousMount := mountFilesystem
	calls := 0
	mountTargetIsMounted = func(target string) (bool, error) {
		return mounted[target], nil
	}
	mountFilesystem = func(entry mountEntry) error {
		calls++
		mounted[entry.Target] = true
		return nil
	}
	t.Cleanup(func() {
		mountTargetIsMounted = previousMounted
		mountFilesystem = previousMount
	})
	return &calls
}
