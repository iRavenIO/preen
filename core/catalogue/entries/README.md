# core/catalogue/entries

The rules of the catalogue, as YAML. Each entry says which places a module may touch and how careful Preen is
with them. The files are built into the programs. `core/catalogue` loads and checks them.

## Files

| File | What it holds |
|---|---|
| `modules.yaml` | The modules and their groups, with titles |
| `user-caches.yaml`, `user-logs.yaml`, `crash-reports.yaml` | Caches, logs and crash reports of the person |
| `browser-caches.yaml` | Caches of browsers |
| `installers.yaml`, `mail-downloads.yaml`, `ios-backups.yaml`, `trash.yaml` | Installers, mail downloads, device backups, the Trash |
| `cleanup-sources.yaml` | Groups whose items code finds: mail attachments, language files, broken preferences, Photos caches |
| `developer.yaml` | The Developer module |
| `ai-models.yaml` | AI models, one item per model, for LM Studio one per publisher, all `never-auto` |
| `virtual-machines.yaml` | Virtual machine disks, all `never-auto` |
| `tools.yaml` | The programs that own data: absolute candidate paths and commands |
| `app-locations.yaml` | Where in the home apps keep files |
| `protected-apps.yaml` | Apps that are `never-auto`, and ids that are never leftovers |
| `system-apps.yaml`, `system-places.yaml` | Places outside every home, scope root |
| `extensions.yaml` | Plug-ins |
| `privacy.yaml` | Traces of browsers |
| `file-kinds.yaml` | How the Files module names a file by its ending |

## How to use it

```go
c, err := catalogue.Default()
title := c.GroupTitle("similar-photos")
```

To add a group, add it under `groups` in `modules.yaml` with `id`, `title` and `module`.

## Rules

- A pattern that could reach a protected path or a Photos library is refused at load. A rule must not widen
  what Preen may touch.
- An entry that fails a check stops the whole load.
- Entries of scope root are read only by the root engine. They move to the person's Trash and none is ticked in
  advance.
- A tool's binary is an absolute path. `PATH` is never used.

## Depends on

`core/catalogue` embeds these files (`//go:embed entries/*.yaml`). Nothing else reads them.

## Test

```sh
go -C core test ./catalogue
go -C core test -tags preentest ./catalogue
```
