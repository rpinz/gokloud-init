package cloudinit

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type writeFilesHandler struct{}

func (writeFilesHandler) Name() string {
	return moduleWriteFile
}

func (writeFilesHandler) Stage() moduleStage {
	return moduleStageConfig
}

func (writeFilesHandler) Apply(ctx *ModuleContext) error {
	if len(ctx.Doc.WriteFiles) == 0 {
		return nil
	}
	done, err := ctx.IsModuleDone(moduleWriteFile)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	type orderedWriteFile struct {
		index int
		item  writeFileItem
	}
	var regular, deferred []orderedWriteFile
	for index, item := range ctx.Doc.WriteFiles {
		ordered := orderedWriteFile{index: index, item: item}
		if item.Defer {
			deferred = append(deferred, ordered)
		} else {
			regular = append(regular, ordered)
		}
	}
	for _, entry := range append(regular, deferred...) {
		if entry.item.Append {
			done, err := isWriteFileAppendDone(ctx.Options, entry.index, entry.item)
			if err != nil {
				return err
			}
			if done {
				continue
			}
		}
		if err := writeConfiguredFile(entry.item); err != nil {
			return err
		}
		if entry.item.Append {
			if err := markWriteFileAppendDone(ctx.Options, entry.index, entry.item); err != nil {
				return err
			}
		}
	}
	if err := ctx.MarkModuleDone(moduleWriteFile); err != nil {
		return err
	}
	ctx.RecordModuleApplied(moduleWriteFile)
	return nil
}

func writeFileAppendMarkerPath(opts Options, index int, item writeFileItem) (string, error) {
	payload, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	name := fmt.Sprintf("%s.append-%d-%x.done", moduleWriteFile, index, sum)
	return filepath.Join(opts.StateDir, "modules", name), nil
}

func isWriteFileAppendDone(opts Options, index int, item writeFileItem) (bool, error) {
	path, err := writeFileAppendMarkerPath(opts, index, item)
	if err != nil {
		return false, err
	}
	_, err = os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func markWriteFileAppendDone(opts Options, index int, item writeFileItem) error {
	path, err := writeFileAppendMarkerPath(opts, index, item)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, []byte(time.Now().UTC().Format(time.RFC3339Nano)+"\n"), 0o600)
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
		if err := mkdirAllNoFollow(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		f, err := openFileNoFollow(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, perm)
		if err != nil {
			return err
		}
		if _, err := f.Write(payload); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Chmod(perm); err != nil {
			_ = f.Close()
			return err
		}
		return f.Close()
	}
	return writeFileAtomicNoFollow(path, payload, perm)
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
	if !isPathUnderAllowedPrefixes(cleaned, allowedWritePrefixes) {
		return "", fmt.Errorf("path %q is outside allowed prefixes %v", cleaned, allowedWritePrefixes)
	}
	resolved, err := resolveWriteTargetPath(cleaned)
	if err != nil {
		return "", fmt.Errorf("path %q resolution failed: %w", cleaned, err)
	}
	if !isPathUnderAllowedPrefixes(resolved, allowedWritePrefixes) {
		return "", fmt.Errorf("path %q resolves to %q outside allowed prefixes %v", cleaned, resolved, allowedWritePrefixes)
	}
	return resolved, nil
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

func isPathUnderAllowedPrefixes(path string, allowedPrefixes []string) bool {
	cleanedPath := filepath.Clean(path)
	for _, allowed := range allowedPrefixes {
		allowed = strings.TrimSpace(allowed)
		if allowed == "" {
			continue
		}
		allowed = filepath.Clean(allowed)
		if cleanedPath == allowed || strings.HasPrefix(cleanedPath, allowed+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func resolveWriteTargetPath(path string) (string, error) {
	resolvedParent, err := resolveExistingPath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	targetPath := filepath.Join(resolvedParent, filepath.Base(path))
	info, err := os.Lstat(targetPath)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			return resolveExistingPath(targetPath)
		}
		return targetPath, nil
	case errors.Is(err, os.ErrNotExist):
		return targetPath, nil
	default:
		return "", err
	}
}

func resolveExistingPath(path string) (string, error) {
	current := filepath.Clean(path)
	missingParts := []string{}
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			if !filepath.IsAbs(resolved) {
				return "", fmt.Errorf("resolved path %q is not absolute", resolved)
			}
			out := filepath.Clean(resolved)
			for i := len(missingParts) - 1; i >= 0; i-- {
				out = filepath.Join(out, missingParts[i])
			}
			return out, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if current == string(os.PathSeparator) {
			return "", err
		}
		missingParts = append(missingParts, filepath.Base(current))
		current = filepath.Dir(current)
	}
}

func openDirNoFollow(path string) (*os.File, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("directory path %q must be absolute", path)
	}
	path = filepath.Clean(path)
	fd, err := syscall.Open("/", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" {
			continue
		}
		next, openErr := syscall.Openat(fd, part, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
		_ = syscall.Close(fd)
		if openErr != nil {
			return nil, openErr
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), path), nil
}

func mkdirAllNoFollow(path string, perm os.FileMode) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("directory path %q must be absolute", path)
	}
	path = filepath.Clean(path)
	fd, err := syscall.Open("/", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" {
			continue
		}
		next, openErr := syscall.Openat(fd, part, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
		if errors.Is(openErr, syscall.ENOENT) {
			if mkdirErr := syscall.Mkdirat(fd, part, uint32(perm)); mkdirErr != nil && !errors.Is(mkdirErr, syscall.EEXIST) {
				_ = syscall.Close(fd)
				return mkdirErr
			}
			next, openErr = syscall.Openat(fd, part, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
		}
		_ = syscall.Close(fd)
		if openErr != nil {
			return openErr
		}
		fd = next
	}
	return syscall.Close(fd)
}

func openFileNoFollow(path string, flags int, perm os.FileMode) (*os.File, error) {
	parentDir := filepath.Dir(path)
	base := filepath.Base(path)
	dir, err := openDirNoFollow(parentDir)
	if err != nil {
		return nil, err
	}
	defer dir.Close()

	fd, err := syscall.Openat(int(dir.Fd()), base, flags|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, uint32(perm))
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func writeFileAtomicNoFollow(path string, payload []byte, perm os.FileMode) error {
	parentDir := filepath.Dir(path)
	if err := mkdirAllNoFollow(parentDir, 0o750); err != nil {
		return err
	}
	dir, err := openDirNoFollow(parentDir)
	if err != nil {
		return err
	}
	defer dir.Close()

	base := filepath.Base(path)
	tmpName, tmp, err := createTempFileNoFollow(dir, base, perm)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = syscall.Unlinkat(int(dir.Fd()), tmpName)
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
	if err := syscall.Renameat(int(dir.Fd()), tmpName, int(dir.Fd()), base); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func createTempFileNoFollow(dir *os.File, base string, perm os.FileMode) (string, *os.File, error) {
	dirFD := int(dir.Fd())
	for i := 0; i < 128; i++ {
		name := fmt.Sprintf(".%s.tmp-%d-%d-%d", base, os.Getpid(), time.Now().UnixNano(), i)
		fd, err := syscall.Openat(dirFD, name, syscall.O_CREAT|syscall.O_EXCL|syscall.O_WRONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, uint32(perm))
		if err == nil {
			return name, os.NewFile(uintptr(fd), filepath.Join(dir.Name(), name)), nil
		}
		if errors.Is(err, syscall.EEXIST) {
			continue
		}
		return "", nil, err
	}
	return "", nil, errors.New("create temp file: exhausted retries")
}
