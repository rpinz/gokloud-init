package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/rpinz/gokloud-init/internal/cloudinit"
	"github.com/rpinz/gokloud-init/internal/netbootstrap"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	var (
		iface                = flag.String("interface", "", "network interface name (default: cloud-init configuration, otherwise eth0)")
		modePath             = flag.String("mode_path", "/perm/network/mode", "path to persisted network mode file")
		staticConfigPath     = flag.String("static_network_config", "/perm/network/static-dhcp-lease.json", "path to static lease JSON file")
		seedDir              = flag.String("seed_dir", "/perm/cloud-init", "cloud-init seed directory")
		cidataDir            = flag.String("cidata_dir", "", "optional mounted CIDATA directory")
		cidataDevice         = flag.String("cidata_device", "/dev/disk/by-label/CIDATA", "CIDATA device path for mount fallback")
		cloudStateDir        = flag.String("cloud_state_dir", cloudinit.DefaultStateDir, "path to persisted cloud-init module state")
		seedNetAuthoritative = flag.Bool("seed_network_authoritative", false, "when true, seed network config overwrites existing /perm network mode/lease")
		dhcpBinary           = flag.String("dhcp_bin", "dhcp", "dhcp executable name/path")
		extraRoutePriority   = flag.Int("extra_route_priority", 0, "extra route priority passed through to dhcp")
	)
	flag.Parse()

	cloudResult, err := cloudinit.Apply(cloudinit.Options{
		SeedDir:          *seedDir,
		CIDATADir:        *cidataDir,
		CIDATADevicePath: *cidataDevice,
		StateDir:         *cloudStateDir,
	})
	if err != nil {
		log.Printf("gokloud-init cloud-config apply failed (continuing with network bootstrap): %v", err)
	} else if cloudResult.Source != "" && len(cloudResult.ModulesApplied) > 0 {
		log.Printf("gokloud-init cloud-config source=%q modules=%v", cloudResult.Source, cloudResult.ModulesApplied)
	}

	result, err := netbootstrap.Apply(netbootstrap.Options{
		SeedDir:                  *seedDir,
		CIDATADir:                *cidataDir,
		CIDATADevicePath:         *cidataDevice,
		ModePath:                 *modePath,
		StaticLeasePath:          *staticConfigPath,
		SeedNetworkAuthoritative: *seedNetAuthoritative,
	})
	if err != nil {
		log.Printf("gokloud-init bootstrap failed (%v), falling back to dhcp", err)
		result = netbootstrap.Result{Mode: "dhcp"}
	}

	requestedIface := requestedInterface(*iface, result.Interface)
	resolvedIface, usedFallback, err := resolveInterfaceName(requestedIface, net.Interfaces)
	if err != nil {
		log.Fatalf("resolve network interface: %v", err)
	}
	if usedFallback {
		log.Printf("gokloud-init interface %q not found, falling back to %q", requestedIface, resolvedIface)
	}

	args, effectiveMode, err := buildDHCPExecArgs(resolvedIface, *extraRoutePriority, result.Mode, *staticConfigPath)
	if err != nil && result.Mode == "static" {
		log.Printf("gokloud-init static mode unusable (%v), falling back to dhcp", err)
		args, effectiveMode, err = buildDHCPExecArgs(resolvedIface, *extraRoutePriority, "dhcp", *staticConfigPath)
	}
	if err != nil {
		log.Fatalf("build dhcp args: %v", err)
	}

	if result.Source != "" {
		log.Printf("gokloud-init source=%q mode=%q applied=%t", result.Source, effectiveMode, result.Applied)
	} else {
		log.Printf("gokloud-init mode=%q applied=%t", effectiveMode, result.Applied)
	}

	path, err := exec.LookPath(*dhcpBinary)
	if err != nil {
		log.Fatalf("resolve dhcp binary %q: %v", *dhcpBinary, err)
	}

	if effectiveMode == "static" {
		exitCode, err := runStaticApply(path, args)
		if err != nil {
			log.Printf("gokloud-init static apply launch failed (%v), falling back to dhcp", err)
		} else if exitCode == 125 {
			log.Printf("gokloud-init static apply succeeded")
			os.Exit(125)
		} else {
			log.Printf("gokloud-init static apply exited with code %d, falling back to dhcp", exitCode)
		}
		args, effectiveMode, err = buildDHCPExecArgs(resolvedIface, *extraRoutePriority, "dhcp", *staticConfigPath)
		if err != nil {
			log.Fatalf("build dhcp fallback args: %v", err)
		}
		log.Printf("gokloud-init mode=%q applied=%t", effectiveMode, result.Applied)
	}

	if err := syscall.Exec(path, append([]string{path}, args...), os.Environ()); err != nil {
		log.Fatalf("exec %s: %v", path, err)
	}
}

func runStaticApply(path string, args []string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	err := cmd.Run()
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return -1, err
}

type persistedStaticLease struct {
	IP      string   `json:"IP"`
	Netmask string   `json:"Netmask"`
	Router  string   `json:"Router,omitempty"`
	DNS     []string `json:"DNS,omitempty"`
}

type dhcpStaticLease struct {
	IP      net.IP
	Netmask net.IPMask
	Router  net.IP   `json:",omitempty"`
	DNS     []net.IP `json:",omitempty"`
}

