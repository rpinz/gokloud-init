package main

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestBuildDHCPExecArgs(t *testing.T) {
	t.Run("dhcp mode", func(t *testing.T) {
		args, mode, err := buildDHCPExecArgs("eth0", 0, "dhcp", "")
		if err != nil {
			t.Fatalf("buildDHCPExecArgs() error = %v", err)
		}
		if mode != "dhcp" {
			t.Fatalf("mode = %q, want dhcp", mode)
		}
		want := []string{"-interface=eth0"}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args = %v, want %v", args, want)
		}
	})

	t.Run("dhcp mode with extra route priority", func(t *testing.T) {
		args, mode, err := buildDHCPExecArgs("uplink0", 23, "dhcp", "")
		if err != nil {
			t.Fatalf("buildDHCPExecArgs() error = %v", err)
		}
		if mode != "dhcp" {
			t.Fatalf("mode = %q, want dhcp", mode)
		}
		want := []string{"-interface=uplink0", "-extra_route_priority=23"}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args = %v, want %v", args, want)
		}
	})

	t.Run("static mode", func(t *testing.T) {
		root := t.TempDir()
		staticConfigPath := filepath.Join(root, "static-dhcp-lease.json")
		if err := os.WriteFile(staticConfigPath, []byte("{\"IP\":\"10.0.0.2\",\"Netmask\":\"255.255.255.0\"}\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(static config): %v", err)
		}
		args, mode, err := buildDHCPExecArgs("eth0", 0, "static", staticConfigPath)
		if err != nil {
			t.Fatalf("buildDHCPExecArgs() error = %v", err)
		}
		if mode != "static" {
			t.Fatalf("mode = %q, want static", mode)
		}
		if len(args) != 2 {
			t.Fatalf("args len = %d, want 2", len(args))
		}
		if args[0] != "-interface=eth0" {
			t.Fatalf("args[0] = %q, want -interface=eth0", args[0])
		}
		const prefix = "-static_network_config="
		if !strings.HasPrefix(args[1], prefix) {
			t.Fatalf("args[1] = %q, want static config prefix", args[1])
		}
		raw := strings.TrimPrefix(args[1], prefix)
		var lease struct {
			IP      net.IP
			Netmask net.IPMask
		}
		if err := json.Unmarshal([]byte(raw), &lease); err != nil {
			t.Fatalf("static config arg is not dhcp-compatible json: %v", err)
		}
		if got, want := lease.IP.String(), "10.0.0.2"; got != want {
			t.Fatalf("lease.IP = %q, want %q", got, want)
		}
		if got, want := net.IP(lease.Netmask).String(), "255.255.255.0"; got != want {
			t.Fatalf("lease.Netmask = %q, want %q", got, want)
		}
	})

	t.Run("static mode rejects malformed json lease file", func(t *testing.T) {
		root := t.TempDir()
		staticConfigPath := filepath.Join(root, "static-dhcp-lease.json")
		if err := os.WriteFile(staticConfigPath, []byte("{not-json}\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(static config): %v", err)
		}
		_, _, err := buildDHCPExecArgs("eth0", 0, "static", staticConfigPath)
		if err == nil {
			t.Fatalf("buildDHCPExecArgs() error = nil, want malformed json error")
		}
		if !strings.Contains(err.Error(), "invalid json") {
			t.Fatalf("buildDHCPExecArgs() error = %v, want invalid json error", err)
		}
	})

	t.Run("static mode rejects lease with missing ip fields", func(t *testing.T) {
		root := t.TempDir()
		staticConfigPath := filepath.Join(root, "static-dhcp-lease.json")
		if err := os.WriteFile(staticConfigPath, []byte("{\"Netmask\":\"255.255.255.0\"}\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(static config): %v", err)
		}
		_, _, err := buildDHCPExecArgs("eth0", 0, "static", staticConfigPath)
		if err == nil {
			t.Fatalf("buildDHCPExecArgs() error = nil, want IP validation error")
		}
		if !strings.Contains(err.Error(), "IP must be an IPv4 address") {
			t.Fatalf("buildDHCPExecArgs() error = %v, want IP validation error", err)
		}
	})

	t.Run("static mode rejects empty lease file", func(t *testing.T) {
		root := t.TempDir()
		staticConfigPath := filepath.Join(root, "static-dhcp-lease.json")
		if err := os.WriteFile(staticConfigPath, []byte("   \n"), 0o600); err != nil {
			t.Fatalf("WriteFile(static config): %v", err)
		}
		_, _, err := buildDHCPExecArgs("eth0", 0, "static", staticConfigPath)
		if err == nil {
			t.Fatalf("buildDHCPExecArgs() error = nil, want static config validation error")
		}
		if !strings.Contains(err.Error(), "static mode requires valid static lease") {
			t.Fatalf("buildDHCPExecArgs() error = %v, want static lease error", err)
		}
	})

	t.Run("static mode rejects missing lease file", func(t *testing.T) {
		root := t.TempDir()
		staticConfigPath := filepath.Join(root, "missing-static-dhcp-lease.json")
		_, _, err := buildDHCPExecArgs("eth0", 0, "static", staticConfigPath)
		if err == nil {
			t.Fatalf("buildDHCPExecArgs() error = nil, want missing static config error")
		}
		if !strings.Contains(err.Error(), "static mode requires valid static lease") {
			t.Fatalf("buildDHCPExecArgs() error = %v, want static lease error", err)
		}
		if !strings.Contains(err.Error(), "no such file") {
			t.Fatalf("buildDHCPExecArgs() error = %v, want file-not-found details", err)
		}
	})

	t.Run("static mode rejects non-contiguous netmask", func(t *testing.T) {
		root := t.TempDir()
		staticConfigPath := filepath.Join(root, "static-dhcp-lease.json")
		if err := os.WriteFile(staticConfigPath, []byte("{\"IP\":\"10.0.0.2\",\"Netmask\":\"255.0.255.0\"}\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(static config): %v", err)
		}
		_, _, err := buildDHCPExecArgs("eth0", 0, "static", staticConfigPath)
		if err == nil {
			t.Fatalf("buildDHCPExecArgs() error = nil, want non-contiguous netmask error")
		}
		if !strings.Contains(err.Error(), "contiguous IPv4 mask") {
			t.Fatalf("buildDHCPExecArgs() error = %v, want contiguous netmask error", err)
		}
	})

	t.Run("rejects unsupported mode", func(t *testing.T) {
		_, _, err := buildDHCPExecArgs("eth0", 0, "unknown", "")
		if err == nil {
			t.Fatalf("buildDHCPExecArgs() error = nil, want unsupported mode error")
		}
		if !strings.Contains(err.Error(), `unsupported resolved network mode "unknown"`) {
			t.Fatalf("buildDHCPExecArgs() error = %v, want unsupported mode error", err)
		}
	})
}

