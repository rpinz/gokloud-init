package main

import (
	"os"
	"path/filepath"
	"reflect"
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
		if err := os.WriteFile(staticConfigPath, []byte("{\"IP\":\"10.0.0.2\"}\n"), 0o600); err != nil {
			t.Fatalf("WriteFile(static config): %v", err)
		}
		args, mode, err := buildDHCPExecArgs("eth0", 0, "static", staticConfigPath)
		if err != nil {
			t.Fatalf("buildDHCPExecArgs() error = %v", err)
		}
		if mode != "static" {
			t.Fatalf("mode = %q, want static", mode)
		}
		want := []string{"-interface=eth0", "-static_network_config=" + staticConfigPath}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args = %v, want %v", args, want)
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
