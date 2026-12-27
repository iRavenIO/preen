# app/Tests/PreenAccountTests

Tests of `app/Sources/PreenAccount`. They start a made-up Odin on 127.0.0.1 and keep the session in memory.
Without the variables below they use no network, no Keychain and no file of the person.

| File | What it does |
|---|---|
| `Server.swift` | The made-up server |
| `LiveServerTests.swift` | A whole account against a real Odin server on this Mac, skipped without the two variables below (`PREEN_LIVE_CLIENT` gives the client id when the server has no `/app.json`). `LiveRefusalTests`: a made-up account is refused by the server in `PREEN_LIVE_REFUSAL`, skipped without it |
| `ServerTests.swift` | The address, managed settings, `app.json`, a change of the server or client and the old session |
| `AccountTests.swift` | Passwords, second factor, the ways offered, registration and the look for a proved address, closing the provider's sheet, no password kept, sign-out from elsewhere, the files of the space |

```sh
swift test --package-path app --filter PreenAccountTests
```

`LiveServerTests` takes a server below `.localhost` and its mail catcher (Mailpit). It makes an account with a made-up address and deletes it.

```sh
PREEN_LIVE_ADDRESS=https://preen.localhost:8443 PREEN_LIVE_MAIL=http://127.0.0.1:8025 \
  swift test --package-path app --filter LiveServerTests
```

`LiveRefusalTests` runs against any server:

```sh
PREEN_LIVE_REFUSAL=https://<server> swift test --package-path app --filter LiveRefusalTests
```
