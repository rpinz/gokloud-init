package cloudinit

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestApplySSHKeysForExistingUsers(t *testing.T) {
	root := t.TempDir()
	seedDir := filepath.Join(root, "seed")
	stateDir := filepath.Join(root, "state")
	permDir := filepath.Join(root, "perm")
	rootHome := filepath.Join(permDir, "home", "root")
	appHome := filepath.Join(permDir, "home", "app")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(seedDir): %v", err)
	}
	if err := os.MkdirAll(rootHome, 0o755); err != nil {
		t.Fatalf("MkdirAll(rootHome): %v", err)
	}
	if err := os.MkdirAll(appHome, 0o755); err != nil {
		t.Fatalf("MkdirAll(appHome): %v", err)
	}

	keyTop := "ssh-ed25519 " + base64.StdEncoding.EncodeToString([]byte("root-top"))
	keyShared := "ssh-rsa " + base64.StdEncoding.EncodeToString([]byte("shared"))
	userData := `#cloud-config
ssh:
  enabled: true
ssh_authorized_keys:
  - ` + keyTop + ` root@example
  - "   ` + keyTop + `   root@example   "
users:
  - name: root
    ssh_authorized_keys:
      - ` + keyShared + ` root-extra
  - name: app
    ssh_authorized_keys:
      - ` + keyShared + ` app@example
      - " ` + keyShared + `   app@example "
`
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	prevAllowed := allowedSSHHomePrefixes
	allowedSSHHomePrefixes = []string{permDir}
	t.Cleanup(func() {
		allowedSSHHomePrefixes = prevAllowed
	})

	prevLookup := lookupSSHUserAccount
	lookupSSHUserAccount = func(name string) (sshUserAccount, error) {
		switch name {
		case "root":
			return sshUserAccount{Name: "root", UID: os.Getuid(), GID: os.Getgid(), HomeDir: rootHome}, nil
		case "app":
			return sshUserAccount{Name: "app", UID: os.Getuid(), GID: os.Getgid(), HomeDir: appHome}, nil
		default:
			return sshUserAccount{}, errors.New("not found")
		}
	}
	t.Cleanup(func() {
		lookupSSHUserAccount = prevLookup
	})

	opts := Options{
		SeedDir:          seedDir,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	}
	result, err := Apply(opts)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got := strings.Join(result.ModulesApplied, ","); got != moduleSSHKeys {
		t.Fatalf("ModulesApplied = %q, want %q", got, moduleSSHKeys)
	}

	rootPath := filepath.Join(rootHome, ".ssh", "authorized_keys")
	appPath := filepath.Join(appHome, ".ssh", "authorized_keys")
	rootKeysRaw, err := os.ReadFile(rootPath)
	if err != nil {
		t.Fatalf("ReadFile(root authorized_keys): %v", err)
	}
	appKeysRaw, err := os.ReadFile(appPath)
	if err != nil {
		t.Fatalf("ReadFile(app authorized_keys): %v", err)
	}
	if got, want := string(rootKeysRaw), keyTop+" root@example\n"+keyShared+" root-extra\n"; got != want {
		t.Fatalf("root authorized_keys = %q, want %q", got, want)
	}
	if got, want := string(appKeysRaw), keyShared+" app@example\n"; got != want {
		t.Fatalf("app authorized_keys = %q, want %q", got, want)
	}

	info, err := os.Stat(rootPath)
	if err != nil {
		t.Fatalf("Stat(root authorized_keys): %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("root authorized_keys mode = %#o, want 0600", info.Mode().Perm())
	}
	info, err = os.Stat(filepath.Dir(rootPath))
	if err != nil {
		t.Fatalf("Stat(root .ssh dir): %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("root .ssh mode = %#o, want 0700", info.Mode().Perm())
	}

	enabled, err := ReadSSHState(stateDir)
	if err != nil {
		t.Fatalf("ReadSSHState(enabled) error = %v", err)
	}
	if !enabled {
		t.Fatalf("ReadSSHState(enabled) = false, want true")
	}
	targets, err := readSSHManagedTargets(stateDir)
	if err != nil {
		t.Fatalf("readSSHManagedTargets() error = %v", err)
	}
	wantTargets := []string{appPath, rootPath}
	if !reflect.DeepEqual(targets, wantTargets) {
		t.Fatalf("managed targets = %v, want %v", targets, wantTargets)
	}

	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte(strings.Replace(userData, keyTop, keyShared, 1)), 0o600); err != nil {
		t.Fatalf("WriteFile(updated user-data): %v", err)
	}
	result, err = Apply(opts)
	if err != nil {
		t.Fatalf("Apply() second run error = %v", err)
	}
	if len(result.ModulesApplied) != 0 {
		t.Fatalf("second run ModulesApplied = %v, want none", result.ModulesApplied)
	}
	rootKeysRawAfter, err := os.ReadFile(rootPath)
	if err != nil {
		t.Fatalf("ReadFile(root authorized_keys after second run): %v", err)
	}
	if string(rootKeysRawAfter) != string(rootKeysRaw) {
		t.Fatalf("root authorized_keys changed on second run")
	}
}

