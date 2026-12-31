# Pull Request Style Examples

### Title comparisons

| Too broad or focused on implementation | Title reviewers can recognize |
| --- | --- |
| [ACME-241] Update form state handling | [ACME-241] Fix lost profile edits after failed saves |
| Add pagination to order exports | Fix missing orders in CSV exports over 100 rows |
| Fix warehouse outage | Fix missing orders in CSV exports over 100 rows |
| Add a backorder flag | Let customers backorder products at participating stores |

### Explaining specialized concepts without listing diff details

Bad example:

> ### Changes
> - `pkg/net/tc_linux.go` (+54/-6): updates `ensureHook()` to call `netlink.QdiscDel(q)` when `q.Type() == "ingress"` before calling `netlink.QdiscAdd(&netlink.Clsact{QdiscAttrs: attrs})` on `HANDLE_CLSACT` (`0xffff0000`).
> - `pkg/net/tc_linux_test.go` (+118/-0): adds `TestEnsureHookReplacesIngress` and `TestEnsureHookHandlesEEXIST`.

Good example:

> Title: Replace conflicting `ingress` hooks with `clsact` before attaching packet filters
>
> ### Problem
>
> Linux network ports allow only one traffic-control hook in the `ingress`/`clsact` slot: the older `ingress` hook inspects incoming packets only, while `clsact` supports both incoming and outgoing packet programs. On the gateway, the switch attaches `ingress` for hardware offload, and Linux rejects `clsact` with a file-exists error when the daemon tries to attach its outgoing translation program.
>
> ### Changes
>
> This PR removes any conflicting `ingress` hook and installs `clsact` before attaching the outgoing translation program, allowing both incoming hardware offload and outgoing packet translation to run on the same port.

### Concrete material values in comparison tables

Bad example (prose sentences repeating nearby text):

| Scenario | Before | After |
| --- | --- | --- |
| Probe traffic during load test | The probe shares addresses with load traffic and shrinks the cached MTU, causing local send errors. | The probe uses separate addresses to let load traffic continue running without send errors. |
| Second pass address rotation | The port keeps the previous rotated hardware address, and the second pass does not refresh the table. | The runner switches to a new hardware address on each pass to refresh the table on both passes. |

Good example (concrete material values):

| Test | Setting | Before | After |
| --- | --- | --- | --- |
| `pmtu-probe` | Probe IPv6 addresses | `2001:db8:1::2` / `2001:db8:2::2` (shared with UDP) | `2001:db8:1::3` / `2001:db8:2::3` (dedicated) |
| `mac-rotate` | Rotated port MAC (pass 1 / pass 2) | `00:00:5e:00:53:22` / `00:00:5e:00:53:22` | `00:00:5e:00:53:22` / `00:00:5e:00:53:23` |
