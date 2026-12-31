package main

import (
	"flag"
	"log"
	"os"
	"os/exec"
	"syscall"

	"github.com/rpinz/gokloud-init/internal/cloudinit"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	var (
		stateDir  = flag.String("cloud_state_dir", cloudinit.DefaultStateDir, "path to persisted cloud-init module state")
		sshBinary = flag.String("ssh_bin", "dropbear", "ssh daemon executable name/path")
	)
	flag.Parse()

	if err := cloudinit.ApplyTimezoneFromState(*stateDir); err != nil {
		log.Fatalf("apply persisted timezone: %v", err)
	}

	disabled, err := sshStartupDisabled(*stateDir)
	if err != nil {
		log.Fatalf("resolve ssh startup state: %v", err)
	}
	if disabled {
		log.Printf("cloud-init ssh.enabled=false requested; exiting without starting ssh daemon")
		os.Exit(125)
	}

	path, err := exec.LookPath(*sshBinary)
	if err != nil {
		log.Fatalf("resolve ssh binary %q: %v", *sshBinary, err)
	}
	if err := syscall.Exec(path, append([]string{path}, flag.Args()...), os.Environ()); err != nil {
		log.Fatalf("exec %s: %v", path, err)
	}
}

func sshStartupDisabled(stateDir string) (bool, error) {
	enabled, err := cloudinit.ReadSSHState(stateDir)
	if err != nil {
		return false, err
	}
	return !enabled, nil
}