func TestApplySSHDisablePersistsStateAndRemovesManagedKeys(t *testing.T) {
	root := t.TempDir()
	seedDir := filepath.Join(root, "seed")
	stateDir := filepath.Join(root, "state")
	permDir := filepath.Join(root, "perm")
	rootHome := filepath.Join(permDir, "home", "root")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(seedDir): %v", err)
	}
	if err := os.MkdirAll(rootHome, 0o755); err != nil {
		t.Fatalf("MkdirAll(rootHome): %v", err)
	}
	userData := `#cloud-config
ssh:
  enabled: false
ssh_authorized_keys:
  - ssh-ed25519 ` + base64.StdEncoding.EncodeToString([]byte("unused")) + ` root@example
`
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	managedPath := filepath.Join(rootHome, ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(managedPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(.ssh): %v", err)
	}
	if err := os.WriteFile(managedPath, []byte("stale\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(managedPath): %v", err)
	}
	if err := writeFileAtomic(filepath.Join(stateDir, sshTargetsFile), []byte(managedPath+"\n"), 0o600); err != nil {
		t.Fatalf("write ssh target state: %v", err)
	}

	prevAllowed := allowedSSHHomePrefixes
	allowedSSHHomePrefixes = []string{permDir}
	t.Cleanup(func() {
		allowedSSHHomePrefixes = prevAllowed
	})

	prevLookup := lookupSSHUserAccount
	lookupSSHUserAccount = func(name string) (sshUserAccount, error) {
		if name != "root" {
			return sshUserAccount{}, errors.New("not found")
		}
		return sshUserAccount{Name: "root", UID: os.Getuid(), GID: os.Getgid(), HomeDir: rootHome}, nil
	}
	t.Cleanup(func() {
		lookupSSHUserAccount = prevLookup
	})

	result, err := Apply(Options{
		SeedDir:          seedDir,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got := strings.Join(result.ModulesApplied, ","); got != moduleSSHKeys {
		t.Fatalf("ModulesApplied = %q, want %q", got, moduleSSHKeys)
	}

	if _, err := os.Stat(managedPath); !os.IsNotExist(err) {
		t.Fatalf("authorized_keys still exists or stat error unexpected: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, sshTargetsFile)); !os.IsNotExist(err) {
		t.Fatalf("ssh target state exists or stat error unexpected: %v", err)
	}
	enabled, err := ReadSSHState(stateDir)
	if err != nil {
		t.Fatalf("ReadSSHState(disabled) error = %v", err)
	}
	if enabled {
		t.Fatalf("ReadSSHState(disabled) = true, want false")
	}
}

func TestApplySSHRejectsUnknownTargetUser(t *testing.T) {
	root := t.TempDir()
	seedDir := filepath.Join(root, "seed")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(seedDir): %v", err)
	}
	userData := `#cloud-config
users:
  - name: unknown
    ssh_authorized_keys:
      - ssh-ed25519 ` + base64.StdEncoding.EncodeToString([]byte("unknown")) + ` test@example
`
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	prevLookup := lookupSSHUserAccount
	lookupSSHUserAccount = func(name string) (sshUserAccount, error) {
		return sshUserAccount{}, errors.New("not found")
	}
	t.Cleanup(func() {
		lookupSSHUserAccount = prevLookup
	})

	_, err := Apply(Options{
		SeedDir:          seedDir,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         filepath.Join(root, "state"),
	})
	if err == nil {
		t.Fatalf("Apply() error = nil, want unknown user error")
	}
	if !strings.Contains(err.Error(), `resolve ssh target user "unknown"`) {
		t.Fatalf("Apply() error = %v, want user resolution error", err)
	}
}

func TestApplySSHDisableWithoutTargetsSkipsUserResolution(t *testing.T) {
	root := t.TempDir()
	seedDir := filepath.Join(root, "seed")
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(seedDir): %v", err)
	}
	userData := `#cloud-config
ssh:
  enabled: false
`
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	managedPath := filepath.Join(root, "managed", ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(managedPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(managedPath): %v", err)
	}
	if err := os.WriteFile(managedPath, []byte("stale\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(managedPath): %v", err)
	}
	if err := writeFileAtomic(filepath.Join(stateDir, sshTargetsFile), []byte(managedPath+"\n"), 0o600); err != nil {
		t.Fatalf("write ssh target state: %v", err)
	}

	prevAllowed := allowedSSHHomePrefixes
	allowedSSHHomePrefixes = []string{root}
	t.Cleanup(func() {
		allowedSSHHomePrefixes = prevAllowed
	})

	lookupCalls := 0
	prevLookup := lookupSSHUserAccount
	lookupSSHUserAccount = func(name string) (sshUserAccount, error) {
		lookupCalls++
		return sshUserAccount{}, errors.New("unexpected lookup")
	}
	t.Cleanup(func() {
		lookupSSHUserAccount = prevLookup
	})

	result, err := Apply(Options{
		SeedDir:          seedDir,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got := strings.Join(result.ModulesApplied, ","); got != moduleSSHKeys {
		t.Fatalf("ModulesApplied = %q, want %q", got, moduleSSHKeys)
	}
	if lookupCalls != 0 {
		t.Fatalf("lookupSSHUserAccount calls = %d, want 0", lookupCalls)
	}
	if _, err := os.Stat(managedPath); !os.IsNotExist(err) {
		t.Fatalf("managed key path still exists or stat error unexpected: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, sshTargetsFile)); !os.IsNotExist(err) {
		t.Fatalf("ssh target state exists or stat error unexpected: %v", err)
	}
	enabled, err := ReadSSHState(stateDir)
	if err != nil {
		t.Fatalf("ReadSSHState() error = %v", err)
	}
	if enabled {
		t.Fatalf("ReadSSHState() = enabled, want disabled")
	}
}

func TestApplySSHDisableStillDisablesWithInvalidKey(t *testing.T) {
	root := t.TempDir()
	seedDir := filepath.Join(root, "seed")
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userData := `#cloud-config
ssh:
  enabled: false
ssh_authorized_keys:
  - not-a-valid-key
`
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Apply(Options{
		SeedDir:          seedDir,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	})
	if err == nil || !strings.Contains(err.Error(), "key") {
		t.Fatalf("Apply() error = %v, want invalid key error after disabling SSH", err)
	}
	enabled, err := ReadSSHState(stateDir)
	if err != nil {
		t.Fatalf("ReadSSHState() error = %v", err)
	}
	if enabled {
		t.Fatal("ReadSSHState() = enabled, want disabled despite invalid key")
	}
}

func TestApplySSHDisableRejectsInjectedTargets(t *testing.T) {
	root := t.TempDir()
	allowed := filepath.Join(root, "perm")
	stateDir := filepath.Join(allowed, "state")
	seedDir := filepath.Join(root, "seed")
	valid := filepath.Join(allowed, "home", ".ssh", "authorized_keys")
	external := filepath.Join(root, "etc", "sudoers")
	externalKeys := filepath.Join(root, "outside", ".ssh", "authorized_keys")
	sibling := filepath.Join(root, "perm-other", ".ssh", "authorized_keys")
	wrongName := filepath.Join(allowed, "home", ".ssh", "other")
	for _, path := range []string{valid, external, externalKeys, sibling, wrongName} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("preserve"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "outside"), filepath.Join(allowed, "link")); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(allowed, "link", ".ssh", "authorized_keys")
	traversal := allowed + "/../outside/.ssh/authorized_keys"
	data := fmt.Sprintf(`#cloud-config
write_files:
  - path: %s
    content: |
      %s
      %s
      %s
      %s
      %s
      %s
      %s
ssh:
  enabled: false
`, filepath.Join(stateDir, sshTargetsFile), valid, external, externalKeys, sibling, wrongName, linked, traversal)
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	prevHomes, prevWrites := allowedSSHHomePrefixes, allowedWritePrefixes
	allowedSSHHomePrefixes, allowedWritePrefixes = []string{allowed}, []string{allowed}
	t.Cleanup(func() {
		allowedSSHHomePrefixes, allowedWritePrefixes = prevHomes, prevWrites
	})

	_, err := Apply(Options{SeedDir: seedDir, CIDATADevicePath: filepath.Join(root, "missing"), StateDir: stateDir})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if _, err := os.Lstat(valid); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("valid target still exists or stat failed: %v", err)
	}
	for _, path := range []string{external, externalKeys, sibling, wrongName} {
		content, err := os.ReadFile(path)
		if err != nil || string(content) != "preserve" {
			t.Errorf("injected target %q changed: content %q, error %v", path, content, err)
		}
	}
}

func TestApplySSHRejectsSymlinkedSSHDirectory(t *testing.T) {
	root := t.TempDir()
	seedDir := filepath.Join(root, "seed")
	stateDir := filepath.Join(root, "state")
	permDir := filepath.Join(root, "perm")
	rootHome := filepath.Join(permDir, "home", "root")
	outsideSSHDir := filepath.Join(root, "outside", ".ssh")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rootHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideSSHDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideKeys := filepath.Join(outsideSSHDir, "authorized_keys")
	if err := os.WriteFile(outsideKeys, []byte("preserve\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSSHDir, filepath.Join(rootHome, ".ssh")); err != nil {
		t.Fatal(err)
	}
	userData := `#cloud-config
ssh:
  enabled: true
ssh_authorized_keys:
  - ssh-ed25519 ` + base64.StdEncoding.EncodeToString([]byte("test-key")) + ` root@example
`
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatal(err)
	}

	prevAllowed := allowedSSHHomePrefixes
	allowedSSHHomePrefixes = []string{permDir}
	t.Cleanup(func() {
		allowedSSHHomePrefixes = prevAllowed
	})
	prevLookup := lookupSSHUserAccount
	lookupSSHUserAccount = func(name string) (sshUserAccount, error) {
		return sshUserAccount{Name: name, UID: os.Getuid(), GID: os.Getgid(), HomeDir: rootHome}, nil
	}
	t.Cleanup(func() {
		lookupSSHUserAccount = prevLookup
	})

	_, err := Apply(Options{
		SeedDir:          seedDir,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	})
	if err == nil {
		t.Fatal("Apply() error = nil, want symlinked .ssh rejection")
	}
	content, err := os.ReadFile(outsideKeys)
	if err != nil {
		t.Fatalf("ReadFile(outside authorized_keys): %v", err)
	}
	if string(content) != "preserve\n" {
		t.Fatalf("outside authorized_keys = %q, want unchanged", content)
	}
}

func TestApplySSHRejectsTargetHomeOutsideAllowedPrefixes(t *testing.T) {
	root := t.TempDir()
	seedDir := filepath.Join(root, "seed")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(seedDir): %v", err)
	}
	userData := `#cloud-config
users:
  - name: app
    ssh_authorized_keys:
      - ssh-ed25519 ` + base64.StdEncoding.EncodeToString([]byte("app-key")) + ` app@example
`
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte(userData), 0o600); err != nil {
		t.Fatalf("WriteFile(user-data): %v", err)
	}

	prevLookup := lookupSSHUserAccount
	lookupSSHUserAccount = func(name string) (sshUserAccount, error) {
		return sshUserAccount{Name: name, UID: 1000, GID: 1000, HomeDir: "/home/" + name}, nil
	}
	t.Cleanup(func() {
		lookupSSHUserAccount = prevLookup
	})

	_, err := Apply(Options{
		SeedDir:          seedDir,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         filepath.Join(root, "state"),
	})
	if err == nil {
		t.Fatalf("Apply() error = nil, want unsafe home directory rejection")
	}
	if !strings.Contains(err.Error(), `outside allowed prefixes`) {
		t.Fatalf("Apply() error = %v, want allowed-prefix rejection", err)
	}
}

func TestReadSSHStateDefaultsAndValidation(t *testing.T) {
	root := t.TempDir()

	enabled, err := ReadSSHState(root)
	if err != nil {
		t.Fatalf("ReadSSHState(missing) error = %v", err)
	}
	if !enabled {
		t.Fatalf("ReadSSHState(missing) = false, want true")
	}

	if err := os.WriteFile(filepath.Join(root, sshStateFile), []byte("broken\nstate\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(invalid state): %v", err)
	}
	_, err = ReadSSHState(root)
	if err == nil || !strings.Contains(err.Error(), "invalid ssh state format") {
		t.Fatalf("ReadSSHState(invalid format) error = %v, want format error", err)
	}
}
