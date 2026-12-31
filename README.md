# gokloud-init

`github.com/rpinz/gokloud-init` provides appliance-focused NoCloud bootstrap for
gokrazy images.

Wrapper binaries:

- `cmd/gokloud-init-dhcp`
- `cmd/gokloud-init-ntp`
- `cmd/gokloud-init-ssh`

## `gokloud-init-dhcp` behavior

1. Discover seed data from `/perm/cloud-init`, optional `-cidata_dir`, common
   mounted CIDATA paths, or `-cidata_device` (`/dev/disk/by-label/CIDATA`, with
   lowercase-label fallback to `/dev/disk/by-label/cidata` and CD-ROM fallbacks
   `/dev/sr0` and `/dev/cdrom`, plus optical-node scan `/dev/sr*`/`/dev/cdrom*`).
2. Apply supported cloud-config modules from `user-data`.
3. Resolve network mode from cloud-init network v2.
4. `exec` into the gokrazy `dhcp` binary with resolved args.

`/perm/network/mode` is treated as operator-owned state. If it exists,
`gokloud-init-dhcp` does not overwrite it.

Set `-seed_network_authoritative=true` to make cloud-init network config
authoritative whenever seed network data is present (existing mode/lease are
updated to match seed values).

### Supported cloud-config modules and boundaries

Only the keys below are acted on.

| Module/key family | Supported keys/forms | Appliance-safe boundary |
| --- | --- | --- |
| `storage` | `version: 1`, `config` with `disk` (`id`,`path`) + `format` (`id`,`volume`,`fstype`,`label`) | Formats only `ext4` on stable `/dev/disk/by-*` paths, refuses CIDATA labels/paths, never repartitions, and refuses conflicting existing FS/label. |
| `mounts` | List entries `[source,target,fstype,options,freq,passno]` (2..6 fields) | Applies mounts at runtime; target must be under `/perm`, `/run`, or `/tmp`; options are allowlisted; `nosuid,nodev,nofail` are enforced. A configured mounted target cannot be changed or removed until it is unmounted. |
| `write_files` | `path`,`content`,`encoding`,`permissions`,`owner`,`append`,`defer` | Path must be under `/perm`, `/run`, or `/tmp`, and the resolved target must remain under those roots (symlink escape is rejected); owner must be root (`root:root`/`0:0`/empty). |
| `ssh_authorized_keys`, `users[*].ssh_authorized_keys`, `ssh.enabled` | Top-level keys target `root`; `users` mapping entries require `name` and existing account (`users: - default` is accepted as passthrough) | No user creation. User homes must resolve under `/perm`. Manages only cloud-init-owned `authorized_keys`. |
| `hostname`,`fqdn`,`prefer_fqdn_over_hostname`,`preserve_hostname`,`create_hostname_file` | Hostname/FQDN selection and persistence | `preserve_hostname: true` skips setting hostname. `create_hostname_file` is accepted for compatibility but no separate host file is created. |
| `timezone` | IANA timezone string | Validated via tz database; persisted and reapplied on each wrapper run. |
| `ntp` | `enabled`,`pools`,`servers` | Persists deduplicated server list (or disabled sentinel) for `gokloud-init-ntp`. |
| `ca_certs` | `remove_defaults`, `trusted` (PEM list) | Stores remove-defaults state and deduplicated trusted PEM bundle only. |
| `power_state_change` | `mode` (`poweroff`/`halt`/`reboot`), `delay`, `timeout` | Final-stage one-shot appliance power action with persisted dispatched marker. |

Module state lives in `/perm/cloud-init/state` (`modules/*.done` plus module
state files). Modules are once per `meta-data` `instance-id`; changing the ID
clears module-owned state and markers while preserving operator network mode.

### Network subset (applied by `netbootstrap`)

- Reads cloud-init network v1/v2 from `user-data: network:` and/or
  `network-config` (wrapped or direct form; `network-config` takes precedence).
- For v1 (`version: 1`), supports `config` entries with `type: physical`,
  subnet `type: dhcp`/`static`, and static IPv4 `address`/`netmask`/`gateway`
  plus `dns_nameservers` (including `type: nameserver` entries). Static accepts
  dotted netmasks, CIDR address forms (for example `10.0.0.10/24`), and prefix
  netmask forms (for example `netmask: 24`).
