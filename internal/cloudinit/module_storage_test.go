package cloudinit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorageHandlerFormatsMissingFilesystemAndWritesState(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")

	doc := cloudConfigDoc{
		Storage: &storageConfig{
			Version: 1,
			Config: []storageConfigItem{
				{Type: "disk", ID: "perm-disk", Path: "/dev/disk/by-id/virtio-perm"},
				{Type: "format", ID: "perm-fs", Volume: "perm-disk", FSType: "ext4", Label: "perm"},
			},
		},
	}
	result := &Result{}
	ctx := NewModuleContext(Options{StateDir: stateDir}, doc, result)

	var formatCalls []string
	prevProbe := probeStorageFilesystem
	prevFormat := formatStorageFilesystem
	probeStorageFilesystem = func(device string) (storageFilesystemProbe, error) {
		return storageFilesystemProbe{}, nil
	}
	formatStorageFilesystem = func(device, fstype, label string) error {
		formatCalls = append(formatCalls, device+"|"+fstype+"|"+label)
		return nil
	}
	t.Cleanup(func() {
		probeStorageFilesystem = prevProbe
		formatStorageFilesystem = prevFormat
	})

	if err := (storageHandler{}).Apply(ctx); err != nil {
		t.Fatalf("storageHandler.Apply() error = %v", err)
	}
	if got, want := len(formatCalls), 1; got != want {
		t.Fatalf("format call count = %d, want %d", got, want)
	}
	if got, want := formatCalls[0], "/dev/disk/by-id/virtio-perm|ext4|perm"; got != want {
		t.Fatalf("format call = %q, want %q", got, want)
	}
	if got := strings.Join(result.ModulesApplied, ","); got != moduleStorage {
		t.Fatalf("ModulesApplied = %q, want %q", got, moduleStorage)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "modules", moduleStorage+".done")); err != nil {
		t.Fatalf("storage module marker missing: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(stateDir, storageStateFile))
	if err != nil {
		t.Fatalf("ReadFile(storage state): %v", err)
	}
	var state storageState
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("Unmarshal(storage state): %v", err)
	}
	if len(state.Targets) != 1 || state.Targets[0].Action != "formatted" {
		t.Fatalf("storage state targets = %#v, want single formatted target", state.Targets)
	}
}

func TestStorageHandlerRefusesPartitionedDisk(t *testing.T) {
	doc := cloudConfigDoc{
		Storage: &storageConfig{
			Version: 1,
			Config: []storageConfigItem{
				{Type: "disk", ID: "perm-disk", Path: "/dev/disk/by-id/virtio-perm"},
				{Type: "format", ID: "perm-fs", Volume: "perm-disk", FSType: "ext4"},
			},
		},
	}
	prevProbe := probeStorageFilesystem
	prevFormat := formatStorageFilesystem
	probeStorageFilesystem = func(string) (storageFilesystemProbe, error) {
		return storageFilesystemProbe{partitioned: true, exists: true}, nil
	}
	formatCalls := 0
	formatStorageFilesystem = func(string, string, string) error {
		formatCalls++
		return nil
	}
	t.Cleanup(func() {
		probeStorageFilesystem = prevProbe
		formatStorageFilesystem = prevFormat
	})

	err := (storageHandler{}).Apply(NewModuleContext(Options{StateDir: t.TempDir()}, doc, &Result{}))
	if err == nil || !strings.Contains(err.Error(), "has a partition table") {
		t.Fatalf("Apply() error = %v, want partition-table refusal", err)
	}
	if formatCalls != 0 {
		t.Fatalf("formatStorageFilesystem() calls = %d, want 0", formatCalls)
	}
}

func TestParseStorageFilesystemProbeDetectsPartitionTable(t *testing.T) {
	probe := parseStorageFilesystemProbe("PTUUID=1234\nPTTYPE=gpt\n")
	if !probe.partitioned || !probe.exists {
		t.Fatalf("probe = %#v, want existing partitioned device", probe)
	}
}

func TestStorageHandlerRejectsUnsafeDiskTarget(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")

	doc := cloudConfigDoc{
		Storage: &storageConfig{
			Version: 1,
			Config: []storageConfigItem{
				{Type: "disk", ID: "perm-disk", Path: "/dev/sda"},
				{Type: "format", ID: "perm-fs", Volume: "perm-disk", FSType: "ext4"},
			},
		},
	}
	ctx := NewModuleContext(Options{StateDir: stateDir}, doc, &Result{})

	err := (storageHandler{}).Apply(ctx)
	if err == nil {
		t.Fatalf("storageHandler.Apply() error = nil, want unsafe target rejection")
	}
	if !strings.Contains(err.Error(), "must reference a stable /dev/disk/by-* target") {
		t.Fatalf("storageHandler.Apply() error = %v, want /dev/disk/by-* guardrail message", err)
	}
}

func TestStorageHandlerRejectsPartitionOrchestration(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")

	doc := cloudConfigDoc{
		Storage: &storageConfig{
			Version: 1,
			Config: []storageConfigItem{
				{Type: "disk", ID: "perm-disk", Path: "/dev/disk/by-id/virtio-perm"},
				{Type: "partition", ID: "perm-part", Device: "perm-disk"},
			},
		},
	}
	ctx := NewModuleContext(Options{StateDir: stateDir}, doc, &Result{})

	err := (storageHandler{}).Apply(ctx)
	if err == nil {
		t.Fatalf("storageHandler.Apply() error = nil, want partition rejection")
	}
	if !strings.Contains(err.Error(), "partition orchestration is not implemented") {
		t.Fatalf("storageHandler.Apply() error = %v, want partition guardrail message", err)
	}
}

