package cloudinit

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rpinz/gokloud-init/internal/netbootstrap"
	"gopkg.in/yaml.v3"
)

const (
	DefaultStateDir = "/perm/cloud-init/state"
	ntpStateFile    = "ntp-servers"
	hostnameFile    = "hostname"
	lockFile        = ".lock"
	moduleWriteFile = "write_files"
	moduleHostname  = "hostname"
	moduleNTP       = "ntp"
	ntpDisabled     = "__disabled__"
)

var allowedWritePrefixes = []string{"/perm", "/run", "/tmp"}

var setHostname = syscall.Sethostname

type Options struct {
	SeedDir          string
	CIDATADir        string
	CIDATADevicePath string
	StateDir         string
}

type Result struct {
	Source         string
	ModulesApplied []string
}

type cloudConfigDoc struct {
	Hostname           string          `yaml:"hostname"`
	FQDN               string          `yaml:"fqdn"`
	PreferFQDN         *bool           `yaml:"prefer_fqdn_over_hostname"`
	PreserveHostname   *bool           `yaml:"preserve_hostname"`
	CreateHostnameFile *bool           `yaml:"create_hostname_file"`
	WriteFiles         []writeFileItem `yaml:"write_files"`
	NTP                *ntpConfig      `yaml:"ntp"`
}

type writeFileItem struct {
	Path        string `yaml:"path"`
	Content     string `yaml:"content"`
	Encoding    string `yaml:"encoding"`
	Permissions string `yaml:"permissions"`
	Owner       string `yaml:"owner"`
	Append      bool   `yaml:"append"`
	Defer       bool   `yaml:"defer"`
}

type ntpConfig struct {
	Enabled *bool    `yaml:"enabled"`
	Pools   []string `yaml:"pools"`
	Servers []string `yaml:"servers"`
}

func Apply(opts Options) (Result, error) {
	opts = withDefaults(opts)
	if err := applyPersistedHostname(opts); err != nil {
		return Result{}, err
	}

	lock, err := acquireStateLock(opts.StateDir)
	if err != nil {
		return Result{}, err
	}
	defer releaseStateLock(lock)

	seed, err := netbootstrap.DiscoverSeed(netbootstrap.Options{
		SeedDir:          opts.SeedDir,
		CIDATADir:        opts.CIDATADir,
		CIDATADevicePath: opts.CIDATADevicePath,
	})
	if err != nil {
		return Result{}, err
	}
	if seed == nil {
		return Result{}, nil
	}
	defer func() {
		_ = seed.Close()
	}()

	doc, err := parseUserData(seed.Dir)
	if err != nil {
		return Result{}, err
	}
	if doc == nil {
		return Result{Source: seed.Source}, nil
	}

	result := Result{Source: seed.Source}
	if err := applyWriteFilesModule(opts, *doc, &result); err != nil {
		return Result{}, err
	}
	if err := applyHostnameModule(opts, *doc, &result); err != nil {
		return Result{}, err
	}
	if err := applyNTPModule(opts, *doc, &result); err != nil {
		return Result{}, err
	}

	return result, nil
}

func ReadNTPState(stateDir string) (servers []string, disabled bool, err error) {
	if strings.TrimSpace(stateDir) == "" {
		stateDir = DefaultStateDir
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, ntpStateFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	lines := splitNonEmptyLines(raw)
	if len(lines) == 0 {
		return nil, false, nil
	}
	if len(lines) == 1 && lines[0] == ntpDisabled {
		return nil, true, nil
	}
	return lines, false, nil
}

func withDefaults(opts Options) Options {
	if strings.TrimSpace(opts.SeedDir) == "" {
		opts.SeedDir = "/perm/cloud-init"
	}
	if strings.TrimSpace(opts.CIDATADevicePath) == "" {
		opts.CIDATADevicePath = "/dev/disk/by-label/CIDATA"
	}
	if strings.TrimSpace(opts.StateDir) == "" {
		opts.StateDir = DefaultStateDir
	}
	return opts
}

func parseUserData(seedDir string) (*cloudConfigDoc, error) {
	userDataPath := filepath.Join(seedDir, "user-data")
	raw, err := os.ReadFile(userDataPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", userDataPath, err)
	}
	var doc cloudConfigDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", userDataPath, err)
	}
	return &doc, nil
}

