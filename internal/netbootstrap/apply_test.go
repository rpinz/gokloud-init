package netbootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyStaticFromUserData(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
network:
  version: 2
  ethernets:
    eth0:
      addresses:
        - 10.99.1.10/24
      gateway4: 10.99.1.1
      nameservers:
        addresses:
          - 10.99.1.1
          - 1.1.1.1
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Mode != "static" {
		t.Fatalf("result.Mode = %q, want static", result.Mode)
	}
	modeRaw, err := os.ReadFile(modePath)
	if err != nil {
		t.Fatalf("ReadFile(mode): %v", err)
	}
	if got := strings.TrimSpace(string(modeRaw)); got != "static" {
		t.Fatalf("mode = %q, want static", got)
	}
	leaseRaw, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatalf("ReadFile(static lease): %v", err)
	}
	leaseText := string(leaseRaw)
	if !strings.Contains(leaseText, `"IP": "10.99.1.10"`) {
		t.Fatalf("lease missing IP: %s", leaseText)
	}
	if !strings.Contains(leaseText, `"Netmask": "255.255.255.0"`) {
		t.Fatalf("lease missing netmask: %s", leaseText)
	}
}

func TestApplyDoesNotCommitStaticModeWhenLeaseWriteFails(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	userData := `#cloud-config
network:
  version: 2
  ethernets:
    eth1:
      addresses:
        - 10.1.2.3/24
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatal(err)
	}
	modePath := filepath.Join(root, "network", "mode")
	leasePath := filepath.Join(root, "blocked-lease")
	if err := os.Mkdir(leasePath, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	}); err == nil {
		t.Fatal("Apply() error = nil, want static lease write failure")
	}
	if _, err := os.Stat(modePath); !os.IsNotExist(err) {
		t.Fatalf("mode file exists after failed lease write, stat error = %v", err)
	}
}

func TestApplyReturnsConfiguredNetworkInterface(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte("#cloud-config\nnetwork: [invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	networkConfig := `version: 2
ethernets:
  eth1:
    dhcp4: true
`
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         filepath.Join(root, "network", "mode"),
		StaticLeasePath:  filepath.Join(root, "network", "lease.json"),
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Interface != "eth1" || result.Mode != "dhcp" {
		t.Fatalf("Apply() result = %#v, want DHCP on eth1", result)
	}
}

func TestApplyDefaultsToDHCPWhenNoSeed(t *testing.T) {
	root := t.TempDir()
	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          filepath.Join(root, "missing-seed"),
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Mode != "dhcp" {
		t.Fatalf("result.Mode = %q, want dhcp", result.Mode)
	}
	modeRaw, err := os.ReadFile(modePath)
	if err != nil {
		t.Fatalf("ReadFile(mode): %v", err)
	}
	if got := strings.TrimSpace(string(modeRaw)); got != "dhcp" {
		t.Fatalf("mode = %q, want dhcp", got)
	}
	if _, err := os.Stat(leasePath); !os.IsNotExist(err) {
		t.Fatalf("expected no static lease file, err=%v", err)
	}
}

func TestApplyPreservesExistingMode(t *testing.T) {
	root := t.TempDir()
	modePath := filepath.Join(root, "perm", "network", "mode")
	if err := os.MkdirAll(filepath.Dir(modePath), 0o755); err != nil {
		t.Fatalf("MkdirAll(mode dir): %v", err)
	}
	if err := os.WriteFile(modePath, []byte("dhcp\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mode): %v", err)
	}

	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
network:
  version: 2
  ethernets:
    eth0:
      addresses:
        - 10.10.10.10/24
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Applied {
		t.Fatalf("expected no new apply when mode already exists")
	}
	if result.Mode != "dhcp" {
		t.Fatalf("result.Mode = %q, want existing dhcp", result.Mode)
	}
	if _, err := os.Stat(leasePath); !os.IsNotExist(err) {
		t.Fatalf("static lease should not be created when mode already exists, err=%v", err)
	}
}

func TestApplyPreservesConfiguredInterfaceWithExistingMode(t *testing.T) {
	root := t.TempDir()
	modePath := filepath.Join(root, "network", "mode")
	if err := os.MkdirAll(filepath.Dir(modePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modePath, []byte("dhcp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	networkConfig := `version: 2
ethernets:
  eth1:
    dhcp4: true
`
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  filepath.Join(root, "network", "lease.json"),
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Applied || result.Mode != "dhcp" || result.Interface != "eth1" {
		t.Fatalf("Apply() result = %#v, want preserved DHCP mode and configured eth1", result)
	}
}

func TestApplyAuthoritativeOverridesExistingMode(t *testing.T) {
	root := t.TempDir()
	modePath := filepath.Join(root, "perm", "network", "mode")
	if err := os.MkdirAll(filepath.Dir(modePath), 0o755); err != nil {
		t.Fatalf("MkdirAll(mode dir): %v", err)
	}
	if err := os.WriteFile(modePath, []byte("dhcp\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mode): %v", err)
	}

	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
network:
  version: 2
  ethernets:
    eth0:
      addresses:
        - 10.10.10.10/24
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:                  seed,
		CIDATADevicePath:         filepath.Join(root, "missing-cidata"),
		ModePath:                 modePath,
		StaticLeasePath:          leasePath,
		SeedNetworkAuthoritative: true,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if !result.Applied {
		t.Fatalf("expected network apply with SeedNetworkAuthoritative=true")
	}
	if result.Mode != "static" {
		t.Fatalf("result.Mode = %q, want static", result.Mode)
	}
	modeRaw, err := os.ReadFile(modePath)
	if err != nil {
		t.Fatalf("ReadFile(mode): %v", err)
	}
	if got := strings.TrimSpace(string(modeRaw)); got != "static" {
		t.Fatalf("mode = %q, want static", got)
	}
	leaseRaw, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatalf("ReadFile(static lease): %v", err)
	}
	if !strings.Contains(string(leaseRaw), `"IP": "10.10.10.10"`) {
		t.Fatalf("static lease missing expected IP: %s", string(leaseRaw))
	}
}

func TestApplyAuthoritativeSwitchesToDHCPAndClearsStaticLease(t *testing.T) {
	root := t.TempDir()
	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	if err := os.MkdirAll(filepath.Dir(modePath), 0o755); err != nil {
		t.Fatalf("MkdirAll(mode dir): %v", err)
	}
	if err := os.WriteFile(modePath, []byte("static\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mode): %v", err)
	}
	if err := os.WriteFile(leasePath, []byte(`{"IP":"192.0.2.10","Netmask":"255.255.255.0"}`+"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(static lease): %v", err)
	}

	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
network:
  version: 2
  ethernets:
    eth0:
      dhcp4: true
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	result, err := Apply(Options{
		SeedDir:                  seed,
		CIDATADevicePath:         filepath.Join(root, "missing-cidata"),
		ModePath:                 modePath,
		StaticLeasePath:          leasePath,
		SeedNetworkAuthoritative: true,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if !result.Applied {
		t.Fatalf("expected network apply with SeedNetworkAuthoritative=true")
	}
	if result.Mode != "dhcp" {
		t.Fatalf("result.Mode = %q, want dhcp", result.Mode)
	}
	modeRaw, err := os.ReadFile(modePath)
	if err != nil {
		t.Fatalf("ReadFile(mode): %v", err)
	}
	if got := strings.TrimSpace(string(modeRaw)); got != "dhcp" {
		t.Fatalf("mode = %q, want dhcp", got)
	}
	if _, err := os.Stat(leasePath); !os.IsNotExist(err) {
		t.Fatalf("static lease should be removed when switching to dhcp, err=%v", err)
	}
}

func TestNetworkConfigOverridesUserDataNetwork(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
network:
  version: 2
  ethernets:
    eth0:
      dhcp4: true
`
	networkConfig := `version: 2
ethernets:
  eth0:
    addresses:
      - 192.0.2.10/24
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatalf("WriteFile(network-config): %v", err)
	}

	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Mode != "static" {
		t.Fatalf("result.Mode = %q, want static", result.Mode)
	}
}

func TestParseSeedNetworkRejectsMalformedWrappedConfig(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "network-config"), []byte("network: invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := parseSeedNetwork(root); err == nil || !strings.Contains(err.Error(), "network-config") {
		t.Fatalf("parseSeedNetwork() error = %v, want malformed wrapper error", err)
	}
}

func TestNetworkConfigV1StaticApplied(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	networkConfig := `version: 1
config:
  - type: nameserver
    address:
      - 9.9.9.9
  - type: physical
    name: eth0
    subnets:
      - type: static
        address: 10.99.254.88
        netmask: 255.255.255.0
        gateway: 10.99.254.1
        dns_nameservers:
          - 10.99.254.120
          - 9.9.9.9
`
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatalf("WriteFile(network-config): %v", err)
	}

	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Mode != "static" {
		t.Fatalf("result.Mode = %q, want static", result.Mode)
	}
	leaseRaw, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatalf("ReadFile(static lease): %v", err)
	}
	leaseText := string(leaseRaw)
	if !strings.Contains(leaseText, `"IP": "10.99.254.88"`) {
		t.Fatalf("lease missing IP: %s", leaseText)
	}
	if !strings.Contains(leaseText, `"Netmask": "255.255.255.0"`) {
		t.Fatalf("lease missing netmask: %s", leaseText)
	}
	if !strings.Contains(leaseText, `"Router": "10.99.254.1"`) {
		t.Fatalf("lease missing router: %s", leaseText)
	}
	if !strings.Contains(leaseText, `"DNS": [`) ||
		!strings.Contains(leaseText, `"10.99.254.120"`) ||
		!strings.Contains(leaseText, `"9.9.9.9"`) {
		t.Fatalf("lease missing DNS values: %s", leaseText)
	}
}

func TestNetworkConfigV1StaticWithMACAndNameserverEntry(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	networkConfig := `version: 1
config:
  - type: physical
    name: eth0
    mac_address: 'bc:24:11:43:4d:ef'
    subnets:
      - type: static
        address: '10.99.254.88'
        netmask: '255.255.255.0'
        gateway: '10.99.254.1'
  - type: nameserver
    address:
      - '1.1.1.1'
      - '8.8.8.8'
`
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatalf("WriteFile(network-config): %v", err)
	}

	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Mode != "static" {
		t.Fatalf("result.Mode = %q, want static", result.Mode)
	}
	leaseRaw, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatalf("ReadFile(static lease): %v", err)
	}
	leaseText := string(leaseRaw)
	if !strings.Contains(leaseText, `"IP": "10.99.254.88"`) {
		t.Fatalf("lease missing IP: %s", leaseText)
	}
	if !strings.Contains(leaseText, `"Netmask": "255.255.255.0"`) {
		t.Fatalf("lease missing netmask: %s", leaseText)
	}
	if !strings.Contains(leaseText, `"Router": "10.99.254.1"`) {
		t.Fatalf("lease missing router: %s", leaseText)
	}
	if !strings.Contains(leaseText, `"1.1.1.1"`) || !strings.Contains(leaseText, `"8.8.8.8"`) {
		t.Fatalf("lease missing nameservers: %s", leaseText)
	}
}

func TestNetworkConfigV1StaticCIDRAddressWithoutNetmask(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	networkConfig := `version: 1
config:
  - type: physical
    name: eth0
    subnets:
      - type: static
        address: '10.99.254.88/24'
        gateway: '10.99.254.1'
`
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatalf("WriteFile(network-config): %v", err)
	}

	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Mode != "static" {
		t.Fatalf("result.Mode = %q, want static", result.Mode)
	}
	leaseRaw, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatalf("ReadFile(static lease): %v", err)
	}
	leaseText := string(leaseRaw)
	if !strings.Contains(leaseText, `"IP": "10.99.254.88"`) {
		t.Fatalf("lease missing IP: %s", leaseText)
	}
	if !strings.Contains(leaseText, `"Netmask": "255.255.255.0"`) {
		t.Fatalf("lease missing netmask from CIDR: %s", leaseText)
	}
}

func TestNetworkConfigV1StaticPrefixNetmask(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	networkConfig := `version: 1
config:
  - type: physical
    name: eth0
    subnets:
      - type: static
        address: '10.99.254.88'
        netmask: '24'
`
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatalf("WriteFile(network-config): %v", err)
	}

	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Mode != "static" {
		t.Fatalf("result.Mode = %q, want static", result.Mode)
	}
	leaseRaw, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatalf("ReadFile(static lease): %v", err)
	}
	leaseText := string(leaseRaw)
	if !strings.Contains(leaseText, `"Netmask": "255.255.255.0"`) {
		t.Fatalf("lease missing netmask from prefix: %s", leaseText)
	}
}

func TestNetworkConfigV1StaticCIDRAndMismatchedNetmaskRejected(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	networkConfig := `version: 1
config:
  - type: physical
    name: eth0
    subnets:
      - type: static
        address: '10.99.254.88/24'
        netmask: '255.255.0.0'
`
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatalf("WriteFile(network-config): %v", err)
	}

	_, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         filepath.Join(root, "perm", "network", "mode"),
		StaticLeasePath:  filepath.Join(root, "perm", "network", "static-dhcp-lease.json"),
	})
	if err == nil {
		t.Fatalf("Apply() error = nil, want mismatched netmask error")
	}
	if !strings.Contains(err.Error(), "does not match address prefix") {
		t.Fatalf("Apply() error = %v, want mismatch error", err)
	}
}

func TestNetworkConfigV1DHCPApplied(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	networkConfig := `version: 1
config:
  - type: physical
    name: eth0
    subnets:
      - type: dhcp
`
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatalf("WriteFile(network-config): %v", err)
	}

	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Mode != "dhcp" {
		t.Fatalf("result.Mode = %q, want dhcp", result.Mode)
	}
	if _, err := os.Stat(leasePath); !os.IsNotExist(err) {
		t.Fatalf("expected no static lease file for dhcp mode, err=%v", err)
	}
}

func TestNetworkConfigV1DHCPWithMACAndNameserverEntry(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	networkConfig := `version: 1
config:
  - type: physical
    name: eth0
    mac_address: 'bc:24:11:43:4d:ef'
    subnets:
      - type: dhcp4
  - type: nameserver
    address:
      - '1.1.1.1'
      - '8.8.8.8'
`
	if err := os.WriteFile(filepath.Join(seed, "network-config"), []byte(networkConfig), 0o600); err != nil {
		t.Fatalf("WriteFile(network-config): %v", err)
	}

	modePath := filepath.Join(root, "perm", "network", "mode")
	leasePath := filepath.Join(root, "perm", "network", "static-dhcp-lease.json")
	result, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  leasePath,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Mode != "dhcp" {
		t.Fatalf("result.Mode = %q, want dhcp", result.Mode)
	}
	if _, err := os.Stat(leasePath); !os.IsNotExist(err) {
		t.Fatalf("expected no static lease file for dhcp mode, err=%v", err)
	}
}

func TestApplyRejectsUnsupportedPersistedMode(t *testing.T) {
	root := t.TempDir()
	modePath := filepath.Join(root, "perm", "network", "mode")
	if err := os.MkdirAll(filepath.Dir(modePath), 0o755); err != nil {
		t.Fatalf("MkdirAll(mode dir): %v", err)
	}
	if err := os.WriteFile(modePath, []byte("manual\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(mode): %v", err)
	}

	_, err := Apply(Options{
		SeedDir:          filepath.Join(root, "missing-seed"),
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         modePath,
		StaticLeasePath:  filepath.Join(root, "perm", "network", "static-dhcp-lease.json"),
	})
	if err == nil {
		t.Fatalf("Apply() error = nil, want unsupported mode error")
	}
	if !strings.Contains(err.Error(), `unsupported mode "manual"`) {
		t.Fatalf("Apply() error = %v, want unsupported mode message", err)
	}
}

func TestApplyRejectsIPv6GatewayInStaticConfig(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
network:
  version: 2
  ethernets:
    eth0:
      addresses:
        - 10.99.1.10/24
      gateway4: 2001:db8::1
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	_, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         filepath.Join(root, "perm", "network", "mode"),
		StaticLeasePath:  filepath.Join(root, "perm", "network", "static-dhcp-lease.json"),
	})
	if err == nil {
		t.Fatalf("Apply() error = nil, want IPv6 gateway rejection")
	}
	if !strings.Contains(err.Error(), "gateway4") || !strings.Contains(err.Error(), "must be an IPv4 address") {
		t.Fatalf("Apply() error = %v, want IPv4 gateway validation message", err)
	}
}

func TestApplyRejectsIPv6NameserverInStaticConfig(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatalf("MkdirAll(seed): %v", err)
	}
	userData := `#cloud-config
network:
  version: 2
  ethernets:
    eth0:
      addresses:
        - 10.99.1.10/24
      nameservers:
        addresses:
          - 2001:db8::53
`
	if err := os.WriteFile(filepath.Join(seed, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	_, err := Apply(Options{
		SeedDir:          seed,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		ModePath:         filepath.Join(root, "perm", "network", "mode"),
		StaticLeasePath:  filepath.Join(root, "perm", "network", "static-dhcp-lease.json"),
	})
	if err == nil {
		t.Fatalf("Apply() error = nil, want IPv6 nameserver rejection")
	}
	if !strings.Contains(err.Error(), "nameserver") || !strings.Contains(err.Error(), "must be an IPv4 address") {
		t.Fatalf("Apply() error = %v, want IPv4 nameserver validation message", err)
	}
}

func TestCIDATADeviceCandidatesDefault(t *testing.T) {
	got := cidataDeviceCandidates(defaultCIDATADevice)
	required := []string{
		defaultCIDATADevice,
		defaultCIDATADeviceAlt,
		defaultCDROMDevice,
		defaultCDROMDeviceAlt,
	}
	for _, want := range required {
		found := false
		for _, candidate := range got {
			if candidate == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing candidate %q in %v", want, got)
		}
	}
}

func TestCIDATADeviceCandidatesCustomPath(t *testing.T) {
	custom := "/dev/vdb"
	got := cidataDeviceCandidates(custom)
	if len(got) != 1 || got[0] != custom {
		t.Fatalf("candidates = %v, want [%s]", got, custom)
	}
}

func TestDiscoverSeedIgnoresUnmountableDevice(t *testing.T) {
	root := t.TempDir()
	fakeDevice := filepath.Join(root, "fake-cidata-device")
	if err := os.WriteFile(fakeDevice, []byte("not a block device"), 0o600); err != nil {
		t.Fatalf("WriteFile(fakeDevice): %v", err)
	}

	seed, err := DiscoverSeed(Options{
		SeedDir:          filepath.Join(root, "missing-seed"),
		CIDATADevicePath: fakeDevice,
	})
	if err != nil {
		t.Fatalf("DiscoverSeed() error = %v, want nil", err)
	}
	if seed != nil {
		t.Fatalf("DiscoverSeed() = %#v, want nil when device is not mountable", seed)
	}
}
