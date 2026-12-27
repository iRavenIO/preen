# fonts

The font of the app's name, titles and large numbers, part of `app/Bundle`.

| File | What it is |
|---|---|
| `schibsted-grotesk-latin-wght-normal.woff2` | Schibsted Grotesk, Latin letters only, variable weight |
| `schibsted-grotesk-LICENSE.txt` | Its licence, the SIL Open Font License 1.1. `THIRD-PARTY-NOTICES` holds it too |

`make app` copies both to `Contents/Resources/fonts/`. `app/Sources/PreenUI/BrandFont.swift` registers the font from
there; a debug build outside the app reads it from this directory. The licence stays beside the font.
