package cloudinit

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

type sshKeysHandler struct{}

type sshUserAccount struct {
	Name    string
	UID     int
	GID     int
	HomeDir string
}

type resolvedSSHTarget struct {
	User               string
	UID                int
	GID                int
	AuthorizedKeysPath string
}

var lookupSSHUserAccount = lookupSSHUserFromPasswd
var sshPasswdPath = "/etc/passwd"

func (sshKeysHandler) Name() string {
	return moduleSSHKeys
}

func (sshKeysHandler) Stage() moduleStage {
	return moduleStageConfig
}

func (sshKeysHandler) Apply(ctx *ModuleContext) error {
	if !hasSSHConfig(ctx.Doc) {
		return nil
	}
	done, err := ctx.IsModuleDone(moduleSSHKeys)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	enabled := true
	if ctx.Doc.SSH != nil && ctx.Doc.SSH.Enabled != nil {
		enabled = *ctx.Doc.SSH.Enabled
	}
	if !enabled {
		targetKeys, targetErr := buildSSHKeyTargets(ctx.Doc)
		var resolvedTargets map[string]resolvedSSHTarget
		if targetErr == nil {
			resolvedTargets, targetErr = resolveSSHTargets(targetKeys)
		}
		if err := disableSSHState(ctx.Options, resolvedTargets); err != nil {
			return errors.Join(targetErr, err)
		}
		if err := ctx.MarkModuleDone(moduleSSHKeys); err != nil {
			return errors.Join(targetErr, err)
		}
		ctx.RecordModuleApplied(moduleSSHKeys)
		return targetErr
	}

	targetKeys, err := buildSSHKeyTargets(ctx.Doc)
	if err != nil {
		return err
	}
	resolvedTargets, err := resolveSSHTargets(targetKeys)
	if err != nil {
		return err
	}

	targetUsers := sortedMapKeys(targetKeys)
	managedTargets := make([]string, 0, len(targetUsers))
	for _, user := range targetUsers {
		target := resolvedTargets[user]
		if err := writeAuthorizedKeys(target, targetKeys[user]); err != nil {
			return err
		}
		managedTargets = append(managedTargets, target.AuthorizedKeysPath)
	}
	if err := writeFileAtomic(filepath.Join(ctx.Options.StateDir, sshStateFile), []byte(sshEnabled+"\n"), 0o600); err != nil {
		return err
	}
	if err := writeSSHManagedTargets(ctx.Options.StateDir, managedTargets); err != nil {
		return err
	}
	if err := ctx.MarkModuleDone(moduleSSHKeys); err != nil {
		return err
	}
	ctx.RecordModuleApplied(moduleSSHKeys)
	return nil
}

func hasSSHConfig(doc cloudConfigDoc) bool {
	if doc.SSH != nil {
		return true
	}
	if len(doc.SSHAuthorizedKeys) > 0 {
		return true
	}
	for _, user := range doc.Users {
		if len(user.SSHAuthorizedKeys) > 0 {
			return true
		}
	}
	return false
}

func ReadSSHState(stateDir string) (enabled bool, err error) {
	if strings.TrimSpace(stateDir) == "" {
		stateDir = DefaultStateDir
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, sshStateFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		return false, err
	}
	lines := splitNonEmptyLines(raw)
	if len(lines) == 0 {
		return true, nil
	}
	if len(lines) != 1 {
		return false, fmt.Errorf("invalid ssh state format")
	}
	switch lines[0] {
	case sshEnabled:
		return true, nil
	case sshDisabled:
		return false, nil
	default:
		return false, fmt.Errorf("invalid ssh state value %q", lines[0])
	}
}

