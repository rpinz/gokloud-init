package cloudinit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type ntpHandler struct{}

func (ntpHandler) Name() string {
	return moduleNTP
}

func (ntpHandler) Stage() moduleStage {
	return moduleStageConfig
}

func (ntpHandler) Apply(ctx *ModuleContext) error {
	if ctx.Doc.NTP == nil {
		return nil
	}
	done, err := ctx.IsModuleDone(moduleNTP)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	servers, disabled, err := buildNTPState(*ctx.Doc.NTP)
	if err != nil {
		return err
	}
	statePath := filepath.Join(ctx.Options.StateDir, ntpStateFile)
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

	if err := ctx.MarkModuleDone(moduleNTP); err != nil {
		return err
	}
	ctx.RecordModuleApplied(moduleNTP)
	return nil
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
