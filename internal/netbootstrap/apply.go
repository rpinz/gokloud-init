package netbootstrap

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"
)

const (
	defaultSeedDir         = "/perm/cloud-init"
	defaultCIDATADevice    = "/dev/disk/by-label/CIDATA"
	defaultCIDATADeviceAlt = "/dev/disk/by-label/cidata"
	defaultCDROMDevice     = "/dev/sr0"
	defaultCDROMDeviceAlt  = "/dev/cdrom"
	defaultModePath        = "/perm/network/mode"
	defaultStaticLeasePath = "/perm/network/static-dhcp-lease.json"
)

var defaultMountedCIDATADirs = []string{
	"/media/CIDATA",
	"/media/cidata",
	"/mnt/CIDATA",
	"/mnt/cidata",
	"/run/media/CIDATA",
	"/run/media/cidata",
	"/run/cidata",
}

var errMountCIDATADevice = errors.New("mount CIDATA device")

type Options struct {
	SeedDir                  string
	CIDATADir                string
	CIDATADevicePath         string
	ModePath                 string
	StaticLeasePath          string
	SeedNetworkAuthoritative bool
}

type Result struct {
	Source    string
	Mode      string
	Interface string
	Applied   bool
}

type Seed struct {
	Source  string
	Dir     string
	cleanup func() error
}

type discoveredSeed struct {
	source  string
	dir     string
	cleanup func() error
}

type cloudConfigDoc struct {
	Network networkConfig `yaml:"network"`
}

type networkWrapper struct {
	Network networkConfig `yaml:"network"`
}

type networkConfig struct {
	Version   int                   `yaml:"version"`
	Ethernets map[string]ethernetV2 `yaml:"ethernets"`
	Config    []networkV1Entry      `yaml:"config"`
}

type ethernetV2 struct {
	DHCP4       *bool           `yaml:"dhcp4"`
	Addresses   []string        `yaml:"addresses"`
	Gateway4    string          `yaml:"gateway4"`
	Nameservers nameserverBlock `yaml:"nameservers"`
}

type nameserverBlock struct {
	Addresses []string `yaml:"addresses"`
}

type networkV1Entry struct {
	Type           string            `yaml:"type"`
	Name           string            `yaml:"name"`
	Address        []string          `yaml:"address"`
	DNSNameservers []string          `yaml:"dns_nameservers"`
	Subnets        []networkV1Subnet `yaml:"subnets"`
}

type networkV1Subnet struct {
	Type           string   `yaml:"type"`
	Address        string   `yaml:"address"`
	Netmask        string   `yaml:"netmask"`
	Gateway        string   `yaml:"gateway"`
	DNSNameservers []string `yaml:"dns_nameservers"`
}

type networkSettings struct {
	Mode      string
	Interface string
	Lease     staticLease
}

type staticLease struct {
	IP      string   `json:"IP"`
	Netmask string   `json:"Netmask"`
	Router  string   `json:"Router,omitempty"`
	DNS     []string `json:"DNS,omitempty"`
}

func Apply(opts Options) (Result, error) {
	opts = withDefaults(opts)
	currentMode, err := readMode(opts.ModePath)
	if err != nil {
		return Result{}, fmt.Errorf("read mode %s: %w", opts.ModePath, err)
	}

	seed, err := DiscoverSeed(opts)
	if err != nil {
		return Result{}, err
	}
	if seed != nil {
		defer func() {
			_ = seed.Close()
		}()
	}

	result := Result{
		Mode:    "dhcp",
		Applied: false,
	}
	if currentMode != "" {
		result.Mode = currentMode
	}
	if seed != nil {
		result.Source = seed.Source
		settings, err := parseSeedNetwork(seed.Dir)
		if err != nil {
			return Result{}, err
		}
		if settings != nil {
			result.Interface = settings.Interface
			if currentMode == "" || opts.SeedNetworkAuthoritative {
				if settings.Mode == "static" {
					if err := writeStaticLease(opts.StaticLeasePath, settings.Lease); err != nil {
						return Result{}, err
					}
				} else if err := removeFileIfExists(opts.StaticLeasePath); err != nil {
					return Result{}, err
				}
				if err := writeMode(opts.ModePath, settings.Mode); err != nil {
					return Result{}, err
				}
				result.Mode = settings.Mode
				result.Applied = true
			}
			return result, nil
		}
	}

	if currentMode != "" {
		return result, nil
	}
	if err := writeMode(opts.ModePath, result.Mode); err != nil {
		return Result{}, err
	}
	result.Applied = true
	return result, nil
}

