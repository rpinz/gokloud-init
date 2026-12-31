package cloudinit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

func reconcileInstanceState(opts Options, seedDir string) error {
	raw, err := os.ReadFile(filepath.Join(seedDir, "meta-data"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read cloud-init meta-data: %w", err)
	}
	var metadata struct {
		InstanceID string `yaml:"instance-id"`
	}
	if err := yaml.Unmarshal(raw, &metadata); err != nil {
		return fmt.Errorf("parse cloud-init meta-data: %w", err)
	}
	instanceID := strings.TrimSpace(metadata.InstanceID)
	if instanceID == "" {
		return nil
	}

	instancePath := filepath.Join(opts.StateDir, instanceIDFile)
	previous, err := os.ReadFile(instancePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read persisted instance ID: %w", err)
	}
	if strings.TrimSpace(string(previous)) == instanceID {
		return nil
	}

	managedTargets, err := readSSHManagedTargets(opts.StateDir)
	if err != nil {
		return fmt.Errorf("read managed SSH targets while resetting instance state: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(opts.StateDir, sshStateFile), []byte(sshDisabled+"\n"), 0o600); err != nil {
		return fmt.Errorf("disable SSH while resetting instance state: %w", err)
	}
	for _, path := range managedTargets {
		if err := removeAuthorizedKeys(path); err != nil {
			return fmt.Errorf("remove managed SSH target %q while resetting instance state: %w", path, err)
		}
	}

	for _, name := range []string{
		ntpStateFile,
		mountsStateFile,
		storageStateFile,
		sshStateFile,
		sshTargetsFile,
		hostnameFile,
		timezoneFile,
	} {
		path := filepath.Join(opts.StateDir, name)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove instance state %q: %w", name, err)
		}
	}
	if err := os.RemoveAll(filepath.Join(opts.StateDir, "modules")); err != nil {
		return fmt.Errorf("clear module markers for new instance: %w", err)
	}
	if err := os.RemoveAll(filepath.Join(opts.StateDir, caCertsStateDir)); err != nil {
		return fmt.Errorf("clear certificate state for new instance: %w", err)
	}
	if err := writeFileAtomic(instancePath, []byte(instanceID+"\n"), 0o600); err != nil {
		return fmt.Errorf("persist instance ID: %w", err)
	}
	return nil
}
