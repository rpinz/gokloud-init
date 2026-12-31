package cloudinit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type storageHandler struct{}

type storageFormatTarget struct {
	entryID string
	device  string
	fstype  string
	label   string
}

type storageFilesystemProbe struct {
	exists      bool
	partitioned bool
	fstype      string
	label       string
}

type storageState struct {
	AppliedAt string             `json:"applied_at"`
	Targets   []storageStateItem `json:"targets"`
}

type storageStateItem struct {
	EntryID string `json:"entry_id,omitempty"`
	Device  string `json:"device"`
	FSType  string `json:"fstype"`
	Label   string `json:"label,omitempty"`
	Action  string `json:"action"`
}

type storageConfigEntry struct {
	index int
	item  storageConfigItem
}

var (
	storageLabelPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

	probeStorageFilesystem  = defaultProbeStorageFilesystem
	formatStorageFilesystem = defaultFormatStorageFilesystem
)

func (storageHandler) Name() string {
	return moduleStorage
}

func (storageHandler) Stage() moduleStage {
	return moduleStageBootstrap
}

func (storageHandler) Apply(ctx *ModuleContext) error {
	if ctx.Doc.Storage == nil || len(ctx.Doc.Storage.Config) == 0 {
		return nil
	}
	done, err := ctx.IsModuleDone(moduleStorage)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	targets, err := buildStorageFormatTargets(*ctx.Doc.Storage)
	if err != nil {
		return err
	}

	stateItems := make([]storageStateItem, 0, len(targets))
	for _, target := range targets {
		probe, err := probeStorageFilesystem(target.device)
		if err != nil {
			return err
		}
		if isStorageSeedLabel(probe.label) {
			return fmt.Errorf("storage target %q resolves to seed media label CIDATA and is unsafe", target.device)
		}
		if probe.partitioned {
			return fmt.Errorf("storage target %q has a partition table; refusing to format the whole disk", target.device)
		}

		action := "existing"
		if !probe.exists {
			if err := formatStorageFilesystem(target.device, target.fstype, target.label); err != nil {
				return err
			}
			action = "formatted"
		} else {
			if !strings.EqualFold(probe.fstype, target.fstype) {
				return fmt.Errorf("storage target %q already has filesystem %q; refusing requested %q", target.device, probe.fstype, target.fstype)
			}
			if target.label != "" && probe.label != target.label {
				return fmt.Errorf("storage target %q already has label %q; refusing requested %q", target.device, probe.label, target.label)
			}
		}

		stateItems = append(stateItems, storageStateItem{
			EntryID: target.entryID,
			Device:  target.device,
			FSType:  target.fstype,
			Label:   target.label,
			Action:  action,
		})
	}

	if err := writeStorageState(ctx.Options, stateItems); err != nil {
		return err
	}
	if err := ctx.MarkModuleDone(moduleStorage); err != nil {
		return err
	}
	ctx.RecordModuleApplied(moduleStorage)
	return nil
}

func buildStorageFormatTargets(cfg storageConfig) ([]storageFormatTarget, error) {
	if cfg.Version != 0 && cfg.Version != 1 {
		return nil, fmt.Errorf("storage.version: unsupported value %d (only 1 is supported)", cfg.Version)
	}

	disks := map[string]string{}
	formatEntries := make([]storageConfigEntry, 0)
	for i, item := range cfg.Config {
		path := fmt.Sprintf("storage.config[%d]", i)
		switch strings.TrimSpace(item.Type) {
		case "disk":
			target, err := parseStorageDiskItem(item, path)
			if err != nil {
				return nil, err
			}
			if _, exists := disks[item.ID]; exists {
				return nil, fmt.Errorf("%s.id: duplicate disk id %q", path, item.ID)
			}
			disks[item.ID] = target
		case "format":
			formatEntries = append(formatEntries, storageConfigEntry{index: i, item: item})
		case "partition":
			return nil, fmt.Errorf("%s.type: unsupported for appliance-safe subset (partition orchestration is not implemented)", path)
		case "mount":
			return nil, fmt.Errorf("%s.type: unsupported for appliance-safe subset (mount orchestration is handled separately)", path)
		default:
			return nil, fmt.Errorf("%s.type: unsupported value %q", path, item.Type)
		}
	}

	if len(disks) == 0 {
		return nil, errors.New("storage.config: requires at least one disk entry")
	}
	if len(formatEntries) == 0 {
		return nil, errors.New("storage.config: requires at least one format entry")
	}

	targets := make([]storageFormatTarget, 0, len(formatEntries))
	seenDevice := map[string]struct{}{}
	for _, entry := range formatEntries {
		path := fmt.Sprintf("storage.config[%d]", entry.index)
		target, err := parseStorageFormatItem(entry.item, disks, path)
		if err != nil {
			return nil, err
		}
		if _, exists := seenDevice[target.device]; exists {
			return nil, fmt.Errorf("%s.volume: duplicate format target %q", path, target.device)
		}
		seenDevice[target.device] = struct{}{}
		targets = append(targets, target)
	}
	return targets, nil
}

func parseStorageDiskItem(item storageConfigItem, path string) (string, error) {
	id := strings.TrimSpace(item.ID)
	if id == "" {
		return "", fmt.Errorf("%s.id: required and must be a non-empty string", path)
	}
	if strings.TrimSpace(item.Path) == "" {
		return "", fmt.Errorf("%s.path: required and must be a non-empty string", path)
	}
	if strings.TrimSpace(item.Device) != "" || strings.TrimSpace(item.Volume) != "" || strings.TrimSpace(item.FSType) != "" || strings.TrimSpace(item.Label) != "" || strings.TrimSpace(item.Options) != "" {
		return "", fmt.Errorf("%s: disk entries only support id and path", path)
	}
	device, err := sanitizeStorageDevicePath(item.Path)
	if err != nil {
		return "", fmt.Errorf("%s.path: %w", path, err)
	}
	return device, nil
}

