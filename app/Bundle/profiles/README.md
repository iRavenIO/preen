# app/Bundle/profiles

The three Developer ID provisioning profiles of a release. A provisioning profile is a file from Apple that
says which special rights (entitlements) a program of one team may claim.

| File | For | Right it allows |
|---|---|---|
| `app.provisionprofile` | `Preen.app` | Installing system extensions and using the network filter |
| `monitor.provisionprofile` | The monitor extension | Endpoint Security, for real-time protection |
| `filter.provisionprofile` | The network filter extension | Filtering network connections |

## They are no secret

Every signed copy of Preen carries its profile as `embedded.provisionprofile`. Anyone who downloads the app
can read it. A profile holds public certificates and no private key, so nobody can sign with it.

## Use

```sh
SIGN_ID=<identity> APP_PROFILE=app/Bundle/profiles/app.provisionprofile \
  MONITOR_PROFILE=app/Bundle/profiles/monitor.provisionprofile \
  FILTER_PROFILE=app/Bundle/profiles/filter.provisionprofile make app
```

The release workflow uses these three files. A fork with its own Apple team must make its own.

## When they must be renewed

- The "Developer ID Application" certificate inside all three ends on **2027-02-01**. The profiles themselves
  run until 2044, but a new certificate needs new profiles. Renew before that date.
- Renew also when the certificate is revoked, or when an app id or one of its rights changes.

Check the date of a file:

```sh
security cms -D -i app/Bundle/profiles/app.provisionprofile |
  plutil -extract DeveloperCertificates.0 raw -o - - | base64 -D | openssl x509 -inform der -noout -enddate
```

## How to make a new one

1. In Apple's developer portal, make a new "Developer ID Application" certificate (and "Developer ID Installer"
   if it ends too). Take the newer intermediate (G2) when the portal asks.
2. Under Profiles, make one profile of the type "Developer ID" for each of the three app ids, with that
   certificate.
3. Put the three files here under the same names.
4. Export each certificate with its private key into its own `.p12` and set the secrets again (see
   `.github/workflows/README.md`).
5. Run `app/Tools/check-profile-test.sh`, then build with the command above.

`app/Bundle/README.md` lists the app ids and their rights.

## Not finished

Nothing warns before the certificate ends.
