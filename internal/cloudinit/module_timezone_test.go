package cloudinit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyTimezonePersistsAndReappliesDeterministically(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte("#cloud-config\ntimezone: UTC\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	stateDir := filepath.Join(root, "state")
	opts := Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	}

	var calls []string
	prevApplyTimezone := applyTimezoneSetting
	applyTimezoneSetting = func(location string) error {
		calls = append(calls, location)
		return nil
	}
	t.Cleanup(func() {
		applyTimezoneSetting = prevApplyTimezone
	})

	result, err := Apply(opts)
	if err != nil {
		t.Fatalf("Apply() first run error = %v", err)
	}
	if got := strings.Join(result.ModulesApplied, ","); got != moduleTimezone {
		t.Fatalf("ModulesApplied = %q, want %s", got, moduleTimezone)
	}

	raw, err := os.ReadFile(filepath.Join(stateDir, timezoneFile))
	if err != nil {
		t.Fatalf("ReadFile(timezone state): %v", err)
	}
	if got := strings.TrimSpace(string(raw)); got != "UTC" {
		t.Fatalf("timezone state = %q, want UTC", got)
	}

	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte("#cloud-config\ntimezone: Europe/Berlin\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(updated user-data): %v", err)
	}
	result, err = Apply(opts)
	if err != nil {
		t.Fatalf("Apply() second run error = %v", err)
	}
	if len(result.ModulesApplied) != 0 {
		t.Fatalf("second run ModulesApplied = %v, want none", result.ModulesApplied)
	}
	if got := strings.Join(calls, ","); got != "UTC,UTC" {
		t.Fatalf("applyTimezoneSetting calls = %q, want UTC,UTC", got)
	}

	location, err := ReadTimezoneState(stateDir)
	if err != nil {
		t.Fatalf("ReadTimezoneState() error = %v", err)
	}
	if location != "UTC" {
		t.Fatalf("ReadTimezoneState() = %q, want UTC", location)
	}
}

func TestApplyReappliesPersistedTimezoneWithoutSeed(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(state): %v", err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, timezoneFile), []byte("UTC\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(timezone state): %v", err)
	}

	var calls []string
	prevApplyTimezone := applyTimezoneSetting
	applyTimezoneSetting = func(location string) error {
		calls = append(calls, location)
		return nil
	}
	t.Cleanup(func() {
		applyTimezoneSetting = prevApplyTimezone
	})

	_, err := Apply(Options{
		SeedDir:          filepath.Join(root, "missing-seed"),
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got := strings.Join(calls, ","); got != "UTC" {
		t.Fatalf("applyTimezoneSetting calls = %q, want UTC", got)
	}
}

func TestApplyTimezoneFromState(t *testing.T) {
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stateDir, timezoneFile), []byte("UTC\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var applied string
	prevApplyTimezone := applyTimezoneSetting
	applyTimezoneSetting = func(location string) error {
		applied = location
		return nil
	}
	t.Cleanup(func() {
		applyTimezoneSetting = prevApplyTimezone
	})

	if err := ApplyTimezoneFromState(stateDir); err != nil {
		t.Fatalf("ApplyTimezoneFromState() error = %v", err)
	}
	if applied != "UTC" {
		t.Fatalf("applied timezone = %q, want UTC", applied)
	}
}

func TestNormalizeTimezone(t *testing.T) {
	location, err := normalizeTimezone(" UTC ")
	if err != nil {
		t.Fatalf("normalizeTimezone(valid) error = %v", err)
	}
	if location != "UTC" {
		t.Fatalf("normalizeTimezone(valid) = %q, want UTC", location)
	}

	_, err = normalizeTimezone("Mars/Phobos")
	if err == nil {
		t.Fatalf("normalizeTimezone(invalid) error = nil, want invalid value")
	}
	if !strings.Contains(err.Error(), `timezone: invalid value "Mars/Phobos"`) {
		t.Fatalf("normalizeTimezone(invalid) error = %v, want invalid value message", err)
	}
}

func TestReadTimezoneStateRejectsInvalidPersistedValue(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, timezoneFile), []byte("Mars/Phobos\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(timezone state): %v", err)
	}
	_, err := ReadTimezoneState(root)
	if err == nil {
		t.Fatalf("ReadTimezoneState() error = nil, want invalid value")
	}
	if !strings.Contains(err.Error(), `timezone: invalid value "Mars/Phobos"`) {
		t.Fatalf("ReadTimezoneState() error = %v, want invalid value message", err)
	}
}
