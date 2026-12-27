# app/Tools/demo

The app with made-up data, to be looked at. A debug build of Preen runs with a stand-in for the engine, so
every page has data and none of it is of a real person. It is never shipped and never installed.

## Files

| File | What it does |
|---|---|
| `engine.py` | The stand-in. The app starts it as `Contents/Helpers/preen serve`. It answers each request with invented data |
| `world.json` | Land, countries and country outlines for the maps, made from `data/built/geomap.pdat` and `geoshapes.pdat` |
| `make-world.sh` | Writes `world.json` again, through the decoder in `core/datafile` and `core/geo`. Needs Go, no network |
| `make-demo.sh` | Puts the debug program, the stand-in, fonts, icon and data together as `Preen Look.app` |
| `run-demo.sh` | Starts that app in one state and one appearance, with a new empty home |
| `site.py` | Writes the names, the data and the colours of the app for the demo on the website, and checks with `--check` that they and its words still fit. The demo itself belongs to the website, which is not in this repository |
| `test_engine.py` | Sends the stand-in every request type of the client and checks each answer against the Swift types |

## Use

Run from the root of the repository, after a debug build.

```sh
app/Tools/demo/make-demo.sh app/.build/debug /tmp/preen-look
app/Tools/demo/run-demo.sh "/tmp/preen-look/Preen Look.app" full dark
app/Tools/demo/run-demo.sh "/tmp/preen-look/Preen Look.app" empty light network
```

The last word names the screen to open on, for example `overview`, `applications`, `memory` or `network`.
The script prints the new home. `demo.log` in it holds the handshake and the type of each request.
Quit the app from its menu, or find its pid with `pgrep -f "Preen Look.app"` and `kill` that pid.

| State | What the pages get |
|---|---|
| `full` | Data on every page, all kinds of Preen's data |
| `empty` | Empty lists |
| `slow` | Scans count on until stopped; pages that read once stay in their loading state |
| `failed` | The app starts; each page and scan fails on its own, and two steps of the Overview fail |
| `long` | Very long names and sizes a thousand times larger |
| `no-account` | Only the kinds that come with the app: the lists of the server wait, the rest is as in `full` |

The state is the one word in `Contents/Helpers/state`. `run-demo.sh` writes it and signs the app again. Two
runs of one app share that file, so let the first one start before the next.

The Overview does not scan by itself. Press its button.

## What the stand-in changes

Nothing of the Mac. It reads `state` and `world.json`, and writes only inside the home `run-demo.sh` made:
`demo.log`, and for Similar photos eight drawn pictures in `Pictures/Trips`, which the app reads itself. It starts
no process and opens no connection. An action is answered as done, refused or unchanged, and no file or process is touched. A request
it does not know gets `unknown-request`.

## What of the real Mac the app can still show or change

| Part | What happens |
|---|---|
| Home | `run-demo.sh` sets `HOME` and `CFFIXED_USER_HOME` to a new folder |
| Settings | macOS still keeps them in the real `~/Library/Preferences/dev.koushamad.preen.look.plist`. They are apart from Preen's own and carry over from run to run |
| App icons | Read by path, and only when the path exists. The invented apps are not there, so a placeholder shows |
| Disk, processor, battery, memory, network, Wi-Fi | Come from the stand-in |
| Root helper | The stand-in offers no root capability. The app also reads the helper's state itself; the bundle holds no daemon to register. Not checked on screen |
| Monitor and network filter | The app asks macOS about its own extensions, and the bundle holds none. Not checked on screen |
| Folder and file panels | They show the real disk. The answer to a scan is still invented |
| Open at login | A real change to the Mac: it would register Preen Look. Do not turn it on |
| Notifications, menu bar | macOS may ask to allow notifications, and a second menu bar item shows |
| Buttons that open System Settings | Open the real pane |

## Map data

`world.json` holds Natural Earth land and country outlines at 1:110m, and the names and label points of 250
countries, from Natural Earth too, which is in the public domain. Those of small territories that this set
does not draw are iRaven's own.

## Depends on

`app/Sources/PreenKit` for the requests and events, `app/Bundle/fonts`, `data/built` and
`app/Tools/make-icon.swift`. Python 3 of the system, no package. Nothing depends on this directory.

The bundle gets only the data files that come with the app, as `BUILT_IN` in the `Makefile` names them.

`make-demo.sh` refuses an out folder inside an Applications folder, and replaces only an app it made.
`PREEN_ICON` names a ready icon, so that no Swift runs. `PREEN_REPO` names the repository when the scripts
are somewhere else.

## Test

```sh
python3 app/Tools/demo/test_engine.py
```

It reads the Swift sources as text and builds nothing. A new request type in the client fails it until the
stand-in answers.

## Not finished

- Which pictures count as similar is the app's own judgement of the drawn ones.
- A change of a firewall rule or list is not kept.
- The times count back from the moment the stand-in starts.
- The test cannot see a rule that a Swift decoder applies beyond names, kinds and enum words.
