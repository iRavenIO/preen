# Phase 8: Updates and server slots

Date: 2026-12-03. Part of `docs/plans/2026-12-03-whole-system.md`, phase 8, with Kousha's answers 5 (data in
Preen's signed format, the server sends newer files later), 7 (no server yet: build the slot, not the
server) and 12 (one tag at the end, on Kousha's word).

## 1. Data feed slot

Phase 2 built the local slot (`~/Library/Application Support/Preen/data/` and the helper's copy) and the
"Update from server" button, shown but off. This phase adds the client side, still with no server:
- A feed address constant, empty. While it is empty the button stays off with "No update server yet."
- When set: the engine fetches `<feed>/index.json` over HTTPS (at most 64 KiB, 10 second limit): per kind,
  the newest version and its file name. A newer version is downloaded (at most the format's body limit),
  checked with `datafile.Decode` (signature, kind, version newer than the installed one, `min_preen`), and
  installed with `datafile.Install`. A file that fails any check is dropped and the old one stays.
- Nothing else is sent: no Mac id, no list of findings, no counts.
- Tests against a local HTTPS test server: newer file installed, older refused, bad signature refused,
  wrong kind refused, oversize refused, server down leaves the old file.

## 2. Preen's own update

The same shape as the app updater of phase 6, for Preen itself:
- Feed constant, empty until the server exists; while empty, Settings shows the version and "Updates come
  from the Homebrew cask or the release page."
- When set: a signed feed (EdDSA with a Preen key kept in Vault, public key in the app), the archive
  checked against it, the new app's code signature valid with the same Team ID, the helper's version
  check (phase 1) kept, then the old app to the Trash and the new one in place, with the person's yes.

## 3. Homebrew cask

A cask file written into the repo (`packaging/homebrew/preen.rb`) from the release script: version, the
release archive's URL and SHA-256, `depends_on macos: ">= :tahoe"`, `zap` stanza listing Preen's own
folders. Publishing it to a tap is an outward step and needs Kousha's yes.

## 4. The end of the work

1. Build the app (`make app`) and the helper, signed, and install with the existing install script on
   Kousha's word (the install is a real-world action).
2. Write the full hand test list in `docs/plans/hand-tests.md`: every test marked "built, not run", with
   its exact command or steps, from phase 1 to phase 8.
3. Ask Kousha the open questions in one numbered message.
4. Tag once, on his word.
