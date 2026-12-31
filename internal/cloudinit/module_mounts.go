package cloudinit

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type mountsHandler struct{}

type mountEntry struct {
	Source  string
	Target  string
	FSType  string
	Options string
	Freq    int
	PassNo  int
}

var (
	mountTargetIsMounted = defaultMountTargetIsMounted
	mountFilesystem      = defaultMountFilesystem
)

var (
	requiredMountOptions = []string{"nosuid", "nodev", "nofail"}
	mountOptionOrder     = []string{
		"defaults",
		"ro",
		"rw",
		"nosuid",
		"nodev",
		"noexec",
		"noatime",
		"nodiratime",
		"relatime",
		"discard",
		"nofail",
		"sync",
		"async",
		"dirsync",
		"lazytime",
	}
	allowedMountOptions = map[string]struct{}{
		"defaults":   {},
		"ro":         {},
		"rw":         {},
		"nosuid":     {},
		"nodev":      {},
		"noexec":     {},
		"noatime":    {},
		"nodiratime": {},
		"relatime":   {},
		"discard":    {},
		"nofail":     {},
		"sync":       {},
		"async":      {},
		"dirsync":    {},
		"lazytime":   {},
	}
	allowedMountOptionPrefixes = []string{
		"uid=",
		"gid=",
		"umask=",
		"fmask=",
		"dmask=",
		"errors=",
		"x-systemd.device-timeout=",
		"x-systemd.mount-timeout=",
	}
	disallowedMountOptions = map[string]struct{}{
		"suid":  {},
		"dev":   {},
		"exec":  {},
		"user":  {},
		"users": {},
		"owner": {},
		"group": {},
	}
)

func (mountsHandler) Name() string {
	return moduleMounts
}

func (mountsHandler) Stage() moduleStage {
	return moduleStageConfig
}

func (mountsHandler) Apply(ctx *ModuleContext) error {
	if ctx.Doc.Mounts == nil {
		return nil
	}

	entries, err := buildMountEntries(ctx.Doc.Mounts)
	if err != nil {
		return err
	}
	statePath := filepath.Join(ctx.Options.StateDir, mountsStateFile)
	existing, err := os.ReadFile(statePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	desired := renderMountState(entries)
	stateMatches := err == nil && bytes.Equal(existing, desired)
	if errors.Is(err, os.ErrNotExist) && len(desired) == 0 {
		stateMatches = true
	}
	oldTargets, err := mountStateTargets(existing)
	if err != nil {
		return err
	}
	newTargets := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		newTargets[entry.Target] = struct{}{}
	}
	for _, target := range oldTargets {
		if _, retained := newTargets[target]; retained {
			continue
		}
		mounted, err := mountTargetIsMounted(target)
		if err != nil {
			return err
		}
		if mounted {
			return fmt.Errorf("mount target %q is still mounted but no longer configured; unmount it before changing mounts", target)
		}
	}
	mountedTargets := make(map[string]bool, len(entries))
	for _, entry := range entries {
		mounted, err := mountTargetIsMounted(entry.Target)
		if err != nil {
			return err
		}
		if mounted {
			if !stateMatches {
				return fmt.Errorf("mount target %q is already mounted with different or unknown configuration", entry.Target)
			}
		}
		mountedTargets[entry.Target] = mounted
	}
	changed, err := reconcileMountState(ctx.Options, entries)
	if err != nil {
		return err
	}
	mountedAny := false
	for _, entry := range entries {
		if mountedTargets[entry.Target] {
			continue
		}
		if err := mountFilesystem(entry); err != nil {
			return err
		}
		mountedAny = true
	}
	done, err := ctx.IsModuleDone(moduleMounts)
	if err != nil {
		return err
	}
	if !done {
		if err := ctx.MarkModuleDone(moduleMounts); err != nil {
			return err
		}
	}
	if changed || !done || mountedAny {
		ctx.RecordModuleApplied(moduleMounts)
	}
	return nil
}

