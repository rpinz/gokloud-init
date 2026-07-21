# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]

### Added
- New `internal/cloudinit` engine for an appliance-safe NoCloud `user-data` subset:
  - `storage` (`version: 1`) with disk+format orchestration only (stable `/dev/disk/by-*` targets, `ext4`, optional label, first-boot marker behavior).
  - `mounts` with allowlisted options and target restrictions to `/perm`, `/run`, `/tmp`.
  - `write_files` with path restrictions to `/perm`, `/run`, `/tmp`, root-only ownership, and encoding support (`text/plain`, `base64`, `gzip`, `gzip+b64` forms).
  - SSH material/state controls: `ssh_authorized_keys`, `users[*].ssh_authorized_keys`, and `ssh.enabled`.
  - Host identity and locality controls: `hostname`, `fqdn`, `prefer_fqdn_over_hostname`, `preserve_hostname`, `timezone`.
  - Service/runtime state persistence for `ntp`, `ca_certs`, and final-stage `power_state_change`.
- Persistent cloud-init state under `/perm/cloud-init/state` (`modules/*.done` plus module state artifacts) for deterministic once-per-instance behavior.
- New `cmd/gokloud-init-ntp` wrapper to consume persisted NTP state, exit `125` on disabled sentinel, and otherwise `exec` gokrazy `ntp`.
- New `cmd/gokloud-init-ssh` wrapper to consume persisted SSH state, exit `125` when disabled, and otherwise `exec` configured SSH daemon.
- Tests for cloud-config parsing/application and persisted state behavior in `internal/cloudinit/apply_test.go`.
- Wrapper-level tests for DHCP argument resolution and NTP/SSH startup state handling.

### Changed
- `cmd/gokloud-init-dhcp` now applies supported cloud-config modules before existing network bootstrap behavior and adds `-cloud_state_dir`.
- `cmd/gokloud-init-dhcp` now supports `-seed_network_authoritative` so seed
  network config can overwrite existing `/perm/network/mode` and static lease.
- `internal/netbootstrap` now exports seed discovery via `DiscoverSeed` and `Seed.Close` for reuse.
- `README.md` now documents the full supported key surface, appliance-safe subset boundaries, SSH state semantics, wrapper wiring, and operational caveats.
- Hardened `write_files` path validation to reject symlink escapes that would resolve outside allowed appliance roots.
- Hardened storage seed-media protection to reject CIDATA-labeled targets regardless of path alias.
- Tightened network static parsing so `gateway4` and nameserver entries are IPv4-only.
- CIDATA seed discovery now also checks lowercase mounted paths and default device fallbacks (`/dev/disk/by-label/cidata`, `/dev/sr0`, `/dev/cdrom`) when default CIDATA device path is used.
- `gokloud-init-dhcp` now fails safe to DHCP when static mode is resolved but static lease content is missing, empty, malformed, or missing required IPv4 fields at startup.
- `gokloud-init-dhcp` now continues network bootstrap when cloud-config module validation fails, preventing malformed non-network cloud-config sections from blocking network startup.
- CIDATA device discovery now scans optical-node patterns (`/dev/sr*`, `/dev/cdrom*`) in addition to default CIDATA label/device fallbacks.
- `internal/netbootstrap` now supports cloud-init network config `version: 1`
  (physical interface dhcp/static subnets with IPv4 address/netmask/gateway and
  dns_nameservers) in addition to existing v2 support.
- Cloud-config parser now accepts `users: [default, ...]` form and keeps
  processing mapped user entries used for SSH key targets.
- `internal/netbootstrap` static v1 parsing now accepts CIDR address forms and
  prefix netmask forms in addition to dotted netmask notation, with mismatch
  validation when both CIDR and netmask are supplied.
- `cmd/gokloud-init-dhcp` now converts persisted static lease JSON into
  `gokrazy/cmd/dhcp` static input encoding, fixing static apply failures caused
  by netmask JSON encoding mismatch.
- `cmd/gokloud-init-dhcp` now validates static apply as an explicit step and
  falls back to DHCP when static apply exits non-success or times out.
- `cmd/gokloud-init-dhcp` now falls back from requested interface `eth0` to the
  first non-loopback interface when requested interface is not present.
