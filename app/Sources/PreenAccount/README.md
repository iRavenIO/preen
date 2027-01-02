# app/Sources/PreenAccount

The one part of Preen that talks to a server. It is a Swift library in the package `app`. It signs a person in
to the server with a password or through a provider, reads `app.json` of the server and the newer data files of
one shared space. `PreenKit` holds the models and the words; this directory holds only the connection.

## Files

| File | What it does |
|---|---|
| `OdinConnector.swift` | The network side of `ServerModel` |
| `ServerFactsFetch.swift` | Reads `app.json`: at most 4 KiB, 15 s, no redirect to another host. A 404, another answer and no answer are told apart |
| `AccountConfig.swift` | One server: address, client, space. Makes the service and, with a space, the source. The scope `muninn.user` only with a space |
| `OdinAccount.swift` | `AccountService` over the library. An error keeps only its kind, never the server's words |
| `SessionStores.swift` | A locked Keychain is seen before a sign-out. The release of an earlier session: the removal is waited for, the revoke is not |
| `OdinData.swift` | `DataSource`: reads `index.json` with a limit, downloads a file and stops above the size named, after 900 s, or after 60 s of silence |

## Rules

- Facts only (`capture: .facts`): no trace and no content. `app.json` is asked for with the fixed headers
  `User-Agent: Preen` and `Accept-Language: en`.
- No password is kept. To learn that an address is proved, the app signs in anew with what the person typed: the server never moves a waiting
  direct sign-in. The library hides the secret of its sign-in, so to send the mail again after a password sign-in the app starts one of its
  own. After a second factor the mail cannot be sent again.
- A password that somebody else set is good only for choosing an own one. The sign-in asks for it (`newPassword`) and then goes on.
- The providers come from `ways.providers` of the start answer. The server names them only for a sign-in in the browser, so a direct
  sign-in lists none and the password is the only way. An empty list is a normal case.
- The space is only read. The person needs the scope `muninn.user`, which the server gives the client.
- The session is kept in the Keychain by the library. The mail address is not stored: it comes from the session.
- The signature of a file is checked by the engine and the helper, not here.
- This directory changes no file itself. The library writes the download, and the engine removes it.

In a debug build `PreenKit/ServerSetting.swift` may read `PREEN_SERVER_ADDRESS`, `PREEN_SERVER_CLIENT` and
`PREEN_SERVER_SPACE`. A release build never does.

## Use

```sh
swift build --package-path app --target PreenAccount
swift test --package-path app --filter PreenAccountTests
```

## Dependencies

[odin-swift](https://github.com/iRavenIO/odin-swift), Apache-2.0, pinned by the commit of its version 0.6.1 in `app/Package.swift`,
and `PreenKit`. The app `Preen` depends on this directory.

## Not finished

Never run against a real installation. Tested with a made-up server on 127.0.0.1.
