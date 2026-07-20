package cloudinit

import "syscall"

const (
	DefaultStateDir  = "/perm/cloud-init/state"
	ntpStateFile     = "ntp-servers"
	mountsStateFile  = "mounts.fstab"
	storageStateFile = "storage-bootstrap.json"
	sshStateFile     = "ssh-state"
	sshTargetsFile   = "ssh-targets"
	hostnameFile     = "hostname"
	timezoneFile     = "timezone"
	caCertsStateDir  = "ca-certs"
	caCertsModeFile  = "remove-defaults"
	caCertsPEMFile   = "trusted.pem"
	lockFile         = ".lock"
	moduleStorage    = "storage"
	moduleWriteFile  = "write_files"
	moduleHostname   = "hostname"
	moduleNTP        = "ntp"
	moduleMounts     = "mounts"
	moduleSSHKeys    = "ssh_keys"
	moduleTimezone   = "timezone"
	moduleCACerts    = "ca_certs"
	modulePowerState = "power_state_change"
	ntpDisabled      = "__disabled__"
	sshDisabled      = "__disabled__"
	sshEnabled       = "__enabled__"
)

var allowedWritePrefixes = []string{"/perm", "/run", "/tmp"}
var allowedMountPrefixes = []string{"/perm", "/run", "/tmp"}
var allowedSSHHomePrefixes = []string{"/perm"}

var setHostname = syscall.Sethostname

type Options struct {
	SeedDir          string
	CIDATADir        string
	CIDATADevicePath string
	StateDir         string
}

type Result struct {
	Source         string
	ModulesApplied []string
}

type cloudConfigDoc struct {
	Hostname           string          `yaml:"hostname"`
	FQDN               string          `yaml:"fqdn"`
	PreferFQDN         *bool           `yaml:"prefer_fqdn_over_hostname"`
	PreserveHostname   *bool           `yaml:"preserve_hostname"`
	CreateHostnameFile *bool           `yaml:"create_hostname_file"`
	WriteFiles         []writeFileItem `yaml:"write_files"`
	NTP                *ntpConfig      `yaml:"ntp"`
	SSH                *sshConfig      `yaml:"ssh"`
	SSHAuthorizedKeys  []string        `yaml:"ssh_authorized_keys"`
	Users              []userKeyTarget `yaml:"users"`
	Storage            *storageConfig  `yaml:"storage"`
	Mounts             [][]any         `yaml:"mounts"`
	Timezone           string          `yaml:"timezone"`
	CACerts            *caCertsConfig  `yaml:"ca_certs"`
	PowerStateChange   *powerStateSpec `yaml:"power_state_change"`
}

type writeFileItem struct {
	Path        string `yaml:"path"`
	Content     string `yaml:"content"`
	Encoding    string `yaml:"encoding"`
	Permissions string `yaml:"permissions"`
	Owner       string `yaml:"owner"`
	Append      bool   `yaml:"append"`
	Defer       bool   `yaml:"defer"`
}

type ntpConfig struct {
	Enabled *bool    `yaml:"enabled"`
	Pools   []string `yaml:"pools"`
	Servers []string `yaml:"servers"`
}

type sshConfig struct {
	Enabled *bool `yaml:"enabled"`
}

type userKeyTarget struct {
	Name              string   `yaml:"name"`
	SSHAuthorizedKeys []string `yaml:"ssh_authorized_keys"`
}

type storageConfig struct {
	Version int                 `yaml:"version"`
	Config  []storageConfigItem `yaml:"config"`
}

type storageConfigItem struct {
	ID      string `yaml:"id"`
	Type    string `yaml:"type"`
	Path    string `yaml:"path"`
	Device  string `yaml:"device"`
	Volume  string `yaml:"volume"`
	FSType  string `yaml:"fstype"`
	Label   string `yaml:"label"`
	Options string `yaml:"options"`
}

type caCertsConfig struct {
	RemoveDefaults *bool    `yaml:"remove_defaults"`
	Trusted        []string `yaml:"trusted"`
}

type powerStateSpec struct {
	Mode    string `yaml:"mode"`
	Timeout *int   `yaml:"timeout"`
	Delay   any    `yaml:"delay"`
}
