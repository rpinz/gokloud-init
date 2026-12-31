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

func TestApplyOrdersExtendedModulesByStageAndKeepsIdempotency(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
storage:
  version: 1
  config:
    - type: disk
      id: perm-disk
      path: /dev/disk/by-id/virtio-perm
    - type: format
      id: perm-fs
      volume: perm-disk
      fstype: ext4
mounts:
  - [ "UUID=perm", "/perm/data", "ext4", "rw,noatime", "0", "2" ]
timezone: UTC
power_state_change:
  mode: reboot
  delay: now
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	prevProbe := probeStorageFilesystem
	prevFormat := formatStorageFilesystem
	prevApplyTimezone := applyTimezoneSetting
	prevPowerRunner := runPowerStateAction
	stubMountOperations(t, map[string]bool{})
	var probeCalls, formatCalls, powerCalls int
	var timezoneCalls []string
	probeStorageFilesystem = func(device string) (storageFilesystemProbe, error) {
		probeCalls++
		return storageFilesystemProbe{}, nil
	}
	formatStorageFilesystem = func(device, fstype, label string) error {
		formatCalls++
		return nil
	}
	applyTimezoneSetting = func(location string) error {
		timezoneCalls = append(timezoneCalls, location)
		return nil
	}
	runPowerStateAction = func(req powerStateRequest) error {
		powerCalls++
		return nil
	}
	t.Cleanup(func() {
		probeStorageFilesystem = prevProbe
		formatStorageFilesystem = prevFormat
		applyTimezoneSetting = prevApplyTimezone
		runPowerStateAction = prevPowerRunner
	})

	opts := Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         filepath.Join(root, "state"),
	}
	first, err := Apply(opts)
	if err != nil {
		t.Fatalf("Apply() first run error = %v", err)
	}
	wantFirst := []string{moduleStorage, moduleMounts, moduleTimezone, modulePowerState}
	if strings.Join(first.ModulesApplied, ",") != strings.Join(wantFirst, ",") {
		t.Fatalf("first run ModulesApplied = %v, want %v", first.ModulesApplied, wantFirst)
	}

	second, err := Apply(opts)
	if err != nil {
		t.Fatalf("Apply() second run error = %v", err)
	}
	if len(second.ModulesApplied) != 0 {
		t.Fatalf("second run ModulesApplied = %v, want none", second.ModulesApplied)
	}
	if probeCalls != 1 || formatCalls != 1 {
		t.Fatalf("storage probe/format calls = %d/%d, want 1/1", probeCalls, formatCalls)
	}
	if powerCalls != 1 {
		t.Fatalf("power runner calls = %d, want 1", powerCalls)
	}
	if got := strings.Join(timezoneCalls, ","); got != "UTC,UTC" {
		t.Fatalf("timezone apply calls = %q, want UTC,UTC", got)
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

func TestParseUserDataExtendedSchemaSubset(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
ssh_authorized_keys:
  - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockTopLevelKey test@example
ssh:
  enabled: true
users:
  - name: root
    ssh_authorized_keys:
      - ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQMockUserKey root@example
storage:
  version: 1
  config:
    - type: disk
      id: disk0
      path: /dev/sda
    - type: partition
      id: disk0-part1
      device: disk0
    - type: format
      id: fs0
      volume: disk0-part1
      fstype: ext4
mounts:
  - [ "LABEL=perm", "/perm", "ext4", "defaults", "0", "2" ]
timezone: UTC
ca_certs:
  remove_defaults: false
  trusted:
    - |
` + indentForYAML(testValidPEM) + `
power_state_change:
  mode: reboot
  delay: now
  timeout: 30
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}
	doc, err := parseUserData(seed)
	if err != nil {
		t.Fatalf("parseUserData() error = %v", err)
	}
	if doc == nil {
		t.Fatalf("parseUserData() = nil doc, want parsed document")
	}
	if len(doc.SSHAuthorizedKeys) != 1 {
		t.Fatalf("len(doc.SSHAuthorizedKeys) = %d, want 1", len(doc.SSHAuthorizedKeys))
	}
	if doc.SSH == nil || doc.SSH.Enabled == nil || !*doc.SSH.Enabled {
		t.Fatalf("doc.SSH = %#v, want enabled=true", doc.SSH)
	}
	if len(doc.Users) != 1 || doc.Users[0].Name != "root" {
		t.Fatalf("doc.Users = %#v, want single root entry", doc.Users)
	}
	if doc.Storage == nil || doc.Storage.Version != 1 || len(doc.Storage.Config) != 3 {
		t.Fatalf("doc.Storage = %#v, want version=1 with 3 config entries", doc.Storage)
	}
	if len(doc.Mounts) != 1 {
		t.Fatalf("len(doc.Mounts) = %d, want 1", len(doc.Mounts))
	}
	if doc.Timezone != "UTC" {
		t.Fatalf("doc.Timezone = %q, want UTC", doc.Timezone)
	}
	if doc.CACerts == nil || len(doc.CACerts.Trusted) != 1 {
		t.Fatalf("doc.CACerts = %#v, want one trusted cert", doc.CACerts)
	}
	if doc.PowerStateChange == nil || doc.PowerStateChange.Mode != "reboot" {
		t.Fatalf("doc.PowerStateChange = %#v, want mode reboot", doc.PowerStateChange)
	}
}

func TestParseUserDataAllowsDefaultUserEntry(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
users:
  - default
  - name: root
    ssh_authorized_keys:
      - ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockRootKey root@example
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}
	doc, err := parseUserData(seed)
	if err != nil {
		t.Fatalf("parseUserData() error = %v", err)
	}
	if doc == nil {
		t.Fatalf("parseUserData() = nil doc, want parsed document")
	}
	if len(doc.Users) != 1 {
		t.Fatalf("len(doc.Users) = %d, want 1 non-default entry", len(doc.Users))
	}
	if doc.Users[0].Name != "root" {
		t.Fatalf("doc.Users[0].Name = %q, want root", doc.Users[0].Name)
	}
}

