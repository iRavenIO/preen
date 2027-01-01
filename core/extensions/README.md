# core/extensions

Lists the extensions of apps that macOS knows, and turns one on or off (and Safari's
of kind 3). It is part of the Go engine. `core/serve` uses it for `extensions_list` and `extension_set`.

## Files

| Path | What it does |
|---|---|
| `extensions.go` | `List` reads every point, `Set` changes one extension |
| `parse.go` | The lines of `pluginkit`, and the compare of versions |
| `extensionstest/` | A stand-in for `pluginkit` in test builds |
| `*_test.go` | The tests |

## Use

`List(ctx, nil)` gives one row for each identifier and point. `Set(ctx, id, point, false)` turns one off and gives
the state that was read after it. The points are Quick Look preview and thumbnail, the Finder, the share menu, and
Safari's web extensions, app extensions and content blockers. Safari's are listed only, with the state `unknown`,
since Safari keeps its own. A blank tag is the state `default`: the person never chose.

## Rules

- The tool is `/usr/bin/pluginkit`, run through `core/owner` with fixed arguments, 10 seconds and 1 MB a call, and
  the environment `LANG=C`, `LC_ALL=C`. The caller checks that it is a program of the sealed system volume.
- Never as root.
- Only `-e use` and `-e ignore` with `-i`, and only for an identifier of letters, digits, `.`, `-` and `_`, at most
  255, with no leading `-`.
- The answer of `Set` is what was read, since status 0 does not prove a change.
- Of several copies the one that is not superseded wins, else the highest version.
- An extension below `/System`, or with an identifier under `com.apple.` and Apple's signature, is not listed.
- The count line and `(no matches)` are no rows. Another line that is not understood is skipped and counted. A point whose run fails gives no rows.
- An entry whose path does not exist, or whose `Info.plist` names another identifier, is left out: a folder name with a
  line break could add a false line.
- Names are strangers' words. The caller cuts and cleans them.

## Dependencies

Uses `core/owner`, `core/catalogue`, `core/fsx`, `core/codesig` and `core/scanner` (the reading of a bundle).
Used by `core/serve`.

## Test

```sh
go -C core test -count=1 -tags preentest ./extensions/...
```

A test that runs the tool needs the tag `preentest`, so that it runs the stand-in. A test checks this.

## Not finished

- The Extensions page of the window has not been run against the real `pluginkit`.
- The parser was compared by eye with lists of the real tool on macOS 27 (tab fields, tags, the count line). The
  other macOS versions were not looked at.
