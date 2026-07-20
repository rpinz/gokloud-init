package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/rpinz/gokloud-init/internal/cloudinit"
	"github.com/rpinz/gokloud-init/internal/netbootstrap"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	var (
		iface              = flag.String("interface", "eth0", "network interface name for DHCP/static setup")
		modePath           = flag.String("mode_path", "/perm/network/mode", "path to persisted network mode file")
		staticConfigPath   = flag.String("static_network_config", "/perm/network/static-dhcp-lease.json", "path to static lease JSON file")
		seedDir            = flag.String("seed_dir", "/perm/cloud-init", "cloud-init seed directory")
		cidataDir          = flag.String("cidata_dir", "", "optional mounted CIDATA directory")
		cidataDevice       = flag.String("cidata_device", "/dev/disk/by-label/CIDATA", "CIDATA device path for mount fallback")
		cloudStateDir      = flag.String("cloud_state_dir", cloudinit.DefaultStateDir, "path to persisted cloud-init module state")
		dhcpBinary         = flag.String("dhcp_bin", "dhcp", "dhcp executable name/path")
		extraRoutePriority = flag.Int("extra_route_priority", 0, "extra route priority passed through to dhcp")
	)
	flag.Parse()

	cloudResult, err := cloudinit.Apply(cloudinit.Options{
		SeedDir:          *seedDir,
		CIDATADir:        *cidataDir,
		CIDATADevicePath: *cidataDevice,
		StateDir:         *cloudStateDir,
	})
	if err != nil {
		log.Fatalf("gokloud-init cloud-config apply failed: %v", err)
	}
	if cloudResult.Source != "" && len(cloudResult.ModulesApplied) > 0 {
		log.Printf("gokloud-init cloud-config source=%q modules=%v", cloudResult.Source, cloudResult.ModulesApplied)
	}

	result, err := netbootstrap.Apply(netbootstrap.Options{
		SeedDir:          *seedDir,
		CIDATADir:        *cidataDir,
		CIDATADevicePath: *cidataDevice,
		ModePath:         *modePath,
		StaticLeasePath:  *staticConfigPath,
	})
	if err != nil {
		log.Fatalf("gokloud-init bootstrap failed: %v", err)
	}

	args := []string{fmt.Sprintf("-interface=%s", *iface)}
	if *extraRoutePriority != 0 {
		args = append(args, fmt.Sprintf("-extra_route_priority=%d", *extraRoutePriority))
	}

	switch result.Mode {
	case "dhcp":
	case "static":
		if err := ensureFileHasContent(*staticConfigPath); err != nil {
			log.Fatalf("static mode requires valid static lease at %s: %v", *staticConfigPath, err)
		}
		args = append(args, fmt.Sprintf("-static_network_config=%s", *staticConfigPath))
	default:
		log.Fatalf("unsupported resolved network mode %q", result.Mode)
	}

	if result.Source != "" {
		log.Printf("gokloud-init source=%q mode=%q applied=%t", result.Source, result.Mode, result.Applied)
	} else {
		log.Printf("gokloud-init mode=%q applied=%t", result.Mode, result.Applied)
	}

	path, err := exec.LookPath(*dhcpBinary)
	if err != nil {
		log.Fatalf("resolve dhcp binary %q: %v", *dhcpBinary, err)
	}
	if err := syscall.Exec(path, append([]string{path}, args...), os.Environ()); err != nil {
		log.Fatalf("exec %s: %v", path, err)
	}
}

func ensureFileHasContent(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return errors.New("file is empty")
	}
	return nil
}
