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
