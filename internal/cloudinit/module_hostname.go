package cloudinit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type hostnameHandler struct{}

func (hostnameHandler) Name() string {
	return moduleHostname
}

func (hostnameHandler) Stage() moduleStage {
	return moduleStageConfig
}

func (hostnameHandler) Apply(ctx *ModuleContext) error {
	if !hasHostnameConfig(ctx.Doc) {
		return nil
	}
	done, err := ctx.IsModuleDone(moduleHostname)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	if boolValue(ctx.Doc.PreserveHostname) {
		if err := ctx.MarkModuleDone(moduleHostname); err != nil {
			return err
		}
		ctx.RecordModuleApplied(moduleHostname)
		return nil
	}

	name, err := selectHostname(ctx.Doc)
	if err != nil {
		return err
	}
	if name != "" {
		if err := persistHostname(ctx.Options, name); err != nil {
			return err
		}
		if err := setHostname([]byte(name)); err != nil {
			return fmt.Errorf("set hostname %q: %w", name, err)
		}
	}
	if err := ctx.MarkModuleDone(moduleHostname); err != nil {
		return err
	}
	ctx.RecordModuleApplied(moduleHostname)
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

func boolValue(v *bool) bool {
	return v != nil && *v
}
