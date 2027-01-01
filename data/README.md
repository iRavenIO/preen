# data

The sources of Preen's data files, and the signed files the app ships.

| Entry | What it is |
|---|---|
| `malware-rules.json` | The malware rules, a JSON array: Preen's own, and hashes of macOS malware from ESET `malware-ioc` and `signature-base` |
| `eset-malware-ioc-LICENSE.txt`, `signature-base-LICENSE.txt` | The licences of these two sources. `app/Tools/make-notices.sh` puts them into `THIRD-PARTY-NOTICES` |
| `phishing-database-LICENSE.txt`, `nocoin-LICENSE.txt`, `steven-black-hosts-LICENSE.txt` | The licences of firewall lists, for the same notices. See "Sources of the data" |
| `agent-rules.json` | Rules, places and program names (`programs`) of the check of agent files, and `look`, more words for the history of actions, one JSON object |
| `blocklists.tsv` | Name, source and licence of each firewall list |
| `shared-hosts.txt` | Hosts that many people publish under. The firewall lists leave them out, with every name below them |
| `test-sample/` | A harmless file that the malware scan must find |
| `built/` | The signed `.pdat` files: those of the app and those of the server |

## Build and sign

`make data SEED_CMD='...'`, at the root of the repository, signs the sources into `built/`. `SEED_CMD` is a command that prints the signing seed; it is passed to `core/cmd/preen-data` through a pipe. The key is never in the repository. The app holds only the public key (`core/datafile/key.go`). Only a person who holds the key runs it.

Check a built file:

```sh
cd core && go run ./cmd/preen-data verify ../data/built/malware.pdat --kind malware
```

`make app` copies into the app only the kinds that `BUILT_IN` in the `Makefile` names: `malware`, `agent-rules`, `blocklist-malware`, `blocklist-cryptomining`, `blocklist-phishing`, `geocity`, `geoip`, `geomap` and `geoshapes`. It stops when one is missing, except `geocity.pdat`, which is not in git. Without it the app builds and the map shows countries only. `app/Tools/release.sh` refuses to release without it. To make it: `make data SEED_CMD='...' GEO_CITY_SRC=/path/to/geocity.bin`, where the source is a city table in the AVGC format that `core/geo` reads, made from DB-IP City Lite. The other lists come from a server after a sign-in, and so does newer data of every kind.

## Sources of the data

`app/Tools/make-notices.sh` names each of these in `THIRD-PARTY-NOTICES`, and stops at a data kind of the app that it has no entry for.

| File in `built/` | Source | Licence |
|---|---|---|
| `blocklist-malware.pdat` | URLhaus by way of malware-filter | CC0-1.0 |
| `blocklist-phishing.pdat` | Phishing.Database, active domains | MIT |
| `blocklist-cryptomining.pdat` | NoCoin | MIT |
| `geoip.pdat` | DB-IP Lite country (`dbip-country-lite-2026-12`), https://db-ip.com | CC BY 4.0 |
| `geocity.pdat` | DB-IP City Lite (`dbip-city-lite-2026-12`), https://db-ip.com | CC BY 4.0 |
| `geomap.pdat` | Natural Earth, https://www.naturalearthdata.com: the land from 1:110m `ne_110m_land`, and the names and label points of the countries. Those of the small territories that this set does not draw are iRaven's own | public domain |
| `geoshapes.pdat` | Natural Earth 1:110m `ne_110m_admin_0_countries` | public domain |

