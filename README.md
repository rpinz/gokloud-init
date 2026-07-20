# gokloud-init

`github.com/rpinz/gokloud-init` provides a minimal NoCloud cloud-config bootstrap
for gokrazy images.

Current wrapper binaries:

- `cmd/gokloud-init-dhcp`
- `cmd/gokloud-init-ntp`

## `gokloud-init-dhcp` behavior

1. Detect NoCloud seed data from `/perm/cloud-init`, optional CIDATA directory,
   common mounted CIDATA paths, or `/dev/disk/by-label/CIDATA`.
2. Parse a restricted cloud-config subset from `user-data` and apply modules:
   - `write_files` (paths restricted to `/perm`, `/run`, `/tmp`)
   - `hostname` / `fqdn`
   - `ntp` (persisted server state for `gokloud-init-ntp`)
3. Parse cloud-init network v2 (`dhcp4` or static IPv4 addressing).
4. If `/perm/network/mode` is missing, write deterministic network defaults:
   - `dhcp`, or
   - `static` plus `/perm/network/static-dhcp-lease.json`
5. `exec` into the gokrazy `dhcp` binary with arguments derived from the
   resulting mode.

Existing `/perm/network/mode` is treated as operator-owned state and is not
overwritten.

Cloud-config module state is stored under `/perm/cloud-init/state` to provide
once-per-instance behavior for supported modules.

## `gokloud-init-ntp` behavior

1. Read persisted NTP state from `/perm/cloud-init/state/ntp-servers`.
2. If cloud-init requested `ntp.enabled: false`, exit with status `125` to
   disable supervision startup.
3. Otherwise `exec` into the gokrazy `ntp` binary, using persisted server list
   when present.

## Appliance subset guardrails

- No shell command modules (`bootcmd` / `runcmd`) are implemented.
- `write_files` only supports writable appliance paths (`/perm`, `/run`, `/tmp`).
- Unsupported/unsafe inputs return explicit errors instead of being silently
  ignored.