func buildMountEntries(rawMounts [][]any) ([]mountEntry, error) {
	entries := make([]mountEntry, 0, len(rawMounts))
	for i, raw := range rawMounts {
		path := fmt.Sprintf("mounts[%d]", i)
		entry, err := parseMountEntry(raw, path)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return reconcileMountEntries(entries), nil
}

func parseMountEntry(fields []any, path string) (mountEntry, error) {
	if len(fields) < 2 || len(fields) > 6 {
		return mountEntry{}, fmt.Errorf("%s: unsupported form, expected 2 to 6 fields", path)
	}

	source, err := parseStringMountField(fields[0], path+"[0]", true)
	if err != nil {
		return mountEntry{}, err
	}
	source, err = normalizeMountSource(source, path+"[0]")
	if err != nil {
		return mountEntry{}, err
	}

	target, err := parseStringMountField(fields[1], path+"[1]", true)
	if err != nil {
		return mountEntry{}, err
	}
	target, err = normalizeMountTarget(target, path+"[1]")
	if err != nil {
		return mountEntry{}, err
	}

	fstype := "auto"
	if len(fields) >= 3 {
		v, err := parseStringMountField(fields[2], path+"[2]", false)
		if err != nil {
			return mountEntry{}, err
		}
		if v != "" {
			if strings.ContainsAny(v, " \t\r\n") {
				return mountEntry{}, fmt.Errorf("%s[2]: value must not contain whitespace", path)
			}
			fstype = strings.ToLower(v)
		}
	}

	rawOptions := ""
	if len(fields) >= 4 {
		rawOptions, err = parseStringMountField(fields[3], path+"[3]", false)
		if err != nil {
			return mountEntry{}, err
		}
	}
	options, err := parseMountOptions(rawOptions, path+"[3]")
	if err != nil {
		return mountEntry{}, err
	}

	freq := 0
	if len(fields) >= 5 {
		freq, err = parseIntMountField(fields[4], path+"[4]")
		if err != nil {
			return mountEntry{}, err
		}
	}

	passNo := 2
	if len(fields) >= 6 {
		passNo, err = parseIntMountField(fields[5], path+"[5]")
		if err != nil {
			return mountEntry{}, err
		}
		if passNo > 2 {
			return mountEntry{}, fmt.Errorf("%s[5]: must be <= 2", path)
		}
	}

	return mountEntry{
		Source:  source,
		Target:  target,
		FSType:  fstype,
		Options: strings.Join(options, ","),
		Freq:    freq,
		PassNo:  passNo,
	}, nil
}

func parseStringMountField(value any, path string, required bool) (string, error) {
	raw, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s: unsupported form, expected string", path)
	}
	raw = strings.TrimSpace(raw)
	if required && raw == "" {
		return "", fmt.Errorf("%s: value must be non-empty", path)
	}
	return raw, nil
}

func parseIntMountField(value any, path string) (int, error) {
	var parsed int
	switch v := value.(type) {
	case int:
		parsed = v
	case int64:
		parsed = int(v)
	case int32:
		parsed = int(v)
	case uint64:
		parsed = int(v)
	case uint32:
		parsed = int(v)
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, fmt.Errorf("%s: unsupported form, expected integer scalar", path)
		}
		parsed = n
	default:
		return 0, fmt.Errorf("%s: unsupported form, expected integer scalar", path)
	}
	if parsed < 0 {
		return 0, fmt.Errorf("%s: must be >= 0", path)
	}
	return parsed, nil
}

func normalizeMountSource(source, path string) (string, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", fmt.Errorf("%s: value must be non-empty", path)
	}
	if strings.ContainsAny(source, " \t\r\n") {
		return "", fmt.Errorf("%s: value must not contain whitespace", path)
	}
	return source, nil
}

func normalizeMountTarget(target, path string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", fmt.Errorf("%s: value must be non-empty", path)
	}
	if !filepath.IsAbs(target) {
		return "", fmt.Errorf("%s: value %q must be absolute", path, target)
	}
	if strings.ContainsAny(target, " \t\r\n") {
		return "", fmt.Errorf("%s: value must not contain whitespace", path)
	}
	target = filepath.Clean(target)
	for _, allowed := range allowedMountPrefixes {
		if target == allowed || strings.HasPrefix(target, allowed+"/") {
			return target, nil
		}
	}
	return "", fmt.Errorf("%s: value %q is outside allowed mount targets %v", path, target, allowedMountPrefixes)
}

func parseMountOptions(raw, path string) ([]string, error) {
	options := strings.TrimSpace(raw)
	tokens := []string{}
	seen := map[string]struct{}{}
	if options == "" {
		tokens = append(tokens, "defaults")
		seen["defaults"] = struct{}{}
	} else {
		for _, part := range strings.Split(options, ",") {
			option := strings.ToLower(strings.TrimSpace(part))
			if option == "" {
				return nil, fmt.Errorf("%s: contains empty option token", path)
			}
			if strings.ContainsAny(option, " \t\r\n") {
				return nil, fmt.Errorf("%s: option %q must not contain whitespace", path, option)
			}
			if _, blocked := disallowedMountOptions[option]; blocked {
				return nil, fmt.Errorf("%s: option %q is unsupported on gokrazy appliances", path, option)
			}
			if !isAllowedMountOption(option) {
				return nil, fmt.Errorf("%s: option %q is unsupported on gokrazy appliances", path, option)
			}
			if _, exists := seen[option]; exists {
				continue
			}
			seen[option] = struct{}{}
			tokens = append(tokens, option)
		}
	}

	for _, required := range requiredMountOptions {
		if _, exists := seen[required]; exists {
			continue
		}
		seen[required] = struct{}{}
		tokens = append(tokens, required)
	}
	return canonicalizeMountOptions(tokens), nil
}

