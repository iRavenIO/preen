# data/built

The signed data files: some go into the app, the others only to the server. See `data/README.md` for their sources and how they are made.

- `*.pdat`: one signed file for each kind of data (malware rules, agent rules, block lists, country tables).
- `make data`, at the root of the repository, writes them. It needs the signing key, so only the holder of the key
  runs it. Do not edit a file here by hand: the app refuses it.
- `make app` copies the kinds that `BUILT_IN` in the `Makefile` names, and `app/Tools/check-bundle.sh` refuses any
  other set.
- Check one: `cd core && go run ./cmd/preen-data verify ../data/built/malware.pdat --kind malware`.
