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
		ntpBinary = flag.String("ntp_bin", "ntp", "ntp executable name/path")
	)
	flag.Parse()

	if err := cloudinit.ApplyTimezoneFromState(*stateDir); err != nil {
		log.Fatalf("apply persisted timezone: %v", err)
	}

	args, disabled, err := resolveNTPExecArgs(*stateDir, flag.Args())
	if err != nil {
		log.Fatalf("resolve ntp startup state: %v", err)
	}
	if disabled {
		log.Printf("cloud-init ntp.enabled=false requested; exiting without starting ntp")
		os.Exit(125)
	}

	path, err := exec.LookPath(*ntpBinary)
	if err != nil {
		log.Fatalf("resolve ntp binary %q: %v", *ntpBinary, err)
	}
	if err := syscall.Exec(path, append([]string{path}, args...), os.Environ()); err != nil {
		log.Fatalf("exec %s: %v", path, err)
	}
}

func resolveNTPExecArgs(stateDir string, cliArgs []string) (args []string, disabled bool, err error) {
	servers, disabled, err := cloudinit.ReadNTPState(stateDir)
	if err != nil {
		return nil, false, err
	}
	if disabled {
		return nil, true, nil
	}
	args = append([]string{}, cliArgs...)
	if len(servers) > 0 {
		args = servers
	}
	return args, disabled, nil
}
