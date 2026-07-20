# gokloud-init

`github.com/rpinz/gokloud-init` provides a minimal NoCloud network bootstrap for
gokrazy images.

The first implementation target is a DHCP wrapper binary:

- `cmd/gokloud-init-dhcp`

Behavior:

1. Detect NoCloud seed data from `/perm/cloud-init`, optional CIDATA directory,
   common mounted CIDATA paths, or `/dev/disk/by-label/CIDATA`.
2. Parse cloud-init network v2 (`dhcp4` or static IPv4 addressing).
3. If `/perm/network/mode` is missing, write deterministic network defaults:
   - `dhcp`, or
   - `static` plus `/perm/network/static-dhcp-lease.json`
4. `exec` into the gokrazy `dhcp` binary with arguments derived from the
   resulting mode.

Existing `/perm/network/mode` is treated as operator-owned state and is not
overwritten.
