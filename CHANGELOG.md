# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]

### Added
- New `internal/cloudinit` package to apply an appliance-safe cloud-config subset from NoCloud `user-data`:
  - `write_files` (restricted to `/perm`, `/run`, `/tmp`)
  - `hostname` / `fqdn`
  - `ntp`
- Persistent cloud-init module state under `/perm/cloud-init/state` for once-per-instance behavior.
- New `cmd/gokloud-init-ntp` wrapper to read persisted NTP state and `exec` into gokrazy `ntp`.
- Tests for cloud-config parsing/application and persisted state behavior in `internal/cloudinit/apply_test.go`.

### Changed
- `cmd/gokloud-init-dhcp` now applies supported cloud-config modules before existing network bootstrap behavior and adds `-cloud_state_dir`.
- `internal/netbootstrap` now exports seed discovery via `DiscoverSeed` and `Seed.Close` for reuse.
- `README.md` updated to document supported modules, wrappers, and appliance guardrails.