func applyWriteFilesModule(opts Options, doc cloudConfigDoc, result *Result) error {
	if len(doc.WriteFiles) == 0 {
		return nil
	}
	done, err := isModuleDone(opts, moduleWriteFile)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	var regular, deferred []writeFileItem
	for _, item := range doc.WriteFiles {
		if item.Defer {
			deferred = append(deferred, item)
		} else {
			regular = append(regular, item)
		}
	}
	for _, item := range append(regular, deferred...) {
		if err := writeConfiguredFile(item); err != nil {
			return err
		}
	}
	if err := markModuleDone(opts, moduleWriteFile); err != nil {
		return err
	}
	result.ModulesApplied = append(result.ModulesApplied, moduleWriteFile)
	return nil
}

func writeConfiguredFile(item writeFileItem) error {
	path, err := sanitizeWritePath(item.Path)
	if err != nil {
		return err
	}
	if err := validateOwner(item.Owner); err != nil {
		return err
	}
	payload, err := decodeWriteContent(item.Content, item.Encoding)
	if err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	perm, err := parsePermissions(item.Permissions, 0o644)
	if err != nil {
		return fmt.Errorf("permissions for %s: %w", path, err)
	}
	if item.Append {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, perm)
		if err != nil {
			return err
		}
		if _, err := f.Write(payload); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	}
	return writeFileAtomic(path, payload, perm)
}

func sanitizeWritePath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("path is required")
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("path %q must be absolute", path)
	}
	cleaned := filepath.Clean(path)
	for _, allowed := range allowedWritePrefixes {
		if cleaned == allowed || strings.HasPrefix(cleaned, allowed+"/") {
			return cleaned, nil
		}
	}
	return "", fmt.Errorf("path %q is outside allowed prefixes %v", cleaned, allowedWritePrefixes)
}

func validateOwner(owner string) error {
	owner = strings.TrimSpace(owner)
	if owner == "" || owner == "root:root" || owner == "0:0" {
		return nil
	}
	return fmt.Errorf("owner %q is unsupported on gokrazy appliances", owner)
}

func decodeWriteContent(content, encoding string) ([]byte, error) {
	encoding = strings.ToLower(strings.TrimSpace(encoding))
	raw := []byte(content)
	switch encoding {
	case "", "text/plain":
		return raw, nil
	case "b64", "base64":
		return base64.StdEncoding.DecodeString(strings.TrimSpace(content))
	case "gzip", "gz":
		if b, err := gunzipBytes(raw); err == nil {
			return b, nil
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(content))
		if err != nil {
			return nil, err
		}
		return gunzipBytes(decoded)
	case "gzip+b64", "gz+b64", "gzip+base64", "gz+base64", "b64+gzip", "base64+gzip":
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(content))
		if err != nil {
			return nil, err
		}
		return gunzipBytes(decoded)
	default:
		return nil, fmt.Errorf("unsupported encoding %q", encoding)
	}
}

func gunzipBytes(b []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	return io.ReadAll(gz)
}

func parsePermissions(raw string, fallback os.FileMode) (os.FileMode, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	raw = strings.TrimPrefix(raw, "0o")
	value, err := strconv.ParseUint(raw, 8, 32)
	if err != nil {
		return 0, err
	}
	return os.FileMode(value), nil
}

func applyHostnameModule(opts Options, doc cloudConfigDoc, result *Result) error {
	if !hasHostnameConfig(doc) {
		return nil
	}
	done, err := isModuleDone(opts, moduleHostname)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	if boolValue(doc.PreserveHostname) {
		if err := markModuleDone(opts, moduleHostname); err != nil {
			return err
		}
		result.ModulesApplied = append(result.ModulesApplied, moduleHostname)
		return nil
	}

	name, err := selectHostname(doc)
	if err != nil {
		return err
	}
	if name != "" {
		if err := persistHostname(opts, name); err != nil {
			return err
		}
		if err := setHostname([]byte(name)); err != nil {
			return fmt.Errorf("set hostname %q: %w", name, err)
		}
	}
	if err := markModuleDone(opts, moduleHostname); err != nil {
		return err
	}
	result.ModulesApplied = append(result.ModulesApplied, moduleHostname)
	return nil
}

