package cloudinit

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestApplyResetsModuleStateWhenInstanceIDChanges(t *testing.T) {
	root := t.TempDir()
	seedDir := filepath.Join(root, "seed")
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "meta-data"), []byte("instance-id: new-instance\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte("#cloud-config\nntp:\n  servers: [new.pool.example]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		instanceIDFile: "old-instance\n",
		ntpStateFile:   "old.pool.example\n",
		sshStateFile:   sshDisabled + "\n",
	} {
		if err := os.WriteFile(filepath.Join(stateDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := markModuleDone(Options{StateDir: stateDir}, moduleNTP); err != nil {
		t.Fatal(err)
	}
	if err := markModuleDone(Options{StateDir: stateDir}, modulePowerState); err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(Options{
		SeedDir:          seedDir,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	servers, disabled, err := ReadNTPState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(servers, []string{"new.pool.example"}) || disabled {
		t.Fatalf("ReadNTPState() = %v, %t; want new server and enabled", servers, disabled)
	}
	if _, err := os.Stat(filepath.Join(stateDir, instanceIDFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(moduleMarkerPath(Options{StateDir: stateDir}, modulePowerState)); !os.IsNotExist(err) {
		t.Fatalf("old power-state marker exists after instance reset: %v", err)
	}
	enabled, err := ReadSSHState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if !enabled {
		t.Fatal("SSH remained disabled after stale per-instance state was cleared")
	}
}

func TestApplyPreservesModuleStateForSameInstanceID(t *testing.T) {
	root := t.TempDir()
	seedDir := filepath.Join(root, "seed")
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "meta-data"), []byte("instance-id: same-instance\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "user-data"), []byte("#cloud-config\nntp:\n  servers: [new.pool.example]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, instanceIDFile), []byte("same-instance\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, ntpStateFile), []byte("old.pool.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := markModuleDone(Options{StateDir: stateDir}, moduleNTP); err != nil {
		t.Fatal(err)
	}

	if _, err := Apply(Options{
		SeedDir:          seedDir,
		CIDATADevicePath: filepath.Join(root, "missing-cidata"),
		StateDir:         stateDir,
	}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	servers, _, err := ReadNTPState(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(servers, []string{"old.pool.example"}) {
		t.Fatalf("ReadNTPState() = %v, want prior state retained for same instance", servers)
	}
}
