# core/firewall

The firewall rules of Preen: the rule type and its checks, the rule file that the root helper keeps, the block
lists, and the `pf` rule set made from them. `pf` is the packet filter of macOS.

## Files

| File | What it does |
|---|---|
| `rule.go` | `Rule`, its fields and `Normalized` |
| `store.go`, `lock.go`, `stamp.go` | The rule file: `Load`, `Edit`, `Save` |
| `service.go` | `Service`: the one owner of the rule file and of `pf` |
| `ruleset.go` | `Generate`: rules to `pf` text and tables |
| `pf.go` | `PF`: loads the rule set through a `Runner` for `pfctl` |
| `catalogue.go` | The built-in lists and their categories |
| `userlist.go`, `listfile.go`, `staging.go` | The person's own lists; reading a list file; a list sent in parts |
| `blocked.go` | `DefaultState`, `EnsureDefault`, `Blocked` |
| `learned.go` | Addresses seen for names, kept in a root file |
| `choice.go` | Turn Off and Turn On when the rule file cannot be written |
| `goodcopy.go` | The last good copy of the rule file |
| `idna.go` | Names with letters outside ASCII |
| `listcmd.go` | List changes from the command line |
| `guard.go` | Host names of Apple's updates that a block by name never takes |
| `clock.go`, `clock_tag.go` | The clock of timed rules, and a seam for tests |
| `*_test.go`, `testdata/` | Tests and their data |

## How to use it

```go
r, err := firewall.Rule{ID: firewall.NewID(), Action: "block", Kind: "domain", Value: "example.org", Direction: "out"}.Normalized()
st, err := firewall.State{}.Add(r)
out := firewall.Generate(st, firewall.Inputs{})
```

`Generate` is pure: the same input gives the same bytes.

## Rules

| Rule | Why | Test |
|---|---|---|
| Every field of a rule is checked, and only checked values reach the `pf` text | The rules come from the window, which is less trusted | `TestNormalizedRefusals` |
| A rule file that is a link, or fails a check, is refused and left as it is | Root reads it | `TestLoadRefusesSymlink`, `TestLoadRefusesUnknownField` |
| A block by name that covers a guard name leaves out the addresses of the guard name. Blocks by address, range or place do not | The Mac must still get updates | `TestListNeverBlocksGuardedAddresses` |
| An allow wins over a block of the same address or of a wider range. A block of a narrower target inside an allowed range stays | The person's choice comes first | `TestAllowRuleWinsOverList` |
| A timed allow ends between 60 seconds and 24 hours ahead | It must not become permanent | `timed_test.go` |
| A `Clear` that failed is tried again | A firewall that is off must block nothing | `TestFailedClearIsRetriedAtStart` |

Limits: 2,000 rules, 190,000 entries in the two `pf` tables together (`pf` counts all tables of the Mac
against one limit), 50 own lists of 100,000 names, list files of 32 MiB. The
anchor is `com.apple/250.Preen`.

## Depends on

`datafile` and `geo`. Used by `cmd/preen`, `cmd/preen-helper`, `helper`, `helper/fwlists` and `serve`. The
real `pfctl` runner is `core/root`.

## Test

```sh
go -C core test ./firewall
go -C core test -tags preentest ./firewall
```

No file of this folder needs the tag; `clock_tag.go` gives other packages the clock of the timed rules. No test
runs `pfctl`.

## Not finished

The `pf` text and commands are not yet proved against the real `pfctl`. No list data is shipped. The Firewall
screen does not show which rules lost addresses.

The runner in `core/root` does not yet accept `-s rules` and `-a com.apple/250.Preen -s rules`, so the helper
cannot yet see that another program replaced the rules of `pf`.

On a network with only IPv6, IP, range, country and city rules do not reach IPv4 hosts behind `64:ff9b::/96`.
Blocks by name do.

## Names with letters outside ASCII

`idna.go` turns them into `xn--` names (`golang.org/x/net/idna`: lookup mapping, strict letters, lengths
checked) for the import of a list and for an own rule. What cannot be converted is counted as skipped. A
search with such letters looks in the readable form. The window shows both forms.

## A damaged rule file

`goodcopy.go` keeps `firewall.json.good` beside the rule file, written after each save (atomic, 0600, root's).
When it cannot be written the older copy is removed. When the helper starts and the rule file is damaged (too
large, empty, not valid, refused by the store's checks) it uses the copy, or without a readable one the default
state (on, security lists) and says `repaired` in the state. A failed read counts as damage.
The rules come into force first; keeping the damaged file (`firewall.json.damaged`, at most three) and saving
come after, and are tried again at each refresh. Until then the state says `repair_unsaved`.
A file of a newer version (a higher version, or a field or list this one does not know) is not damage: neither
file is written, the copy or the default is in force, `repaired_from` is `newer` and changes are refused. A plain
`"enabled"` of true or false in that file wins over the copy. So every new kind, action or scope of a rule, and
any other new value in a known field, needs a higher `version`, else an older Preen takes the file for damaged.
Turn Off and Turn On still work then, and also while a repair cannot be saved or the disk refuses the write:
`choice.go` holds the choice until the Mac starts again, in memory and in a marker only root can write under
`/private/var/run`; when the marker cannot be written it holds while the helper runs. The command line refuses.
A block of incoming traffic drops only new TCP connections, so that the answers to what the Mac opens itself
arrive. Every other kind from a blocked address (UDP, ICMP, tunnels) is dropped, the answers too.

`pf.go` writes no file that would not change. When a file cannot be written, pfctl gets its text on standard
input, and the token of `pfctl -E` is held in memory and written later.
A missing rule file is written from the copy; the default is never written over a copy.
A link, another owner or wrong rights at the rule file are refused as before; a copy with one of them is not
read. A firewall that was off stays off when the copy says so.
A file that is damaged or goes missing while the helper runs is handled the same way at once: the copy, else
the rules the helper holds, stay in force and the file is written anew.