func hasHostnameConfig(doc cloudConfigDoc) bool {
	return strings.TrimSpace(doc.Hostname) != "" ||
		strings.TrimSpace(doc.FQDN) != "" ||
		doc.PreferFQDN != nil ||
		doc.PreserveHostname != nil ||
		doc.CreateHostnameFile != nil
}

func selectHostname(doc cloudConfigDoc) (string, error) {
	hostname := strings.TrimSpace(doc.Hostname)
	fqdn := strings.TrimSpace(doc.FQDN)
	useFQDN := boolValue(doc.PreferFQDN)

	selected := hostname
	if useFQDN && fqdn != "" {
		selected = fqdn
	}
	if selected == "" && fqdn != "" {
		selected = fqdn
	}
	if selected == "" {
		return "", nil
	}
	selected = strings.ToLower(selected)
	if err := validateHostname(selected); err != nil {
		return "", err
	}
	return selected, nil
}

func validateHostname(name string) error {
	if len(name) == 0 || len(name) > 64 {
		return fmt.Errorf("hostname %q length must be 1-64", name)
	}
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return fmt.Errorf("hostname %q cannot start or end with dot", name)
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 {
			return fmt.Errorf("hostname label %q is invalid", label)
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return fmt.Errorf("hostname label %q cannot start/end with '-'", label)
		}
		for _, r := range label {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
				continue
			}
			return fmt.Errorf("hostname label %q has invalid character %q", label, r)
		}
	}
	return nil
}

func applyPersistedHostname(opts Options) error {
	raw, err := os.ReadFile(filepath.Join(opts.StateDir, hostnameFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	name := strings.TrimSpace(string(raw))
	if name == "" {
		return nil
	}
	if err := setHostname([]byte(name)); err != nil {
		return fmt.Errorf("reapply hostname %q: %w", name, err)
	}
	return nil
}

func persistHostname(opts Options, hostname string) error {
	return writeFileAtomic(filepath.Join(opts.StateDir, hostnameFile), []byte(hostname+"\n"), 0o644)
}

func applyNTPModule(opts Options, doc cloudConfigDoc, result *Result) error {
	if doc.NTP == nil {
		return nil
	}
	done, err := isModuleDone(opts, moduleNTP)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	servers, disabled, err := buildNTPState(*doc.NTP)
	if err != nil {
		return err
	}
	statePath := filepath.Join(opts.StateDir, ntpStateFile)
	if disabled {
		if err := writeFileAtomic(statePath, []byte(ntpDisabled+"\n"), 0o644); err != nil {
			return err
		}
	} else if len(servers) > 0 {
		if err := writeFileAtomic(statePath, []byte(strings.Join(servers, "\n")+"\n"), 0o644); err != nil {
			return err
		}
	} else {
		if err := os.Remove(statePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}

	if err := markModuleDone(opts, moduleNTP); err != nil {
		return err
	}
	result.ModulesApplied = append(result.ModulesApplied, moduleNTP)
	return nil
}

func buildNTPState(cfg ntpConfig) (servers []string, disabled bool, err error) {
	if cfg.Enabled != nil && !*cfg.Enabled {
		return nil, true, nil
	}

	seen := map[string]struct{}{}
	for _, host := range append(append([]string{}, cfg.Pools...), cfg.Servers...) {
		host = strings.TrimSpace(host)
		if host == "" {
			continue
		}
		if strings.ContainsAny(host, " \t\r\n") {
			return nil, false, fmt.Errorf("ntp host %q is invalid", host)
		}
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		servers = append(servers, host)
	}
	return servers, false, nil
}

func isModuleDone(opts Options, module string) (bool, error) {
	_, err := os.Stat(moduleMarkerPath(opts, module))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func markModuleDone(opts Options, module string) error {
	payload := []byte(time.Now().UTC().Format(time.RFC3339Nano) + "\n")
	return writeFileAtomic(moduleMarkerPath(opts, module), payload, 0o600)
}

func moduleMarkerPath(opts Options, module string) string {
	return filepath.Join(opts.StateDir, "modules", module+".done")
}

func acquireStateLock(stateDir string) (*os.File, error) {
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(stateDir, lockFile)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func releaseStateLock(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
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

func boolValue(v *bool) bool {
	return v != nil && *v
}

func splitNonEmptyLines(raw []byte) []string {
	lines := strings.Split(string(raw), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}