func buildSSHKeyTargets(doc cloudConfigDoc) (map[string][]string, error) {
	rawTargets := map[string][]string{}
	if len(doc.SSHAuthorizedKeys) > 0 {
		rawTargets["root"] = append(rawTargets["root"], doc.SSHAuthorizedKeys...)
	}
	for _, user := range doc.Users {
		if len(user.SSHAuthorizedKeys) == 0 {
			continue
		}
		name := strings.TrimSpace(user.Name)
		if err := validateTargetUserName(name, "users.name"); err != nil {
			return nil, err
		}
		rawTargets[name] = append(rawTargets[name], user.SSHAuthorizedKeys...)
	}

	targets := map[string][]string{}
	targetUsers := sortedMapKeys(rawTargets)
	for _, user := range targetUsers {
		seen := map[string]struct{}{}
		for i, rawKey := range rawTargets[user] {
			key, err := normalizeSSHAuthorizedKey(rawKey)
			if err != nil {
				return nil, fmt.Errorf("ssh key for %q at index %d: %w", user, i, err)
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			targets[user] = append(targets[user], key)
		}
	}
	return targets, nil
}

func resolveSSHTargets(targetKeys map[string][]string) (map[string]resolvedSSHTarget, error) {
	resolved := make(map[string]resolvedSSHTarget, len(targetKeys))
	for _, user := range sortedMapKeys(targetKeys) {
		account, err := lookupSSHUserAccount(user)
		if err != nil {
			return nil, fmt.Errorf("resolve ssh target user %q: %w", user, err)
		}
		home, err := sanitizeSSHHomeDir(account.HomeDir, user)
		if err != nil {
			return nil, err
		}
		resolved[user] = resolvedSSHTarget{
			User:               user,
			UID:                account.UID,
			GID:                account.GID,
			AuthorizedKeysPath: filepath.Join(home, ".ssh", "authorized_keys"),
		}
	}
	return resolved, nil
}

func disableSSHState(opts Options, targets map[string]resolvedSSHTarget) error {
	if err := writeFileAtomic(filepath.Join(opts.StateDir, sshStateFile), []byte(sshDisabled+"\n"), 0o600); err != nil {
		return err
	}
	managed, err := readSSHManagedTargets(opts.StateDir)
	if err != nil {
		return err
	}
	byPath := map[string]struct{}{}
	for _, path := range managed {
		byPath[path] = struct{}{}
	}
	for _, target := range targets {
		byPath[target.AuthorizedKeysPath] = struct{}{}
	}
	paths := make([]string, 0, len(byPath))
	for path := range byPath {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		if err := removeAuthorizedKeys(path); err != nil {
			return err
		}
	}
	return removeSSHManagedTargets(opts.StateDir)
}

func removeAuthorizedKeys(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		filepath.Base(path) != "authorized_keys" || filepath.Base(filepath.Dir(path)) != ".ssh" {
		return nil
	}
	home := filepath.Dir(filepath.Dir(path))
	if _, err := sanitizeSSHHomeDir(home, ""); err != nil {
		return nil
	}

	// Traverse from the filesystem root without following directory symlinks.
	// This keeps state entries and symlinked parents from escaping allowed homes.
	fd, err := syscall.Open("/", syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	for _, part := range strings.Split(strings.TrimPrefix(filepath.Dir(path), "/"), "/") {
		next, openErr := syscall.Openat(fd, part, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
		_ = syscall.Close(fd)
		if openErr != nil {
			if errors.Is(openErr, syscall.ENOENT) || errors.Is(openErr, syscall.ENOTDIR) || errors.Is(openErr, syscall.ELOOP) {
				return nil
			}
			return openErr
		}
		fd = next
	}
	defer syscall.Close(fd)
	if err := syscall.Unlinkat(fd, "authorized_keys"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func writeSSHManagedTargets(stateDir string, targets []string) error {
	targets = dedupeSorted(targets)
	if len(targets) == 0 {
		return removeSSHManagedTargets(stateDir)
	}
	return writeFileAtomic(filepath.Join(stateDir, sshTargetsFile), []byte(strings.Join(targets, "\n")+"\n"), 0o600)
}

func readSSHManagedTargets(stateDir string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(stateDir, sshTargetsFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return dedupeSorted(splitNonEmptyLines(raw)), nil
}

func removeSSHManagedTargets(stateDir string) error {
	if err := os.Remove(filepath.Join(stateDir, sshTargetsFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func writeAuthorizedKeys(target resolvedSSHTarget, keys []string) error {
	dir := filepath.Dir(target.AuthorizedKeysPath)
	if err := mkdirAllNoFollow(dir, 0o700); err != nil {
		return err
	}
	sshDir, err := openDirNoFollow(dir)
	if err != nil {
		return err
	}
	defer sshDir.Close()
	if err := syscall.Fchown(int(sshDir.Fd()), target.UID, target.GID); err != nil {
		return err
	}
	if err := syscall.Fchmod(int(sshDir.Fd()), 0o700); err != nil {
		return err
	}

	payload := []byte(strings.Join(keys, "\n") + "\n")
	if err := writeOwnedFileAtomic(target.AuthorizedKeysPath, payload, 0o600, target.UID, target.GID); err != nil {
		return fmt.Errorf("write authorized_keys for %q: %w", target.User, err)
	}
	return nil
}

func writeOwnedFileAtomic(path string, payload []byte, perm os.FileMode, uid, gid int) error {
	dir := filepath.Dir(path)
	if err := mkdirAllNoFollow(dir, 0o750); err != nil {
		return err
	}
	dirFD, err := openDirNoFollow(dir)
	if err != nil {
		return err
	}
	defer dirFD.Close()
	base := filepath.Base(path)
	tmpName, tmp, err := createTempFileNoFollow(dirFD, base, perm)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = syscall.Unlinkat(int(dirFD.Fd()), tmpName)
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
	if err := tmp.Chown(uid, gid); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := syscall.Renameat(int(dirFD.Fd()), tmpName, int(dirFD.Fd()), base); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func sanitizeSSHHomeDir(homeDir, user string) (string, error) {
	homeDir = strings.TrimSpace(homeDir)
	if homeDir == "" {
		return "", fmt.Errorf("resolve ssh target user %q: empty home directory", user)
	}
	if !filepath.IsAbs(homeDir) {
		return "", fmt.Errorf("resolve ssh target user %q: non-absolute home directory %q", user, homeDir)
	}
	cleaned := filepath.Clean(homeDir)
	for _, allowed := range allowedSSHHomePrefixes {
		allowed = strings.TrimSpace(allowed)
		if allowed == "" {
			continue
		}
		allowed = filepath.Clean(allowed)
		if cleaned == allowed || strings.HasPrefix(cleaned, allowed+"/") {
			return cleaned, nil
		}
	}
	return "", fmt.Errorf("resolve ssh target user %q: home directory %q outside allowed prefixes %v", user, cleaned, allowedSSHHomePrefixes)
}

func normalizeSSHAuthorizedKey(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("key must be non-empty")
	}
	if strings.ContainsAny(raw, "\r\n") {
		return "", errors.New("key must be single-line")
	}
	parts := strings.Fields(raw)
	if len(parts) < 2 {
		return "", errors.New("unsupported key form")
	}
	if !isSupportedSSHKeyType(parts[0]) {
		return "", fmt.Errorf("unsupported key type %q", parts[0])
	}
	if _, err := base64.StdEncoding.DecodeString(parts[1]); err != nil {
		return "", errors.New("invalid key payload")
	}
	normalized := parts[0] + " " + parts[1]
	if len(parts) > 2 {
		normalized += " " + strings.Join(parts[2:], " ")
	}
	return normalized, nil
}

func isSupportedSSHKeyType(keyType string) bool {
	return strings.HasPrefix(keyType, "ssh-") ||
		strings.HasPrefix(keyType, "ecdsa-sha2-") ||
		strings.HasPrefix(keyType, "sk-ssh-") ||
		strings.HasPrefix(keyType, "sk-ecdsa-")
}

func lookupSSHUserFromPasswd(name string) (sshUserAccount, error) {
	raw, err := os.ReadFile(sshPasswdPath)
	if err != nil {
		return sshUserAccount{}, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 7 || parts[0] != name {
			continue
		}
		uid, err := strconv.Atoi(parts[2])
		if err != nil {
			return sshUserAccount{}, fmt.Errorf("parse uid for %q: %w", name, err)
		}
		gid, err := strconv.Atoi(parts[3])
		if err != nil {
			return sshUserAccount{}, fmt.Errorf("parse gid for %q: %w", name, err)
		}
		return sshUserAccount{
			Name:    parts[0],
			UID:     uid,
			GID:     gid,
			HomeDir: parts[5],
		}, nil
	}
	return sshUserAccount{}, fmt.Errorf("user not found")
}

func dedupeSorted(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	sort.Strings(values)
	out := values[:0]
	for _, v := range values {
		if len(out) > 0 && out[len(out)-1] == v {
			continue
		}
		out = append(out, v)
	}
	return out
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
