# nethist

The network history: which app connected to where, when, and how many bytes. No content and no page address.
`core/helper` uses it for every app of the Mac, `core/serve` for the person's own apps when no helper records.

| File | What it does |
|---|---|
| `request.go` | One request and its checks |
| `recorder.go` | Turns the connections seen every 2 seconds into requests |
| `feed.go` | The records of the network filter: what is stored and what is dropped |
| `batch.go` | Writes a batch of records, all or none |
| `store.go` | Day files and `totals.json` in one private folder |
| `history.go` | Reads pages of one app's requests or of blocked ones |
| `setting.go` | `settings.json`: "Record network history" |

## Record network history

`settings.json` is `{"version":1,"record":true}`, mode 0600, written with a temporary file and a rename.

- No file: on.
- A file that is a link, another user's, too large or not valid: unknown. The recorder keeps the last choice it
  could read. With none it records nothing.
- `Recorder.SetRecord(false)` stores the open requests once, with their bytes until then, and then writes
  nothing, blocked requests included. Open connections stay in memory for the live view.
- `SetRecord(true)` starts anew. Bytes carried while off are never counted.
- `Clear` removes the history and leaves the setting.
- The recorder reads the file again at each look, so programs that share a folder agree.

## With the network filter

`Recorder.Feed(true)` says a filter records the flows. A request the look then sees for the first time is shown
in `Live` and never stored from the look. A request that was open before stays with the look. So does one pf
blocks: the filter cannot know of it, and the Firewall Log needs it.

`Recorder.Take` stores the filter's records of ended flows. It drops a record when:

- recording is off, or the flow ended before it was turned on or before the last Clear;
- it was not blocked and carried no bytes;
- it is loopback, local, without an address or not valid (one with a host and no address counts as missed);
- it is older than a day (counted as missed). A time in the future becomes now;
- the look has it: a request of the look, open or ended at most 10 seconds ago, with the same address, port,
  protocol and app. One request speaks for one record. Outside an app the name stands for the app key;
- it ended while no filter was connected: from the start of the recorder, or the end of a feed, to the next
  start of a feed. The last 16 such times are kept, in memory.

A record of a request the look showed takes its start, number, app and port. The batch is stored whole or not
at all. What the filter could not tell of is added to the missed count.

What can be lost:

- a flow too short for the look that ended while no filter was connected;
- a flow shown as the filter's that the filter does not report: it was open when the filter started or
  restarted, or it ended while no filter was connected;
- a second connection to the same server and port as one of the look: its record can be taken for that one's,
  so its bytes are missing.

What can be counted twice:

- a flow the look had at a helper restart: the old helper stored it, and the new one does not know;
- records of a time without a filter that are still waiting when the helper restarts;
- a record that comes more than 10 seconds after the look stored the flow;
- a batch stored just before a helper restart, whose confirmation the filter did not get.

A program outside an app can show as two apps: the look knows its path, the filter its signature or name.
For a flow that came in and that the look never showed, the port is the one of this Mac.

## Use

```go
store, err := nethist.Open(dir, nethist.Options{})
rec := nethist.NewRecorder(store, nethist.RecorderOptions{Epoch: epoch})
rec.Tick(flows, true)
err = rec.SetRecord(false)
```

## Test

`cd core && go test ./nethist/`

## Not finished

A request shorter than 2 seconds can be missed. A connection opened while recording was off, and still open
after Preen starts again, is counted with all its bytes.
