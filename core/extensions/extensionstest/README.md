# core/extensions/extensionstest

A stand-in for `pluginkit`, below the fake root of a test build (tag `preentest`), where `core/owner` looks for it.
It is used by the tests of `core/extensions` and `core/serve`.

`New(t)` installs it. `Set` writes a list (a file named like the point), `change` (shell text that `-e` runs) or
`hook` (shell text that runs before a list). `Line` makes one line of the tool, `Calls` gives every run.

It depends on `core/paths`. The tests that use it run it:

```sh
go -C core test -count=1 -tags preentest ./extensions/...
```
