# preen-data

Builds, checks and publishes Preen's signed data files. It runs on the developer's Mac and is not part of the app.

| File | What it does |
|---|---|
| `main.go` | The `build` and `verify` commands |
| `publish.go` | The `publish` command and the sending to the server |
| `blocklist.go` | Turns hosts or domain files into a firewall list |

## Use

`build` reads the 32 byte signing seed, in base64, from standard input only. It refuses a seed that does not match Preen's public key, and it refuses any file a reader would refuse.

```sh
go run ./cmd/preen-data build --kind agent-rules --version 1 --min-preen 0.5.1 \
  --rules ../data/agent-rules.json --out ../data/built/agent-rules.pdat < SEED
go run ./cmd/preen-data verify ../data/built/agent-rules.pdat --kind agent-rules
```

Run both in `core`. `SEED` stands for a pipe from the key store: never keep the seed in a file in the repository. `make data` at the root does this for the files it lists.

## Firewall lists

`build --kind blocklist-<id>` takes `--source`, a hosts or domain file or a folder with one such file for each source, and `--shared-hosts`, the file `data/shared-hosts.txt`. It leaves out every name on or below a shared host and says how many. A build fails when a list still holds a well-known service, such as `github.com`, or when a source file holds no domain.

## Publish

`make data-publish` at the root verifies every `.pdat` in `data/built/`, shows what would go and names the known kinds that the folder lacks. Without `SEND=1` it uses no network and needs no key.

```sh
make data-publish
make data-publish SEND=1 ADDRESS=https://SERVER SPACE=spc_ID
make data-publish SEND=1 ADDRESS=https://server.localhost SPACE=spc_ID CA_FILE=ca.pem
```

`ADDRESS` is an https address with no path. `SPACE` is the id of the shared data space. The key comes from `KEY_CMD`, a command that prints it; `KEY_FILE` names a file in its place, for a local installation, so that a local key never takes the place of the real one. `CA_FILE` adds one authority, for a local installation; it is refused for an address that is not below `.localhost`.

With `SEND=1` the key of the server comes from the key store through a pipe and is never printed. The command speaks to the data server: `GET`, `HEAD` and `PUT` of `/muninn/v1/spaces/{space}/files/path:<name>`, with `odin-base` on each write.

- Every name is looked at before the first write. A file that is there with other bytes stops the run.
- `WITHDRAW=<kind>` takes a kind out of the index, when the folder no longer holds it. Its file stays in the space.
- Files go first and `index.json` last. If the run breaks, the old index stays; run it again, and only what is missing is sent.
- A version is never lowered. A kind that the folder lacks keeps its entry.
- An index with a kind or a field this build does not know is not rewritten.
- A redirect is refused.

Only a test server has been used so far.

It depends on `core/datafile`, `core/dataindex`, `core/agentcheck` and `core/geo`.

## Test

```sh
cd core && go test ./cmd/preen-data/
```

The tests make their own key.
