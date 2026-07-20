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

	var regular, deferred []writeFileItem
	for _, item := range ctx.Doc.WriteFiles {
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
	if err := ctx.MarkModuleDone(moduleWriteFile); err != nil {
		return err
	}
	ctx.RecordModuleApplied(moduleWriteFile)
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
	return cleaned, nil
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
	info, err := os.Lstat(path)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			return resolveExistingPath(path)
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return "", err
	}

	resolvedParent, err := resolveExistingPath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(path)), nil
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