func TestRequestedInterface(t *testing.T) {
	if got := requestedInterface("", "eth1"); got != "eth1" {
		t.Fatalf("requestedInterface(\"\") = %q, want configured eth1", got)
	}
	if got := requestedInterface("eth0", "eth1"); got != "eth0" {
		t.Fatalf("requestedInterface(cli eth0) = %q, want explicit CLI value", got)
	}
}

func TestResolveInterfaceName(t *testing.T) {
	t.Run("uses requested interface when present", func(t *testing.T) {
		ifaces := []net.Interface{
			{Name: "lo", Flags: net.FlagLoopback},
			{Name: "eth0", Flags: net.FlagUp, HardwareAddr: net.HardwareAddr{0x00, 0x11, 0x22, 0x33, 0x44, 0x55}},
		}
		got, fallback, err := resolveInterfaceName("eth0", func() ([]net.Interface, error) {
			return ifaces, nil
		})
		if err != nil {
			t.Fatalf("resolveInterfaceName() error = %v", err)
		}
		if fallback {
			t.Fatalf("fallback = true, want false")
		}
		if got != "eth0" {
			t.Fatalf("interface = %q, want eth0", got)
		}
	})

	t.Run("falls back to first non-loopback with hardware address", func(t *testing.T) {
		ifaces := []net.Interface{
			{Name: "lo", Flags: net.FlagLoopback},
			{Name: "ens18", HardwareAddr: net.HardwareAddr{0xde, 0xad, 0xbe, 0xef, 0x00, 0x01}},
			{Name: "tap0", HardwareAddr: net.HardwareAddr{0xde, 0xad, 0xbe, 0xef, 0x00, 0x02}},
		}
		got, fallback, err := resolveInterfaceName("eth0", func() ([]net.Interface, error) {
			return ifaces, nil
		})
		if err != nil {
			t.Fatalf("resolveInterfaceName() error = %v", err)
		}
		if !fallback {
			t.Fatalf("fallback = false, want true")
		}
		if got != "ens18" {
			t.Fatalf("interface = %q, want ens18", got)
		}
	})

	t.Run("uses eth0 default when requested is empty", func(t *testing.T) {
		ifaces := []net.Interface{
			{Name: "eth0", HardwareAddr: net.HardwareAddr{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc}},
		}
		got, fallback, err := resolveInterfaceName("", func() ([]net.Interface, error) {
			return ifaces, nil
		})
		if err != nil {
			t.Fatalf("resolveInterfaceName() error = %v", err)
		}
		if fallback {
			t.Fatalf("fallback = true, want false")
		}
		if got != "eth0" {
			t.Fatalf("interface = %q, want eth0", got)
		}
	})

	t.Run("errors when there is no non-loopback interface", func(t *testing.T) {
		ifaces := []net.Interface{
			{Name: "lo", Flags: net.FlagLoopback},
		}
		_, _, err := resolveInterfaceName("eth0", func() ([]net.Interface, error) {
			return ifaces, nil
		})
		if err == nil {
			t.Fatalf("resolveInterfaceName() error = nil, want error")
		}
		if !strings.Contains(err.Error(), "requested interface \"eth0\" not found") {
			t.Fatalf("resolveInterfaceName() error = %v, want requested-interface error", err)
		}
	})

	t.Run("errors when listing interfaces fails", func(t *testing.T) {
		_, _, err := resolveInterfaceName("eth0", func() ([]net.Interface, error) {
			return nil, errors.New("boom")
		})
		if err == nil {
			t.Fatalf("resolveInterfaceName() error = nil, want error")
		}
		if !strings.Contains(err.Error(), "list interfaces") {
			t.Fatalf("resolveInterfaceName() error = %v, want list-interfaces error", err)
		}
	})
}

func TestRunStaticApply(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /bin/sh")
	}

	t.Run("returns exit code for static success code", func(t *testing.T) {
		exitCode, err := runStaticApply("/bin/sh", []string{"-c", "exit 125"})
		if err != nil {
			t.Fatalf("runStaticApply() error = %v", err)
		}
		if exitCode != 125 {
			t.Fatalf("exitCode = %d, want 125", exitCode)
		}
	})

	t.Run("returns exit code for non-zero failure", func(t *testing.T) {
		exitCode, err := runStaticApply("/bin/sh", []string{"-c", "exit 3"})
		if err != nil {
			t.Fatalf("runStaticApply() error = %v", err)
		}
		if exitCode != 3 {
			t.Fatalf("exitCode = %d, want 3", exitCode)
		}
	})

	t.Run("returns launch error for missing binary", func(t *testing.T) {
		_, err := runStaticApply("/path/does-not-exist", []string{"-c", "exit 0"})
		if err == nil {
			t.Fatalf("runStaticApply() error = nil, want launch error")
		}
	})
}