func DiscoverSeed(opts Options) (*Seed, error) {
	opts = withDefaults(opts)
	discovered, err := discoverSeed(opts)
	if err != nil {
		return nil, err
	}
	if discovered == nil {
		return nil, nil
	}
	return &Seed{
		Source:  discovered.source,
		Dir:     discovered.dir,
		cleanup: discovered.cleanup,
	}, nil
}

func (s *Seed) Close() error {
	if s == nil || s.cleanup == nil {
		return nil
	}
	return s.cleanup()
}

func withDefaults(opts Options) Options {
	if strings.TrimSpace(opts.SeedDir) == "" {
		opts.SeedDir = defaultSeedDir
	}
	if strings.TrimSpace(opts.CIDATADevicePath) == "" {
		opts.CIDATADevicePath = defaultCIDATADevice
	}
	if strings.TrimSpace(opts.ModePath) == "" {
		opts.ModePath = defaultModePath
	}
	if strings.TrimSpace(opts.StaticLeasePath) == "" {
		opts.StaticLeasePath = defaultStaticLeasePath
	}
	return opts
}

func discoverSeed(opts Options) (*discoveredSeed, error) {
	if ok, err := hasSeedData(opts.SeedDir); err != nil {
		return nil, fmt.Errorf("check seed dir %s: %w", opts.SeedDir, err)
	} else if ok {
		return &discoveredSeed{source: "seed-dir:" + opts.SeedDir, dir: opts.SeedDir}, nil
	}

	if strings.TrimSpace(opts.CIDATADir) != "" {
		if ok, err := hasSeedData(opts.CIDATADir); err != nil {
			return nil, fmt.Errorf("check cidata dir %s: %w", opts.CIDATADir, err)
		} else if ok {
			return &discoveredSeed{source: "cidata-dir:" + opts.CIDATADir, dir: opts.CIDATADir}, nil
		}
	}

	for _, path := range defaultMountedCIDATADirs {
		if ok, err := hasSeedData(path); err == nil && ok {
			return &discoveredSeed{source: "cidata-mounted:" + path, dir: path}, nil
		}
	}

	deviceCandidates := cidataDeviceCandidates(opts.CIDATADevicePath)
	if len(deviceCandidates) == 0 {
		return nil, nil
	}

	for _, device := range deviceCandidates {
		if _, err := os.Stat(device); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("stat CIDATA device %s: %w", device, err)
		}
		seed, err := discoverSeedFromDevice(device)
		if err != nil {
			if errors.Is(err, errMountCIDATADevice) {
				continue
			}
			return nil, err
		}
		if seed != nil {
			return seed, nil
		}
	}
	return nil, nil
}

func discoverSeedFromDevice(device string) (*discoveredSeed, error) {
	mountDir, err := os.MkdirTemp("", "gokloud-init-cidata-*")
	if err != nil {
		return nil, fmt.Errorf("create CIDATA mount dir: %w", err)
	}
	mounted := false
	for _, fsType := range []string{"iso9660", "vfat"} {
		if err := syscall.Mount(device, mountDir, fsType, uintptr(syscall.MS_RDONLY), ""); err == nil {
			mounted = true
			break
		}
	}
	if !mounted {
		_ = os.RemoveAll(mountDir)
		return nil, fmt.Errorf("%w %s", errMountCIDATADevice, device)
	}

	cleanup := func() error {
		var errs []string
		if err := syscall.Unmount(mountDir, 0); err != nil {
			errs = append(errs, fmt.Sprintf("unmount %s: %v", mountDir, err))
		}
		if err := os.RemoveAll(mountDir); err != nil {
			errs = append(errs, fmt.Sprintf("remove %s: %v", mountDir, err))
		}
		if len(errs) == 0 {
			return nil
		}
		return errors.New(strings.Join(errs, "; "))
	}

	ok, err := hasSeedData(mountDir)
	if err != nil {
		_ = cleanup()
		return nil, fmt.Errorf("check mounted CIDATA seed data: %w", err)
	}
	if !ok {
		_ = cleanup()
		return nil, nil
	}
	return &discoveredSeed{
		source:  "cidata-device:" + device,
		dir:     mountDir,
		cleanup: cleanup,
	}, nil
}

