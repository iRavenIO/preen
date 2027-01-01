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
- Two new certificates, one of each kind, exist since 2027-01-01. They end on **2028-01-31**. The three files here
  and the secrets of the release workflow do not hold them yet.
- From then on, renew every year, in January at the latest. Apple issues these certificates for about one year.
  The portal offers no longer time.
- Do not revoke an old certificate. A revoked certificate stops every installed copy that was signed with it.

What the end of a certificate means, by Apple's
[help page](https://developer.apple.com/help/account/certificates/create-developer-id-certificates):

| What | After the end |
|---|---|
| An installed Preen, and the app in a `.dmg` | Works, because it was signed while the certificate was valid |
| A `.pkg` that was already published | Does not open any more. It must be signed again with the new certificate |
| A new version | Cannot be signed with the old certificate |
- Renew also when the certificate is revoked, or when an app id or one of its rights changes.

Check the date of a file:

```sh
security cms -D -i app/Bundle/profiles/app.provisionprofile |
  plutil -extract DeveloperCertificates.0 raw -o - - | base64 -D | openssl x509 -inform der -noout -enddate
```

## How to make a new one

1. In Apple's developer portal, make a new "Developer ID Application" and a new "Developer ID Installer"
   certificate, each from a request file (CSR) with a key of its own. Only the account holder can do this. Apple
   allows five of each kind. The portal issues them from the G2 intermediate, which ends on 2031-09-17.
2. Under Profiles, make one profile of the type "Developer ID" for each of the three app ids, with that
   certificate.
3. Put the three files here under the same names.
4. Export each certificate with its private key into its own `.p12` and set the secrets again (see
   `.github/workflows/README.md`).
5. Run `app/Tools/check-profile-test.sh`, then build with the command above.

`app/Bundle/README.md` lists the app ids and their rights.

## Not finished

Nothing warns before the certificate ends.