func TestParseUserDataRejectsUnsupportedExtendedForms(t *testing.T) {
	tests := []struct {
		name       string
		userData   string
		wantErrSub string
	}{
		{
			name: "ssh-authorized-keys-must-be-list",
			userData: `#cloud-config
ssh_authorized_keys: ssh-ed25519 AAAA test@example
`,
			wantErrSub: "ssh_authorized_keys: unsupported form",
		},
		{
			name: "ssh-reject-unsupported-field",
			userData: `#cloud-config
ssh:
  policy: locked-down
`,
			wantErrSub: `ssh: unsupported field "policy"`,
		},
		{
			name: "users-reject-unsupported-field",
			userData: `#cloud-config
users:
  - name: root
    groups: [wheel]
`,
			wantErrSub: `users[0]: unsupported field "groups"`,
		},
		{
			name: "storage-version-rejected",
			userData: `#cloud-config
storage:
  version: 2
`,
			wantErrSub: "storage.version: unsupported value 2",
		},
		{
			name: "mounts-entry-must-be-list",
			userData: `#cloud-config
mounts:
  - source: LABEL=perm
    target: /perm
`,
			wantErrSub: "mounts[0]: unsupported form",
		},
		{
			name: "timezone-invalid",
			userData: `#cloud-config
timezone: Mars/Phobos
`,
			wantErrSub: `timezone: invalid value "Mars/Phobos"`,
		},
		{
			name: "ca-certs-invalid-pem",
			userData: `#cloud-config
ca_certs:
  trusted:
    - "not-a-cert"
`,
			wantErrSub: "ca_certs.trusted[0]: invalid PEM certificate",
		},
		{
			name: "power-state-unsupported-field",
			userData: `#cloud-config
power_state_change:
  mode: reboot
  condition: true
`,
			wantErrSub: `power_state_change: unsupported field "condition"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			seed := filepath.Join(root, "seed")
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

func TestApplyFailsEarlyOnExtendedSchemaValidation(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	writeTarget := filepath.Join(t.TempDir(), "should-not-be-written.txt")
	userData := `#cloud-config
write_files:
  - path: ` + writeTarget + `
    content: should-not-apply
power_state_change:
  mode: reboot
  condition: true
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
		t.Fatalf("Apply() error = nil, want validation failure")
	}
	if !strings.Contains(err.Error(), `power_state_change: unsupported field "condition"`) {
		t.Fatalf("Apply() error = %v, want power_state_change validation message", err)
	}
	if _, statErr := os.Stat(writeTarget); !os.IsNotExist(statErr) {
		t.Fatalf("write target exists or stat error unexpected: %v", statErr)
	}
}

func indentForYAML(content string) string {
	lines := strings.Split(strings.TrimSpace(content), "\n")
	for i := range lines {
		lines[i] = "      " + lines[i]
	}
	return strings.Join(lines, "\n")
}

const testValidPEM = `
-----BEGIN CERTIFICATE-----
MIIDBTCCAe2gAwIBAgIUeHbhwmJ1Po9yXO/3hQevMaAC018wDQYJKoZIhvcNAQEL
BQAwEjEQMA4GA1UEAwwHdGVzdC1jYTAeFw0yNjA3MjAwOTMyMTNaFw0yNzA3MjAw
OTMyMTNaMBIxEDAOBgNVBAMMB3Rlc3QtY2EwggEiMA0GCSqGSIb3DQEBAQUAA4IB
DwAwggEKAoIBAQCeKyVvgx8sZeRBIqgkiTsSeeMYk6l9zFumHH20K5hLJCOIdX1m
v0A/NyXTV4CkvltbKsXadc57daf9JcP8pF1BmrzA857f3R2+k8Ex4XeXKFqPxwRw
mjQxmil91mgRue9UanrTdbP76L//UznfeU7Ls3ljN2a5KA9cw2ggmw4fGQ+wmNPv
q5oqUa7JDpStSwH1Nat3kIDlODdX7F4zV0E6ZgwJ71QyK/sqI5H8fz4YL7s55w+J
AuNuXq9cUfjTp//SBttT0x0MT0TUR5prfIJ3tm5TlfFh/IJ8JM/6pwN1ILiodmnn
PXx5DobLEvrR0CYgHZd2SGS6/3BkFMdApVHLAgMBAAGjUzBRMB0GA1UdDgQWBBRe
JD65GvCPTuT4t4t3oJy0NCrrDjAfBgNVHSMEGDAWgBReJD65GvCPTuT4t4t3oJy0
NCrrDjAPBgNVHRMBAf8EBTADAQH/MA0GCSqGSIb3DQEBCwUAA4IBAQAvqEQI7IDv
funR1X5BCib3bOddPkdDnaVtBekoENquB3GOifbZVaVRqtElXREM8cJKnJVdwlSr
mrhYHQYNZpP49xFhamF2NzuolZq4rqp06uy/dL8764Re6YVgJJZM96seAncbMF+1
Tfxd331eKLuRTJNYvBfUIh/OpBZ+NXXizeN6dXPfSh17B2rU51g/IDH9US+F/2OE
SksBd5Q6YOeqQK44ST0N1Zq9R7b0kCltY7onHQIF91kMVWCJXe2dYL+DDTkvehNa
21dWfECkU5cGk+VLZOh0HVAsAPRaEqH7Aptl0hXXYtvDu8iN+YnfmzFdMfwCr0j8
p6FFFmNRQZQg
-----END CERTIFICATE-----
`