func TestStorageHandlerIsIdempotentAfterDoneMarker(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	doc := cloudConfigDoc{
		Storage: &storageConfig{
			Version: 1,
			Config: []storageConfigItem{
				{Type: "disk", ID: "perm-disk", Path: "/dev/disk/by-id/virtio-perm"},
				{Type: "format", ID: "perm-fs", Volume: "perm-disk", FSType: "ext4"},
			},
		},
	}

	var probeCalls, formatCalls int
	prevProbe := probeStorageFilesystem
	prevFormat := formatStorageFilesystem
	probeStorageFilesystem = func(device string) (storageFilesystemProbe, error) {
		probeCalls++
		return storageFilesystemProbe{}, nil
	}
	formatStorageFilesystem = func(device, fstype, label string) error {
		formatCalls++
		return nil
	}
	t.Cleanup(func() {
		probeStorageFilesystem = prevProbe
		formatStorageFilesystem = prevFormat
	})

	firstResult := &Result{}
	firstCtx := NewModuleContext(Options{StateDir: stateDir}, doc, firstResult)
	if err := (storageHandler{}).Apply(firstCtx); err != nil {
		t.Fatalf("first Apply() error = %v", err)
	}
	secondResult := &Result{}
	secondCtx := NewModuleContext(Options{StateDir: stateDir}, doc, secondResult)
	if err := (storageHandler{}).Apply(secondCtx); err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if probeCalls != 1 || formatCalls != 1 {
		t.Fatalf("probe/format calls after two runs = %d/%d, want 1/1", probeCalls, formatCalls)
	}
	if len(secondResult.ModulesApplied) != 0 {
		t.Fatalf("second result ModulesApplied = %v, want none", secondResult.ModulesApplied)
	}
}

func TestStorageHandlerRejectsExistingFilesystemMismatch(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	doc := cloudConfigDoc{
		Storage: &storageConfig{
			Version: 1,
			Config: []storageConfigItem{
				{Type: "disk", ID: "perm-disk", Path: "/dev/disk/by-id/virtio-perm"},
				{Type: "format", ID: "perm-fs", Volume: "perm-disk", FSType: "ext4"},
			},
		},
	}

	prevProbe := probeStorageFilesystem
	prevFormat := formatStorageFilesystem
	probeStorageFilesystem = func(device string) (storageFilesystemProbe, error) {
		return storageFilesystemProbe{exists: true, fstype: "xfs"}, nil
	}
	formatStorageFilesystem = func(device, fstype, label string) error {
		t.Fatalf("formatStorageFilesystem() unexpectedly called for existing filesystem")
		return nil
	}
	t.Cleanup(func() {
		probeStorageFilesystem = prevProbe
		formatStorageFilesystem = prevFormat
	})

	err := (storageHandler{}).Apply(NewModuleContext(Options{StateDir: stateDir}, doc, &Result{}))
	if err == nil {
		t.Fatalf("Apply() error = nil, want existing filesystem mismatch rejection")
	}
	if !strings.Contains(err.Error(), `already has filesystem "xfs"; refusing requested "ext4"`) {
		t.Fatalf("Apply() error = %v, want mismatch rejection", err)
	}
}

func TestStorageHandlerRejectsCIDATALabelTarget(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")

	doc := cloudConfigDoc{
		Storage: &storageConfig{
			Version: 1,
			Config: []storageConfigItem{
				{Type: "disk", ID: "seed-disk", Path: "/dev/disk/by-label/CIDATA"},
				{Type: "format", ID: "seed-fs", Volume: "seed-disk", FSType: "ext4"},
			},
		},
	}
	ctx := NewModuleContext(Options{StateDir: stateDir}, doc, &Result{})

	err := (storageHandler{}).Apply(ctx)
	if err == nil {
		t.Fatalf("storageHandler.Apply() error = nil, want CIDATA target rejection")
	}
	if !strings.Contains(err.Error(), "targets seed media label CIDATA and is unsafe") {
		t.Fatalf("storageHandler.Apply() error = %v, want CIDATA guardrail message", err)
	}
}

func TestStorageHandlerRejectsCIDATAAliasByProbedLabel(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	doc := cloudConfigDoc{
		Storage: &storageConfig{
			Version: 1,
			Config: []storageConfigItem{
				{Type: "disk", ID: "seed-disk", Path: "/dev/disk/by-id/virtio-seed-media"},
				{Type: "format", ID: "seed-fs", Volume: "seed-disk", FSType: "ext4"},
			},
		},
	}

	var formatCalls int
	prevProbe := probeStorageFilesystem
	prevFormat := formatStorageFilesystem
	probeStorageFilesystem = func(device string) (storageFilesystemProbe, error) {
		return storageFilesystemProbe{exists: true, fstype: "iso9660", label: "CIDATA"}, nil
	}
	formatStorageFilesystem = func(device, fstype, label string) error {
		formatCalls++
		return nil
	}
	t.Cleanup(func() {
		probeStorageFilesystem = prevProbe
		formatStorageFilesystem = prevFormat
	})

	err := (storageHandler{}).Apply(NewModuleContext(Options{StateDir: stateDir}, doc, &Result{}))
	if err == nil {
		t.Fatalf("Apply() error = nil, want CIDATA probe-label rejection")
	}
	if !strings.Contains(err.Error(), "seed media label CIDATA and is unsafe") {
		t.Fatalf("Apply() error = %v, want CIDATA rejection message", err)
	}
	if formatCalls != 0 {
		t.Fatalf("formatStorageFilesystem() calls = %d, want 0 when CIDATA is detected", formatCalls)
	}
}
