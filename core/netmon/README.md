# core/netmon

What the network monitor reads: the open sockets of processes, their byte counts, and the host names that DNS
answers and TLS hellos carry. It also finds the addresses a block must never take.

## Files

| File | What it does |
|---|---|
| `sockets.go` | `Snapshot`, `SnapshotAll`: connections of processes |
| `bytes.go`, `bytes_darwin.go` | Bytes sent and received per socket |
| `frames.go`, `filter.go`, `bpf_darwin.go` | Captured frames, the fixed capture filter, the capture device |
| `dns.go`, `sni.go`, `queries.go`, `names.go`, `learner.go`, `reader.go` | Learning names from packets |
| `keep.go`, `keep_darwin.go` | Name servers and gateways |
| `services.go` | The name of a well-known port |
| `*_test.go` | Tests |

## How to use it

```go
conns, err := netmon.SnapshotAll()
name, ok := netmon.ParseClientHelloSNI(payload)
```

`Reader` reads packets for names. It needs rights to the capture device, so the root helper runs it.

## Rules

| Rule | Why | Test |
|---|---|---|
| Every length is checked; malformed input is refused whole | Packets are hostile input | `TestDNSRefusals`, `TestSNITruncatedAtEveryByte`, `FuzzPath` |
| Nothing of a packet is kept but a name and an address | Privacy | `reader_test.go` |
| A DNS answer counts only for a query the Mac sent | Another machine must not plant a name | `TestLearnerAnswerWithoutQueryLearnsNothing` |
| Names are kept in memory only, at most 8,192 for one hour | They are not a history | `TestNameMapCap`, `TestNameMapExpiry` |
| The source may make only the calls on a fixed list | It reads and changes nothing | `TestReleaseGuard`, `TestPCBFileGuard` |

## Depends on

The system only. Used by `cmd/preen-helper`, `helper`, `netview` and `serve`.

## Test

```sh
go -C core test ./netmon
go -C core test -tags preentest ./netmon
```

The release guard runs only in the plain run.

## Not finished

Names are probably not learned over a VPN; no test reaches the real capture device.

`bpf_darwin.go` asks for the extended header, and `exthdr.go` holds its layout: the reader drops a frame whose
direction the kernel contradicts, so a neighbour that forges the Mac's own MAC plants no name. The check is never given up: on a device that
marks no frame as sent no names are learned, and after a minute the log says so once. Whether each kind of
interface marks its frames is not tried on a real device.