func cidataDeviceCandidates(path string) []string {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	candidates := []string{path}
	if path == defaultCIDATADevice {
		candidates = append(candidates, defaultCIDATADeviceAlt)
		candidates = append(candidates, defaultCDROMDevice, defaultCDROMDeviceAlt)
		candidates = append(candidates, globDeviceCandidates("/dev/sr*")...)
		candidates = append(candidates, globDeviceCandidates("/dev/cdrom*")...)
	}
	return dedupeStrings(candidates)
}

func globDeviceCandidates(pattern string) []string {
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return nil
	}
	return matches
}

func dedupeStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func hasSeedData(dir string) (bool, error) {
	if strings.TrimSpace(dir) == "" {
		return false, nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !info.IsDir() {
		return false, nil
	}
	for _, name := range []string{"user-data", "network-config"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true, nil
		}
	}
	return false, nil
}

func parseSeedNetwork(seedDir string) (*networkSettings, error) {
	userDataPath := filepath.Join(seedDir, "user-data")
	networkConfigPath := filepath.Join(seedDir, "network-config")

	var fromUserData networkConfig
	var userDataErr error
	if b, err := os.ReadFile(userDataPath); err == nil {
		var doc cloudConfigDoc
		if parseErr := yaml.Unmarshal(b, &doc); parseErr != nil {
			userDataErr = fmt.Errorf("parse %s: %w", userDataPath, parseErr)
		} else {
			fromUserData = doc.Network
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		userDataErr = fmt.Errorf("read %s: %w", userDataPath, err)
	}

	var selected networkConfig
	if isNetworkConfigPresent(fromUserData) {
		selected = fromUserData
	}

	if b, err := os.ReadFile(networkConfigPath); err == nil {
		var topLevel map[string]yaml.Node
		if err := yaml.Unmarshal(b, &topLevel); err != nil {
			return nil, fmt.Errorf("parse %s: %w", networkConfigPath, err)
		}
		var direct networkConfig
		if _, wrapped := topLevel["network"]; wrapped {
			var wrapper networkWrapper
			if err := yaml.Unmarshal(b, &wrapper); err != nil {
				return nil, fmt.Errorf("parse %s: %w", networkConfigPath, err)
			}
			direct = wrapper.Network
		} else if err := yaml.Unmarshal(b, &direct); err != nil {
			return nil, fmt.Errorf("parse %s: %w", networkConfigPath, err)
		}
		if isNetworkConfigPresent(direct) {
			selected = direct
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", networkConfigPath, err)
	}

	if !isNetworkConfigPresent(selected) {
		if userDataErr != nil {
			return nil, userDataErr
		}
		return nil, nil
	}
	return buildNetworkSettings(selected)
}

func isNetworkConfigPresent(cfg networkConfig) bool {
	return cfg.Version != 0 || len(cfg.Ethernets) > 0 || len(cfg.Config) > 0
}

func buildNetworkSettings(cfg networkConfig) (*networkSettings, error) {
	switch cfg.Version {
	case 0, 2:
		return buildNetworkSettingsV2(cfg)
	case 1:
		return buildNetworkSettingsV1(cfg)
	default:
		return nil, fmt.Errorf("unsupported network version %d (expected 1 or 2)", cfg.Version)
	}
}

func buildNetworkSettingsV2(cfg networkConfig) (*networkSettings, error) {
	if len(cfg.Ethernets) == 0 {
		return nil, errors.New("network config is present but has no ethernet interfaces")
	}
	name, eth := pickEthernet(cfg.Ethernets)
	hasDHCP := eth.DHCP4 != nil && *eth.DHCP4

	if len(eth.Addresses) == 0 {
		if hasDHCP {
			return &networkSettings{Mode: "dhcp", Interface: name}, nil
		}
		return nil, fmt.Errorf("ethernet %s has neither dhcp4 nor addresses", name)
	}

	ip, netmask, err := parseIPv4CIDR(eth.Addresses[0])
	if err != nil {
		return nil, fmt.Errorf("ethernet %s address %q is invalid: %w", name, eth.Addresses[0], err)
	}
	lease := staticLease{
		IP:      ip,
		Netmask: netmask,
	}
	if rawRouter := strings.TrimSpace(eth.Gateway4); rawRouter != "" {
		router, err := parseIPv4Address(rawRouter)
		if err != nil {
			return nil, fmt.Errorf("ethernet %s gateway4 %q is invalid: %w", name, rawRouter, err)
		}
		lease.Router = router
	}
	for _, rawDNS := range eth.Nameservers.Addresses {
		rawDNS = strings.TrimSpace(rawDNS)
		if rawDNS == "" {
			continue
		}
		dns, err := parseIPv4Address(rawDNS)
		if err != nil {
			return nil, fmt.Errorf("ethernet %s nameserver %q is invalid: %w", name, rawDNS, err)
		}
		lease.DNS = append(lease.DNS, dns)
	}
	return &networkSettings{
		Mode:      "static",
		Interface: name,
		Lease:     lease,
	}, nil
}

func buildNetworkSettingsV1(cfg networkConfig) (*networkSettings, error) {
	entry, err := pickV1PhysicalInterface(cfg.Config)
	if err != nil {
		return nil, err
	}
	if len(entry.Subnets) == 0 {
		return nil, fmt.Errorf("network v1 interface %q has no subnets", entry.Name)
	}
	for _, subnet := range entry.Subnets {
		subnetType := strings.ToLower(strings.TrimSpace(subnet.Type))
		switch subnetType {
		case "dhcp", "dhcp4":
			return &networkSettings{Mode: "dhcp", Interface: entry.Name}, nil
		case "static", "static4":
			ip, netmask, err := parseV1StaticAddressAndNetmask(subnet.Address, subnet.Netmask)
			if err != nil {
				return nil, fmt.Errorf("network v1 interface %q static address/netmask is invalid: %w", entry.Name, err)
			}
			lease := staticLease{
				IP:      ip,
				Netmask: netmask,
			}
			if rawGateway := strings.TrimSpace(subnet.Gateway); rawGateway != "" {
				gateway, err := parseIPv4Address(rawGateway)
				if err != nil {
					return nil, fmt.Errorf("network v1 interface %q gateway %q is invalid: %w", entry.Name, subnet.Gateway, err)
				}
				lease.Router = gateway
			}
			dns := v1GlobalNameservers(cfg.Config)
			dns = append(dns, entry.DNSNameservers...)
			dns = append(dns, subnet.DNSNameservers...)
			lease.DNS, err = parseAndDedupeIPv4List(dns)
			if err != nil {
				return nil, fmt.Errorf("network v1 interface %q dns_nameservers is invalid: %w", entry.Name, err)
			}
			return &networkSettings{
				Mode:      "static",
				Interface: entry.Name,
				Lease:     lease,
			}, nil
		}
	}
	return nil, fmt.Errorf("network v1 interface %q has no supported subnet types (expected dhcp/static)", entry.Name)
}

func pickV1PhysicalInterface(entries []networkV1Entry) (networkV1Entry, error) {
	physical := make([]networkV1Entry, 0, len(entries))
	for _, entry := range entries {
		if strings.EqualFold(strings.TrimSpace(entry.Type), "physical") {
			physical = append(physical, entry)
		}
	}
	if len(physical) == 0 {
		return networkV1Entry{}, errors.New("network v1 config has no physical interfaces")
	}
	for _, entry := range physical {
		if strings.EqualFold(strings.TrimSpace(entry.Name), "eth0") {
			return entry, nil
		}
	}
	sort.SliceStable(physical, func(i, j int) bool {
		return strings.TrimSpace(physical[i].Name) < strings.TrimSpace(physical[j].Name)
	})
	return physical[0], nil
}

func v1GlobalNameservers(entries []networkV1Entry) []string {
	var dns []string
	for _, entry := range entries {
		if strings.EqualFold(strings.TrimSpace(entry.Type), "nameserver") {
			dns = append(dns, entry.Address...)
		}
	}
	return dns
}

func parseAndDedupeIPv4List(values []string) ([]string, error) {
	var out []string
	seen := map[string]struct{}{}
	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		ip, err := parseIPv4Address(raw)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[ip]; ok {
			continue
		}
		seen[ip] = struct{}{}
		out = append(out, ip)
	}
	return out, nil
}

func pickEthernet(m map[string]ethernetV2) (string, ethernetV2) {
	if eth, ok := m["eth0"]; ok {
		return "eth0", eth
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	key := keys[0]
	return key, m[key]
}

func parseIPv4CIDR(raw string) (string, string, error) {
	ip, ipNet, err := net.ParseCIDR(strings.TrimSpace(raw))
	if err != nil {
		return "", "", err
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return "", "", errors.New("address must be IPv4")
	}
	mask := net.IP(ipNet.Mask).To4()
	if mask == nil {
		return "", "", errors.New("netmask is invalid")
	}
	return ip4.String(), mask.String(), nil
}

func parseIPv4Address(raw string) (string, error) {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return "", errors.New("must be an IPv4 address")
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return "", errors.New("must be an IPv4 address")
	}
	return ip4.String(), nil
}

func parseV1StaticAddressAndNetmask(rawAddress, rawNetmask string) (string, string, error) {
	address := strings.TrimSpace(rawAddress)
	netmask := strings.TrimSpace(rawNetmask)
	if address == "" {
		return "", "", errors.New("address must not be empty")
	}
	if strings.Contains(address, "/") {
		ip, cidrNetmask, err := parseIPv4CIDR(address)
		if err != nil {
			return "", "", err
		}
		if netmask == "" {
			return ip, cidrNetmask, nil
		}
		parsedNetmask, err := parseIPv4Netmask(netmask)
		if err != nil {
			return "", "", err
		}
		if parsedNetmask != cidrNetmask {
			return "", "", fmt.Errorf("netmask %q does not match address prefix in %q", rawNetmask, rawAddress)
		}
		return ip, parsedNetmask, nil
	}
	ip, err := parseIPv4Address(address)
	if err != nil {
		return "", "", err
	}
	if netmask == "" {
		return "", "", errors.New("netmask is required when static address is not CIDR")
	}
	parsedNetmask, err := parseIPv4Netmask(netmask)
	if err != nil {
		return "", "", err
	}
	return ip, parsedNetmask, nil
}

func parseIPv4Netmask(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", errors.New("netmask must not be empty")
	}
	if !strings.Contains(value, ".") {
		prefixBits, err := strconv.Atoi(value)
		if err != nil || prefixBits < 0 || prefixBits > 32 {
			return "", errors.New("netmask prefix must be an integer in [0,32]")
		}
		mask := net.CIDRMask(prefixBits, 32)
		return net.IP(mask).String(), nil
	}
	maskIP, err := parseIPv4Address(value)
	if err != nil {
		return "", err
	}
	mask := net.IPMask(net.ParseIP(maskIP).To4())
	ones, bits := mask.Size()
	if bits != 32 || (ones == 0 && bits == 0 && maskIP != "0.0.0.0") {
		return "", errors.New("netmask must be a contiguous IPv4 mask")
	}
	return maskIP, nil
}

func readMode(path string) (string, error) {
	mode, err := readEffectiveValue(path)
	if err != nil {
		return "", err
	}
	mode = strings.ToLower(mode)
	if mode == "" {
		return "", nil
	}
	if mode != "dhcp" && mode != "static" {
		return "", fmt.Errorf("unsupported mode %q", mode)
	}
	return mode, nil
}

func writeMode(path, mode string) error {
	if mode != "dhcp" && mode != "static" {
		return fmt.Errorf("unsupported mode %q", mode)
	}
	return writeFileAtomic(path, []byte(mode+"\n"), 0o600)
}

func writeStaticLease(path string, lease staticLease) error {
	payload, err := json.MarshalIndent(lease, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return writeFileAtomic(path, payload, 0o600)
}

func removeFileIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func readEffectiveValue(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line, nil
		}
	}
	return "", nil
}

func writeFileAtomic(path string, payload []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
