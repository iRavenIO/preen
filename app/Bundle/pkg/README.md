# app/Bundle/pkg

The files of the installer package of Preen: its pages, its layout and the two scripts that run around the copy.
`app/Tools/make-pkg.sh` reads them. This file also tells of the folder `scripts/`.

## Files

| File | What it does |
|---|---|
| `distribution.xml` | Layout: background pictures, welcome and last page, macOS 14.0 or later, arm64 and x86_64, the system volume only |
| `welcome.html` | First page: what is installed and where, and the licence |
| `conclusion.html` | Last page: where Preen is, the first start in three steps, and what to do if it does not open |
| `scripts/preinstall` | Asks a running Preen to quit |
| `scripts/postinstall` | Opens Preen for the person at the screen |

## How to use it

The files are not run by hand. These checks change nothing:

```sh
xmllint --noout app/Bundle/pkg/distribution.xml
sh -n app/Bundle/pkg/scripts/preinstall app/Bundle/pkg/scripts/postinstall
```

## The pages

Both pages follow the look of the Mac: they hold `text` and `text-2` of Preen from
`design/iraven/tokens/tokens.json`, for light and for dark. They use the system font, 13 px or larger, and
Schibsted Grotesk for the title where the Mac has it. They
have no ground of their own. The Installer window shows the picture behind them, and the raven stands to the left
of the page, so no text lies on it.

## The scripts

The installer runs both as root.

- `preinstall` finds the person at the console. If Preen runs in that session, it asks it to quit, as that
  person, and waits up to 10 seconds.
- `postinstall` opens `/Applications/Preen.app` as that person.

## Rules

| Rule | Why |
|---|---|
| Neither script fails the install | A problem with the running app must not stop an update |
| Nothing is killed | A person's app is asked to quit, never forced |
| With no person at the console, nothing happens | There is nobody to quit or to open for |
| The pages say about the first start what `app/Sources/PreenUI/SetupView.swift` shows | A person must find the steps the page names |
| The colours change with the token file | No test compares them |

## Depends on

The background pictures that `distribution.xml` names are not in this folder: `app/Tools/make-installer-art.swift`
draws them. `app/Tools/make-pkg.sh` uses this
folder and checks that both scripts are present and executable.

## Test

The two commands above. The scripts have no automated test of what they do; they run only during an install.

To look at the pages, this writes a picture of each, in the look the Mac has at that time:

```sh
mkdir -p /tmp/preen-pages
qlmanage -t -s 800 -o /tmp/preen-pages app/Bundle/pkg/welcome.html app/Bundle/pkg/conclusion.html
```

## Not finished

The pages and pictures of the iRaven design were not yet seen in the Installer window: no package was built with them.