- Supports `dhcp4: true` or static IPv4 from `addresses[0]` (+ optional
  IPv4-only `gateway4`, `nameservers.addresses`).
- Uses the selected configured interface for DHCP unless `-interface` is
  explicitly supplied; prefers configured `eth0`, otherwise the first sorted
  ethernet key.
- Writes `/perm/network/mode` (`dhcp` or `static`) and
  `/perm/network/static-dhcp-lease.json` for static mode.
- Default mode preserves existing `/perm/network/mode` as operator-owned state.
- With `-seed_network_authoritative=true`, seed network config is applied even
  when `/perm/network/mode` already exists.

### SSH enable/disable semantics

- `ssh.enabled` defaults to enabled when `ssh-state` is absent or empty.
- On `ssh.enabled: false`, cloud-init:
  - removes managed `authorized_keys` files tracked in `ssh-targets`,
  - also removes currently resolved declared SSH target files,
  - writes `/perm/cloud-init/state/ssh-state` as `__disabled__`.
- On enabled state, cloud-init writes normalized/deduplicated keys and sets
  `ssh-state` to `__enabled__`.
- `gokloud-init-ssh` reads `ssh-state` on startup:
  - `__disabled__` => exit `125` (supervisor should not start SSH daemon),
  - missing/empty => start daemon (enabled default),
  - invalid value => fail fast.

## Wrapper wiring guidance

Use all wrappers with the same `-cloud_state_dir` (default:
`/perm/cloud-init/state`) so `gokloud-init-dhcp` can publish state that
`gokloud-init-ntp` and `gokloud-init-ssh` consume.

Typical wiring:

- DHCP package command: `gokloud-init-dhcp -dhcp_bin=dhcp`
- NTP package command: `gokloud-init-ntp -ntp_bin=ntp`
- SSH package command: `gokloud-init-ssh -ssh_bin=dropbear`

Add `-cloud_state_dir=...` to all three if you use a non-default state
location.

### Wrapper caveats

- `gokloud-init-dhcp` fails safe to DHCP when resolved mode is `static` but the
  static lease file is missing, empty, malformed, or missing required IPv4
  fields at startup.
- `gokloud-init-dhcp` converts persisted static lease JSON into the
  `gokrazy/cmd/dhcp` static input format before apply, preventing netmask
  encoding mismatches from causing static boot failure.
- `gokloud-init-dhcp` validates static apply as an explicit step and falls back
  to DHCP when static apply exits non-success or times out.
- `gokloud-init-dhcp` falls back from requested interface `eth0` to the first
  non-loopback interface when the requested name is absent.
- `gokloud-init-dhcp` keeps network bootstrap active even when cloud-config
  module validation fails, so malformed non-network cloud-config sections do not
  block DHCP/static bring-up.
- `gokloud-init-ntp` exits `125` when state contains only `__disabled__`; else
  it uses persisted servers when present, otherwise passthrough CLI args.
- `gokloud-init-ssh` exits `125` when `ssh-state` is `__disabled__`.
- `gokloud-init-ntp`/`-ssh` read state only at startup; restart them after
  `gokloud-init-dhcp` applies new cloud-init state.
- If wrappers use different `-cloud_state_dir` values, enable/disable and
  persisted settings will not line up.

## CI and releases

Pull requests and pushes to `main` run `go vet`, race-enabled tests, and a
GoReleaser snapshot build. Releases are created as drafts from tags in
`vMAJOR.MINOR.PATCH` form after the tagged commit passes CI on the default
branch. Each release includes static Linux archives for `amd64`, `arm64`,
`armv7`, and `386`, with all three wrapper binaries, a `SHA256SUMS` file, and a
GitHub build-provenance attestation.

To start a release, tag a CI-passing commit on the default branch and push it:

```sh
git tag -a v1.2.3 -m "v1.2.3"
git push origin v1.2.3
```

The workflow opens a draft release for review before publication.

## Additional guardrails

- No command-execution modules (`bootcmd`, `runcmd`) are implemented.
- Only cloud-init keys listed above are applied.
- Validated subsets (for example `ssh`, `users`, `storage`, `mounts`,
  `timezone`, `ca_certs`, `power_state_change`) fail fast on unsupported or
  unsafe forms.