func buildStaticConfigArg(path string) (string, error) {
	lease, err := loadPersistedStaticLease(path)
	if err != nil {
		return "", err
	}
	mask, err := parseIPv4Netmask(lease.Netmask)
	if err != nil {
		return "", err
	}
	dhcpLease := dhcpStaticLease{
		IP:      net.ParseIP(lease.IP).To4(),
		Netmask: mask,
	}
	if strings.TrimSpace(lease.Router) != "" {
		dhcpLease.Router = net.ParseIP(lease.Router).To4()
	}
	for _, dns := range lease.DNS {
		dhcpLease.DNS = append(dhcpLease.DNS, net.ParseIP(dns).To4())
	}
	raw, err := json.Marshal(dhcpLease)
	if err != nil {
		return "", fmt.Errorf("marshal static lease for dhcp: %w", err)
	}
	return string(raw), nil
}

func loadPersistedStaticLease(path string) (persistedStaticLease, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return persistedStaticLease{}, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return persistedStaticLease{}, errors.New("file is empty")
	}
	var lease persistedStaticLease
	if err := json.Unmarshal(raw, &lease); err != nil {
		return persistedStaticLease{}, fmt.Errorf("invalid json: %w", err)
	}
	var parseErr error
	lease.IP, parseErr = parseIPv4Address(lease.IP, "IP")
	if parseErr != nil {
		return persistedStaticLease{}, parseErr
	}
	if _, parseErr = parseIPv4Netmask(lease.Netmask); parseErr != nil {
		return persistedStaticLease{}, parseErr
	}
	if strings.TrimSpace(lease.Router) != "" {
		lease.Router, parseErr = parseIPv4Address(lease.Router, "Router")
		if parseErr != nil {
			return persistedStaticLease{}, parseErr
		}
	}
	normalizedDNS := make([]string, 0, len(lease.DNS))
	for _, dns := range lease.DNS {
		ip, err := parseIPv4Address(dns, "DNS")
		if err != nil {
			return persistedStaticLease{}, err
		}
		normalizedDNS = append(normalizedDNS, ip)
	}
	lease.DNS = normalizedDNS
	return lease, nil
}

func parseIPv4Address(raw, field string) (string, error) {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("%s must be an IPv4 address", field)
	}
	return ip.String(), nil
}

func parseIPv4Netmask(raw string) (net.IPMask, error) {
	maskText, err := parseIPv4Address(raw, "Netmask")
	if err != nil {
		return nil, err
	}
	mask := net.IPMask(net.ParseIP(maskText).To4())
	ones, bits := mask.Size()
	if bits != 32 {
		return nil, errors.New("Netmask must be a contiguous IPv4 mask")
	}
	expected := net.CIDRMask(ones, 32)
	if !bytes.Equal(mask, expected) {
		return nil, errors.New("Netmask must be a contiguous IPv4 mask")
	}
	return mask, nil
}

func resolveInterfaceName(requested string, listInterfaces func() ([]net.Interface, error)) (string, bool, error) {
	name := strings.TrimSpace(requested)
	if name == "" {
		name = "eth0"
	}
	ifaces, err := listInterfaces()
	if err != nil {
		return "", false, fmt.Errorf("list interfaces: %w", err)
	}
	if interfaceExists(ifaces, name) {
		return name, false, nil
	}
	fallback, err := pickFallbackInterface(ifaces)
	if err != nil {
		return "", false, fmt.Errorf("requested interface %q not found: %w", name, err)
	}
	return fallback, true, nil
}

func interfaceExists(ifaces []net.Interface, name string) bool {
	for _, iface := range ifaces {
		if strings.TrimSpace(iface.Name) == name {
			return true
		}
	}
	return false
}

func pickFallbackInterface(ifaces []net.Interface) (string, error) {
	for _, iface := range ifaces {
		name := strings.TrimSpace(iface.Name)
		if name == "" || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if len(iface.HardwareAddr) > 0 {
			return name, nil
		}
	}
	for _, iface := range ifaces {
		name := strings.TrimSpace(iface.Name)
		if name == "" || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		return name, nil
	}
	return "", errors.New("no non-loopback network interfaces found")
}

func buildDHCPExecArgs(iface string, extraRoutePriority int, mode, staticConfigPath string) ([]string, string, error) {
	args := []string{fmt.Sprintf("-interface=%s", iface)}
	if extraRoutePriority != 0 {
		args = append(args, fmt.Sprintf("-extra_route_priority=%d", extraRoutePriority))
	}
	switch mode {
	case "dhcp":
		return args, mode, nil
	case "static":
		staticConfig, err := buildStaticConfigArg(staticConfigPath)
		if err != nil {
			return nil, "", fmt.Errorf("static mode requires valid static lease at %s: %w", staticConfigPath, err)
		}
		args = append(args, fmt.Sprintf("-static_network_config=%s", staticConfig))
		return args, mode, nil
	default:
		return nil, "", fmt.Errorf("unsupported resolved network mode %q", mode)
	}
}

func requestedInterface(cliInterface, configuredInterface string) string {
	if cliInterface = strings.TrimSpace(cliInterface); cliInterface != "" {
		return cliInterface
	}
	return strings.TrimSpace(configuredInterface)
}