func isAllowedMountOption(option string) bool {
	if _, ok := allowedMountOptions[option]; ok {
		return true
	}
	for _, prefix := range allowedMountOptionPrefixes {
		if strings.HasPrefix(option, prefix) && len(option) > len(prefix) {
			return true
		}
	}
	return false
}

func canonicalizeMountOptions(options []string) []string {
	seen := make(map[string]struct{}, len(options))
	for _, option := range options {
		seen[option] = struct{}{}
	}
	ordered := make([]string, 0, len(seen))
	for _, candidate := range mountOptionOrder {
		if _, ok := seen[candidate]; ok {
			ordered = append(ordered, candidate)
			delete(seen, candidate)
		}
	}
	rest := make([]string, 0, len(seen))
	for option := range seen {
		rest = append(rest, option)
	}
	sort.Strings(rest)
	return append(ordered, rest...)
}

func reconcileMountEntries(entries []mountEntry) []mountEntry {
	latestByTarget := make(map[string]mountEntry, len(entries))
	for _, entry := range entries {
		latestByTarget[entry.Target] = entry
	}
	out := make([]mountEntry, 0, len(latestByTarget))
	for _, entry := range latestByTarget {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Target != out[j].Target {
			return out[i].Target < out[j].Target
		}
		if out[i].Source != out[j].Source {
			return out[i].Source < out[j].Source
		}
		if out[i].FSType != out[j].FSType {
			return out[i].FSType < out[j].FSType
		}
		return out[i].Options < out[j].Options
	})
	return out
}

func reconcileMountState(opts Options, entries []mountEntry) (bool, error) {
	statePath := filepath.Join(opts.StateDir, mountsStateFile)
	if len(entries) == 0 {
		err := os.Remove(statePath)
		if err == nil {
			return true, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}

	payload := renderMountState(entries)
	existing, err := os.ReadFile(statePath)
	if err == nil && bytes.Equal(existing, payload) {
		return false, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := writeFileAtomic(statePath, payload, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

func mountStateTargets(raw []byte) ([]string, error) {
	var targets []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 6 {
			return nil, errors.New("invalid persisted mount state")
		}
		target, err := normalizeMountTarget(fields[1], "mount state target")
		if err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, nil
}

func defaultMountTargetIsMounted(target string) (bool, error) {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false, fmt.Errorf("read mount table: %w", err)
	}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 6 && unescape.Replace(fields[4]) == target {
			return true, nil
		}
	}
	return false, nil
}

func defaultMountFilesystem(entry mountEntry) error {
	if err := mkdirAllNoFollow(entry.Target, 0o750); err != nil {
		return fmt.Errorf("create mount target %q: %w", entry.Target, err)
	}
	target, err := openDirNoFollow(entry.Target)
	if err != nil {
		return fmt.Errorf("open mount target %q: %w", entry.Target, err)
	}
	defer target.Close()

	args := []string{"-t", entry.FSType}
	if options := runtimeMountOptions(entry.Options); options != "" {
		args = append(args, "-o", options)
	}
	args = append(args, "--", entry.Source, "/proc/self/fd/3")
	cmd := exec.Command("mount", args...)
	cmd.ExtraFiles = []*os.File{target}
	output, err := cmd.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return fmt.Errorf("mount %q on %q failed: %s", entry.Source, entry.Target, message)
	}
	return nil
}

func runtimeMountOptions(raw string) string {
	var options []string
	for _, option := range strings.Split(raw, ",") {
		switch {
		case option == "", option == "defaults", option == "nofail", strings.HasPrefix(option, "x-systemd."):
			continue
		default:
			options = append(options, option)
		}
	}
	return strings.Join(options, ",")
}

func renderMountState(entries []mountEntry) []byte {
	var b strings.Builder
	for _, entry := range entries {
		b.WriteString(entry.Source)
		b.WriteByte('\t')
		b.WriteString(entry.Target)
		b.WriteByte('\t')
		b.WriteString(entry.FSType)
		b.WriteByte('\t')
		b.WriteString(entry.Options)
		b.WriteByte('\t')
		b.WriteString(strconv.Itoa(entry.Freq))
		b.WriteByte('\t')
		b.WriteString(strconv.Itoa(entry.PassNo))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}