func parseStorageFormatItem(item storageConfigItem, disks map[string]string, path string) (storageFormatTarget, error) {
	entryID := strings.TrimSpace(item.ID)
	if entryID == "" {
		return storageFormatTarget{}, fmt.Errorf("%s.id: required and must be a non-empty string", path)
	}
	volume := strings.TrimSpace(item.Volume)
	if volume == "" {
		return storageFormatTarget{}, fmt.Errorf("%s.volume: required and must be a non-empty string", path)
	}
	device, ok := disks[volume]
	if !ok {
		return storageFormatTarget{}, fmt.Errorf("%s.volume: unknown disk id %q (only disk targets are supported)", path, volume)
	}
	fstype := strings.ToLower(strings.TrimSpace(item.FSType))
	if fstype == "" {
		return storageFormatTarget{}, fmt.Errorf("%s.fstype: required and must be a non-empty string", path)
	}
	if fstype != "ext4" {
		return storageFormatTarget{}, fmt.Errorf("%s.fstype: unsupported value %q (only ext4 is supported)", path, item.FSType)
	}
	if strings.TrimSpace(item.Options) != "" {
		return storageFormatTarget{}, fmt.Errorf("%s.options: unsupported for appliance-safe subset", path)
	}
	if strings.TrimSpace(item.Path) != "" || strings.TrimSpace(item.Device) != "" {
		return storageFormatTarget{}, fmt.Errorf("%s: format entries only support id, volume, fstype, and optional label", path)
	}
	label := strings.TrimSpace(item.Label)
	if err := validateStorageLabel(label, path+".label"); err != nil {
		return storageFormatTarget{}, err
	}
	return storageFormatTarget{
		entryID: entryID,
		device:  device,
		fstype:  fstype,
		label:   label,
	}, nil
}

func sanitizeStorageDevicePath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("path is required")
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return "", errors.New("path must not contain whitespace")
	}
	if !filepath.IsAbs(raw) {
		return "", fmt.Errorf("path %q must be absolute", raw)
	}
	cleaned := filepath.Clean(raw)
	allowed := []string{
		"/dev/disk/by-id/",
		"/dev/disk/by-path/",
		"/dev/disk/by-uuid/",
		"/dev/disk/by-partuuid/",
		"/dev/disk/by-label/",
		"/dev/disk/by-partlabel/",
	}
	for _, prefix := range allowed {
		if strings.HasPrefix(cleaned, prefix) && len(cleaned) > len(prefix) {
			if (strings.HasPrefix(prefix, "/dev/disk/by-label/") || strings.HasPrefix(prefix, "/dev/disk/by-partlabel/")) && strings.EqualFold(filepath.Base(cleaned), "CIDATA") {
				return "", fmt.Errorf("path %q targets seed media label CIDATA and is unsafe", cleaned)
			}
			return cleaned, nil
		}
	}
	return "", fmt.Errorf("path %q must reference a stable /dev/disk/by-* target", cleaned)
}

func validateStorageLabel(label, path string) error {
	if label == "" {
		return nil
	}
	if len(label) > 16 {
		return fmt.Errorf("%s: must be at most 16 characters", path)
	}
	if !storageLabelPattern.MatchString(label) {
		return fmt.Errorf("%s: contains unsupported characters", path)
	}
	return nil
}

func isStorageSeedLabel(label string) bool {
	return strings.EqualFold(strings.TrimSpace(label), "CIDATA")
}

func defaultProbeStorageFilesystem(device string) (storageFilesystemProbe, error) {
	cmd := exec.Command("blkid", "-o", "export", device)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 2 {
			return storageFilesystemProbe{}, nil
		}
		msg := strings.TrimSpace(string(raw))
		if msg == "" {
			msg = err.Error()
		}
		return storageFilesystemProbe{}, fmt.Errorf("probe filesystem on %q: %s", device, msg)
	}

	out := parseStorageFilesystemProbe(string(raw))
	return out, nil
}

func parseStorageFilesystemProbe(raw string) storageFilesystemProbe {
	out := storageFilesystemProbe{}
	for _, line := range strings.Split(raw, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "TYPE":
			out.fstype = strings.ToLower(strings.TrimSpace(value))
		case "LABEL":
			out.label = strings.TrimSpace(value)
		case "PTTYPE":
			out.partitioned = strings.TrimSpace(value) != ""
		}
	}
	out.exists = out.fstype != "" || out.partitioned
	return out
}

func defaultFormatStorageFilesystem(device, fstype, label string) error {
	if fstype != "ext4" {
		return fmt.Errorf("unsupported filesystem %q", fstype)
	}
	args := []string{"-F"}
	if label != "" {
		args = append(args, "-L", label)
	}
	args = append(args, device)
	cmd := exec.Command("mkfs.ext4", args...)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(raw))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("mkfs.ext4 %q failed: %s", device, msg)
	}
	return nil
}

func writeStorageState(opts Options, targets []storageStateItem) error {
	doc := storageState{
		AppliedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Targets:   targets,
	}
	payload, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return writeFileAtomic(filepath.Join(opts.StateDir, storageStateFile), payload, 0o644)
}
