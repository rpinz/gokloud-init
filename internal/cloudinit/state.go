package cloudinit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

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
