# core/wifi

Lists the Wi-Fi networks this Mac remembers and forgets the ones it is given. `core/serve` and `preen wifi` use
it to list, as the person. `core/root` uses it to forget, inside the root helper.

## Contents

| Path | What it does |
|---|---|
| `wifi.go` | The reading of the two system tools, the checks of a name, and `Forget` |
| `wifitest/` | Stand-ins for the two tools, for test builds only |
| `wifi_test.go` | The tests |

## Use

```go
device, err := wifi.Device(ctx)
names, err := wifi.List(ctx, device)
```

On the command line: `preen wifi`.

## The tools

- `/usr/sbin/networksetup` lists the ports and the networks, and removes one network at a time.
- `/usr/sbin/ipconfig getsummary <device>` says the network in use. Where macOS hides the name it writes
  `<redacted>`, and the network in use is then unknown. `networksetup -getairportnetwork` is not used: on a Mac
  that hides the name it says that the Mac is on no network.

## Depends on

`core/owner`, which vets each program and runs it, and `core/catalogue`.

## Rules

- Fixed arguments, no shell, only `LANG=C` and `LC_ALL=C` in the environment, 10 seconds and 64 KB a run, at
  most 1,000 networks.
- A network name is chosen by a stranger. Its bytes are kept. A name that is empty, over 32 bytes, not UTF-8,
  holds a control or direction-changing character, or starts with a hyphen cannot be picked. `Shown` writes such
  characters as escapes, and also a space at the start or the end of a name.
- `Forget` takes only names that the list holds, byte for byte, and answers from the list read again, never
  from an exit status.
- No error, log line or record holds a network name, on purpose: a name tells where a person was.

## Test

Run from the root of the repository. No test runs the real tools.

```sh
go -C core test -tags preentest ./wifi/...
```

## Not finished

- No network has been forgotten on a real Mac yet.
- A name with a line break followed by a tab reads as two networks: the text of the tool cannot tell them apart.
  Only names that the person picked go to the tool.
