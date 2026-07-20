package cloudinit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyModulesOnceAndReapplyHostname(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}

	writeTarget := filepath.Join(t.TempDir(), "from-cloud-init.txt")
	userData := `#cloud-config
hostname: edge1
fqdn: edge1.example.test
prefer_fqdn_over_hostname: true
write_files:
  - path: ` + writeTarget + `
    content: first
ntp:
  pools:
    - 0.pool.ntp.org
  servers:
    - ntp.internal
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	stateDir := filepath.Join(root, "state")
	opts := Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	}

	var hostnameCalls []string
	prevSetHostname := setHostname
	setHostname = func(name []byte) error {
		hostnameCalls = append(hostnameCalls, string(name))
		return nil
	}
	t.Cleanup(func() {
		setHostname = prevSetHostname
	})

	result, err := Apply(opts)
	if err != nil {
		t.Fatalf("Apply() first run error = %v", err)
	}
	if result.Source == "" {
		t.Fatalf("expected non-empty result.Source")
	}
	if got := strings.Join(result.ModulesApplied, ","); got != "write_files,hostname,ntp" {
		t.Fatalf("ModulesApplied = %q, want write_files,hostname,ntp", got)
	}

	written, err := os.ReadFile(writeTarget)
	if err != nil {
		t.Fatalf("ReadFile(write target): %v", err)
	}
	if string(written) != "first" {
		t.Fatalf("write target = %q, want %q", string(written), "first")
	}

	serversRaw, err := os.ReadFile(filepath.Join(stateDir, ntpStateFile))
	if err != nil {
		t.Fatalf("ReadFile(ntp state): %v", err)
	}
	if got := strings.TrimSpace(string(serversRaw)); got != "0.pool.ntp.org\nntp.internal" {
		t.Fatalf("ntp state = %q, want pools+servers", got)
	}

	for _, module := range []string{moduleWriteFile, moduleHostname, moduleNTP} {
		if _, err := os.Stat(filepath.Join(stateDir, "modules", module+".done")); err != nil {
			t.Fatalf("module marker for %s missing: %v", module, err)
		}
	}

	updatedUserData := strings.Replace(userData, "first", "second", 1)
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(updatedUserData), 0o600); err != nil {
		t.Fatalf("WriteFile(updated user-data): %v", err)
	}
	result, err = Apply(opts)
	if err != nil {
		t.Fatalf("Apply() second run error = %v", err)
	}
	if len(result.ModulesApplied) != 0 {
		t.Fatalf("second run ModulesApplied = %v, want none", result.ModulesApplied)
	}

	written, err = os.ReadFile(writeTarget)
	if err != nil {
		t.Fatalf("ReadFile(write target after second run): %v", err)
	}
	if string(written) != "first" {
		t.Fatalf("write target after second run = %q, want %q", string(written), "first")
	}
	if got := len(hostnameCalls); got != 2 {
		t.Fatalf("setHostname calls = %d, want 2", got)
	}
	if hostnameCalls[0] != "edge1.example.test" || hostnameCalls[1] != "edge1.example.test" {
		t.Fatalf("setHostname calls = %v, want fqdn both runs", hostnameCalls)
	}
}

func TestApplyRejectsWriteFilesOutsideAllowedPaths(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
write_files:
  - path: /etc/forbidden
    content: nope
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	prevSetHostname := setHostname
	setHostname = func(name []byte) error { return nil }
	t.Cleanup(func() {
		setHostname = prevSetHostname
	})

	_, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         filepath.Join(root, "state"),
	})
	if err == nil {
		t.Fatalf("Apply() error = nil, want write_files path rejection")
	}
	if !strings.Contains(err.Error(), "outside allowed prefixes") {
		t.Fatalf("Apply() error = %v, want allowed-prefix message", err)
	}
}

func TestApplyReappliesPersistedHostnameWithoutSeed(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(state): %v", err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, hostnameFile), []byte("persisted-host\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(hostname state): %v", err)
	}

	var calls []string
	prevSetHostname := setHostname
	setHostname = func(name []byte) error {
		calls = append(calls, string(name))
		return nil
	}
	t.Cleanup(func() {
		setHostname = prevSetHostname
	})

	_, err := Apply(Options{
		SeedDir:          filepath.Join(root, "missing-seed"),
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(calls) != 1 || calls[0] != "persisted-host" {
		t.Fatalf("setHostname calls = %v, want [persisted-host]", calls)
	}
}

func TestReadNTPState(t *testing.T) {
	root := t.TempDir()

	if err := os.WriteFile(filepath.Join(root, ntpStateFile), []byte(ntpDisabled+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(disabled): %v", err)
	}
	servers, disabled, err := ReadNTPState(root)
	if err != nil {
		t.Fatalf("ReadNTPState(disabled) error = %v", err)
	}
	if !disabled || len(servers) != 0 {
		t.Fatalf("ReadNTPState(disabled) = servers=%v disabled=%t, want none/true", servers, disabled)
	}

	if err := os.WriteFile(filepath.Join(root, ntpStateFile), []byte("a.pool\nb.pool\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(servers): %v", err)
	}
	servers, disabled, err = ReadNTPState(root)
	if err != nil {
		t.Fatalf("ReadNTPState(servers) error = %v", err)
	}
	if disabled || len(servers) != 2 || servers[0] != "a.pool" || servers[1] != "b.pool" {
		t.Fatalf("ReadNTPState(servers) = servers=%v disabled=%t, want [a.pool b.pool]/false", servers, disabled)
	}
}