The licence of DB-IP (https://creativecommons.org/licenses/by/4.0/) asks for this credit line: "IP geolocation by DB-IP (db-ip.com), CC BY 4.0." It also asks to say that changes were made: Preen stores the ranges in its own compact format.

The two MIT licence texts were fetched on 2026-12-27 from:

- https://raw.githubusercontent.com/Phishing-Database/Phishing.Database/master/LICENSE
- https://raw.githubusercontent.com/hoshsadiq/adblock-nocoin-list/master/LICENSE

### Firewall lists in `built/` that the app does not hold

`blocklists.tsv` names the sources and the licence of each list. `make-notices.sh` credits these too.

| File in `built/` | Source | Licence |
|---|---|---|
| `blocklist-social.pdat` | Sinfonietta | MIT |
| `blocklist-gambling.pdat` | hostsVN, Sinfonietta | MIT |
| `blocklist-adult.pdat` | hostsVN, Sinfonietta, pornhosts, brijrajparmar27, Tiuxo | MIT; CC BY 4.0 (brijrajparmar27, Tiuxo) |
| `blocklist-fakenews.pdat` | marktron/fakenews | MIT |

These four come from the collection of Steven Black (MIT, "Copyright (c) Steven Black"), https://github.com/StevenBlack/hosts.

## Make the firewall lists

Download the source files by hand. `make data` never fetches anything. Put one file for each list, or one folder for each list with one file for each source:

```
lists/
  malware.txt
  phishing.txt
  cryptomining.txt
  trackers/   stevenblack.txt 2o7net.txt dead.txt risk.txt spam.txt uncheckyads.txt
              badd-boyz.txt hostsvn.txt minecraft.txt adaway.txt tiuxo.txt
  social/     sinfonietta.txt
  gambling/   hostsvn.txt sinfonietta.txt
  adult/      hostsvn.txt sinfonietta.txt pornhosts.txt brijrajparmar27.txt tiuxo.txt
  fakenews/   marktron.txt
```

The files of `trackers`, `social`, `gambling`, `adult` and `fakenews` are in the repository https://github.com/StevenBlack/hosts, one folder for each source, below `https://raw.githubusercontent.com/StevenBlack/hosts/master/`:

| File | Address below that |
|---|---|
| `trackers/stevenblack.txt` | `data/StevenBlack/hosts` |
| `trackers/2o7net.txt`, `dead.txt`, `risk.txt`, `spam.txt` | `data/add.2o7Net/hosts`, `data/add.Dead/hosts`, `data/add.Risk/hosts`, `data/add.Spam/hosts` |
| `trackers/uncheckyads.txt` | `data/UncheckyAds/hosts` |
| `trackers/badd-boyz.txt` | `data/Badd-Boyz-Hosts/hosts` |
| `trackers/hostsvn.txt` | `data/hostsVN/hosts` |
| `trackers/minecraft.txt` | `data/minecraft-hosts/hosts` |
| `trackers/adaway.txt` | `data/adaway.org/hosts` |
| `trackers/tiuxo.txt` | `data/tiuxo/hosts` |
| `social/sinfonietta.txt` | `extensions/social/sinfonietta/hosts` |
| `gambling/` | `extensions/gambling/hostsVN/hosts`, `extensions/gambling/sinfonietta/hosts` |
| `adult/` | `extensions/porn/<source>/hosts` |
| `fakenews/marktron.txt` | `extensions/fakenews/hosts` |

Before a build, open the `readme.md` beside each file and check that the folder is there, that its source is the one named above and that its licence has not changed. Do not take another folder of that repository: some have terms that do not allow this use. Write down the date and the commit that you took.

Then, at the root of the repository:

```sh
make data SEED_CMD='...' BLOCK_SRC=/path/to/lists
```

The tool merges the files of a folder, keeps each name once, leaves out the names on the hosts of `shared-hosts.txt` and says how many. It stops when a source file holds no domain or a list still holds a well-known service.

## Hash rules of `malware-rules.json`

A rule with `hash` finds one exact file by its SHA-256. `source` names the project, the page the hash is from and, where the page names one, the author of the rule. The licence of `signature-base` asks that the author is also named where a match is shown, so `desc` ends with "Rule by" and the name.

- Only entries that the source itself names as macOS malware are here. Left out: a list that mixes Linux and macOS without saying which is which, hacking tools, and entries called only possible or suspicious.
- ESET names the files by SHA-1 and lists SHA-256 apart, in the same order. Where ESET also publishes both together, the order was compared and always fitted.
- The hashes were taken on 2026-12-24, from commit `b32ec0c4fba9` of `malware-ioc` and `a64d7083c604` of `signature-base`.
- After a change here, run `app/Tools/make-notices.sh` from the root of the repository.

`core/protect/rules/shipped_test.go` checks that every rule has a source and that no hash stands twice.

## Pattern rules of `malware-rules.json`

A rule finds a behaviour by up to 4 byte patterns that must all be in the first 4 MiB of one file.

| Field | Value |
|---|---|
| `id`, `family`, `desc` | Name, family in plain words, what it does (at most 200 characters) |
| `severity` | `malware` only when no honest program known to us can match, else `suspicious` |
| `source` | Where the rule is from. Needed with `patterns` |
| `type` | `script` (starts with `#!`) or `macho` |
| `patterns` | 1 to 4 objects with `text` or `hex` (4 to 256 bytes), and `nocase` for ASCII letters |
| `max_size` | Optional: no match in a larger file (at most 64 MiB) |

At most 200 rules have `patterns`, and one entry is at most 16 KiB.

Older apps:

- A Preen before 0.13.0 does not know `patterns` and would refuse the whole file. So the file is built with `--min-preen 0.13.0`: an older app ignores it and keeps the rules it has.
- From 0.13.0, a rule with a new field, a new field in a pattern or a new `type` is left out alone, and the scan says so. The other rules work. The builder refuses such a rule, so a typing mistake is not signed. A new `severity` refuses the whole file: raise `--min-preen` for it.

A new rule needs a sample and an honest look-alike in `core/protect/rules/shipped_test.go`.

## Rules

- A change to a source reaches Preen only after the file is built and signed again.
- An entry is checked when it is built and again when it is read. One bad entry refuses the whole file, and the error names its id. The later rule forms above are the one exception.
- In a regular expression of `agent-rules.json` a group name that starts with `v`, `what`, `no` or `send` has a meaning to the code. `core/agentcheck/README.md` says which.
- A place with 9 parts or ending in `*.sh`, `*.py`, `*.js` or `*.ts` is refused by an older Preen, which then refuses the whole file.
- A new structural check needs code. A Preen that does not know a check refuses the whole file.

## State

The lists in `built/` were made before the shared hosts were left out by the tool and before the sources above were chosen. They have to be made again.

## The `look` object of agent-rules.json

All keys are optional: `installers` (`host`, `path`), `browser_folders`, `browser_files`, `sign_in_files`,
`secret_places` (`at`, `what`), `guards` and `agent_programs`. Places are relative and hold no `..`. A bad entry
or an unknown key refuses the whole file.

`rules` adds rules for dangerous actions, at most 200: `id`, `programs`, `all_of`, `any_of`, `none_of`, `level`
(`caution` or `high`) and `words` (one sentence), at most 20 entries a list. An entry is a whole argument, or the
beginning of one when it ends in `*`; there are no regular expressions. Two more lists are optional: `subcommand` says
what the program must be told to do, and `value_options` names options whose value is the next word. How they are read
stands in `core/agentcheck/README.md`. `off` names built-in rules whose caution
is silenced (the ids are in `core/agentlog/look/rules.go`); a rule that is only high is refused there, and a high
mark of any rule is never silenced.

The lists in the code are the floor: apart from `off`, the file adds to them and cannot remove a word. `installers`
makes the check quieter too, so the file replaces it as a whole. An empty path is allowed only for a host that the
code already allows with one.

Preen 0.13.0 and older refuse a file with this object. Preen 0.16.8 and older refuse a file whose rules use
`subcommand` or `value_options`, as the present file does. So the package is built with `--min-preen` and the first
version after 0.16.8: an older app ignores it and keeps the rules it has.
