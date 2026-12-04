# Review habits

Read the diff top to bottom before approving. Check that new code has tests and
that the tests fail without the change. Look at the security of each input that
comes from outside the program. Write comments that say why, not what.

Tools: `npx prettier@3.2.0 --check .` formats the web files, and `go vet ./...`
checks the Go files. The project lives in ~/Sites and the notes in ~/Documents.
