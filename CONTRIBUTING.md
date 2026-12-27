# Contributing

## Run the tests

You need macOS, Go 1.27 and Xcode. Run these from the root of the repository.

A test must never write into your real home folder. Run Go and Swift tests only through
`app/Tools/safe-test.sh`, which refuses every such write; `make test` does so.

```sh
cd core && ../app/Tools/safe-test.sh go test ./...                  # the engine
cd core && ../app/Tools/safe-test.sh go test -tags preentest ./...  # the engine with its test seams
app/Tools/safe-test.sh swift test --package-path app                # the window and the extensions
make vet                                                            # go vet, gofmt, swift build, source check
make test                                                           # engine, app and script tests
```

No test needs a secret. Use made-up data.

The first Swift build fetches the public package [odin-swift](https://github.com/iRavenIO/odin-swift).

## A pull request needs

- One change, with its tests. A change at a safety check has a test that shows what is refused.
- Passing tests.
- A README update in the same commit when the change makes it untrue.
- Plain English in code comments and documents.
- No secret and no real personal data in code, tests or commit messages.

Your contribution is under the Apache License 2.0 (see `LICENSE`).

Report a security hole privately, not in a pull request or issue. See [SECURITY.md](SECURITY.md).
