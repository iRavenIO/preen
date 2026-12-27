# core/scanner

Finds what may be removed and measures it. It never writes, renames or removes anything. When something is not
clear, an item is left out or marked partial. It sits between the rules (`core/catalogue`) and the plan
(`core/plan`).

## Files

| File | What it does |
|---|---|
| `scanner.go`, `session.go`, `steps.go`, `carry.go` | A scan, its items, groups and notes; the step mode of the Overview |
| `sources.go`, `listed.go`, `models.go`, `roots.go` | Items that a path pattern cannot find: special groups, a tool's list, model files, build folders |
| `plugins.go` | The plug-ins in the folders of the person's Library |
| `pluginsys.go` | The plug-ins in the folders of `/Library`, for both engines |
| `apps.go`, `appssystem.go` | Installed apps and their leftovers |
| `rootscan.go`, `rootapps.go` | The scan of the root engine |
| `filessizes.go` | Which nodes of the folder-size tree may go to the Trash, and the second look at one (`InspectNode`) |
| `files.go`, `filesitem.go` | The walk of the Files module, its options and item fields |
| `filesdownloads.go`, `filesdupes.go` | The Downloads review; duplicates |
| `filesimages.go` | The pictures for Similar photos |
| `filestotals.go` | What a selection of Files items frees |
| `browser.go`, `browserset.go` | The browser items, and the one reader of a set of files |
| `recent.go` | The lists of recent items |
| `lastused.go`, `volumes*.go` | The last-used date; other volumes |
| `*_test_tag.go` | Seams for tests |

## Use

```go
sess, err := sc.ScanWith(ctx, []string{"files"},
	scanner.ScanOptions{Files: scanner.FilesOptions{Images: true}}, nil, nil)
items := sess.Items()
```

`sc` is a `*scanner.Scanner` with a catalogue. From a terminal: `preen scan files --images`.

## Similar photos

`Images` lists pictures by the ending of the name, from 50,000 bytes, at most 20000 with the largest first. No
picture is read. The walk is that of the duplicate scan. Each picture has `FileID` (device, inode, size, change
time), so that the window can check that it opened the listed file. A RAW file and the JPEG or HEIC of its name
share `Shot`; `Live` marks a picture with a `.mov` of its name. A picture that Downloads also lists stays in
Downloads and names `similar-photos` in `AlsoIn`. `Images` and `Duplicates` are never asked together.

## Browser data

`browser.go` lists the groups `browser-history` and `browser-cookies` of the module `privacy`,
from the table in `paths/browser.go`. No file of a browser is opened.

- One item for each profile and kind, at most 64 profiles in a place. `Item.Members` names its files in the order of
  removal: for each database `-shm`, `-wal`, `-journal`, then itself. The item's `Path` is its database and is last.
- A link, a second hard link, a special file or another owner keeps the whole set back and leaves a note.
- `ReadBrowserSet` (`browserset.go`) reads that set. The executor calls it again before it moves a set.
- `Item.SetFolder` is the folder that was scanned.
- A `-journal` that is not empty, beside its database in the same set, blocks the item (`hot-journal`), unless the
  browser runs: then the usual mark stands. A stray journal blocks nothing.
- Firefox history is a line that cannot be chosen (`firefox-history`). It is in no figure.

## Plug-ins

`plugins.go` lists the group `plug-ins` of the module `extensions`: one item for each folder that
`core/paths/plugin.go` knows, below the person's `Library` and `/Library`. The person's engine lists those of `/Library` as blocked rows with
`needs_helper`: it moves nothing there, also not a plug-in that the person owns. The root engine lists them for its
own plan.

- A plug-in of `/Library` that is never removed is a row too, blocked with its reason in `BlockedBy`: a folder that
  everybody can write, another account, a link, another disk, a protected name, an Apple signature, or an identifier
  under `com.apple.` without a valid Developer ID. A plug-in of another person is only
  counted in a note. In the person's own `Library` the name of Apple blocks nothing.
- The limit of 512 in the person's `Library` does not end the look at `/Library`.
- Only `Contents/Info.plist` and the signature are read, with no link followed. Without a readable list the plug-in is
  listed by its folder name. Strings are cut and lose control characters.
- The developer is the name and Team ID of a valid signature, else "Not signed", "Signature is not valid" or
  "Signature could not be checked". `Scanner.Signer` replaces `codesig` in a test.
- `ReadBundleInfo`, `Signing`, `DeveloperText` and `ShownText` are the shared reading of a bundle. `core/extensions`
  uses them for the extensions of apps.
- A plug-in with an identifier under `com.apple.` and an Apple signature is not listed. The name alone hides nothing.
- At most 512 plug-ins are looked at. A link, another device or a folder macOS keeps closed gives a note.

## Recent items

`recent.go` lists the group `recent-items`: at most four items, "Recent apps", "Recent
documents", "Recent servers" and "Recent items of apps". No list is opened.

- `ReadRecentSet` (`browserset.go`) reads the lists of one kind by name, at most 5000 lists of apps.
- A list that is a link, has a second hard link, is a special file, has another owner or cannot be read is left out
  with a note; the others are offered. A fault of the folder itself keeps the whole item back. A plan that holds a
  list which got such a fault since the scan moves nothing.
- No item has an owner.

## Old photo libraries

The Photos caches source also lists a `*.migratedphotolibrary` or `*.migratedaplibrary` (case does not matter):
what Photos left when it took over from iPhoto or Aperture. It must be a real folder of the person, directly in
`~/Pictures`, on the home volume. It is measured and no file is read. The item is blocked as `old-library`: never
selectable, no part of the size of its group or of the Overview, also not of the bytes that rise while a scan runs
(`Item.CountedSize`), and refused by a plan. A part that cannot be
read marks it partial, shown as "at least".

## Dependencies

Uses `core/catalogue`, `core/fsx`, `core/paths`, `core/dupes` and others (`go -C core list -deps ./scanner`).
Used by `core/engine`, `core/plan`, `core/serve` and `core/cmd/preen`.

## Rules

- What is read of a file's content: property lists that say what an app, a plug-in, a container, a job, a mail
  account or the languages of the person are; the preference files checked for damage; code signatures; the manifest
  of a listed Ollama model; and, only when asked, files compared by the duplicate scan. Everything else is judged by
  name, size and time.
- Cloud-only files are never downloaded. Links are not followed.
- Photos libraries are not entered by the Files walk.

## Test

```sh
go -C core test -count=1 ./scanner
go -C core test -count=1 -tags preentest ./scanner
```

Most tests need the `preentest` tag and use a temporary home.

## Not finished

- 
