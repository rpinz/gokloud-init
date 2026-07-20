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

	args := flag.Args()
	servers, disabled, err := cloudinit.ReadNTPState(*stateDir)
	if err != nil {
		log.Fatalf("read ntp cloud-init state: %v", err)
	}
	if disabled {
		log.Printf("cloud-init ntp.enabled=false requested; exiting without starting ntp")
		os.Exit(125)
	}
	if len(servers) > 0 {
		args = servers
	}

	path, err := exec.LookPath(*ntpBinary)
	if err != nil {
		log.Fatalf("resolve ntp binary %q: %v", *ntpBinary, err)
	}
	if err := syscall.Exec(path, append([]string{path}, args...), os.Environ()); err != nil {
		log.Fatalf("exec %s: %v", path, err)
	}
}
