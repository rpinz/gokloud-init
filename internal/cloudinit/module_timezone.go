package cloudinit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type timezoneHandler struct{}

var applyTimezoneSetting = defaultApplyTimezoneSetting

func (timezoneHandler) Name() string {
	return moduleTimezone
}

func (timezoneHandler) Stage() moduleStage {
	return moduleStageConfig
}

func (timezoneHandler) Apply(ctx *ModuleContext) error {
	location := strings.TrimSpace(ctx.Doc.Timezone)
	if location == "" {
		return nil
	}
	done, err := ctx.IsModuleDone(moduleTimezone)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	normalized, err := normalizeTimezone(location)
	if err != nil {
		return err
	}
	if err := applyTimezoneSetting(normalized); err != nil {
		return fmt.Errorf("apply timezone %q: %w", normalized, err)
	}
	if err := persistTimezone(ctx.Options, normalized); err != nil {
		return err
	}
	if err := ctx.MarkModuleDone(moduleTimezone); err != nil {
		return err
	}
	ctx.RecordModuleApplied(moduleTimezone)
	return nil
}

func applyPersistedTimezone(opts Options) error {
	location, err := ReadTimezoneState(opts.StateDir)
	if err != nil {
		return err
	}
	if location == "" {
		return nil
	}
	if err := applyTimezoneSetting(location); err != nil {
		return fmt.Errorf("reapply timezone %q: %w", location, err)
	}
	return nil
}

func ApplyTimezoneFromState(stateDir string) error {
	return applyPersistedTimezone(Options{StateDir: stateDir})
}

func ReadTimezoneState(stateDir string) (string, error) {
	if strings.TrimSpace(stateDir) == "" {
		stateDir = DefaultStateDir
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, timezoneFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	location := strings.TrimSpace(string(raw))
	if location == "" {
		return "", nil
	}
	normalized, err := normalizeTimezone(location)
	if err != nil {
		return "", err
	}
	return normalized, nil
}

func persistTimezone(opts Options, location string) error {
	return writeFileAtomic(filepath.Join(opts.StateDir, timezoneFile), []byte(location+"\n"), 0o644)
}

func normalizeTimezone(location string) (string, error) {
	location = strings.TrimSpace(location)
	if location == "" {
		return "", errors.New("timezone: must be non-empty")
	}
	loc, err := time.LoadLocation(location)
	if err != nil {
		return "", fmt.Errorf("timezone: invalid value %q", location)
	}
	return loc.String(), nil
}

func defaultApplyTimezoneSetting(location string) error {
	loc, err := time.LoadLocation(location)
	if err != nil {
		return err
	}
	if err := os.Setenv("TZ", loc.String()); err != nil {
		return err
	}
	time.Local = loc
	return nil
}
