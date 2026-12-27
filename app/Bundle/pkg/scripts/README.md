# Installer scripts

The two scripts the installer of Preen runs. They belong to the package described in [the folder above](..).

| File | What it does |
|---|---|
| `preinstall` | Asks a running Preen of the person at the console to quit and waits up to 10 seconds. It never kills anything |
| `postinstall` | Opens `/Applications/Preen.app` for the person at the console |

Both run as root and act as the person at the console. With no person there they do nothing, and neither ever fails
the installation.

`app/Tools/make-pkg.sh` hands `pkgbuild` a copy of these two files only, so this README is not in the package, and it
fails if it is. Both files must stay executable. To check their syntax: `sh -n preinstall && sh -n postinstall`.
