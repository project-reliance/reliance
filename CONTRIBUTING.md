# Contributing

reliance is an open experiment in checking code that coding assistants write against an agreement that a person approved. Questions, ideas, experiments, bug reports, test cases and fixes are all welcome. It is a proof of concept, so expect its interfaces to change.

The README lists [ways to help](README.md#ways-to-help), including open questions that nobody has answered yet.

## Before you start

Open an issue before a change to the data format (`docs/format.md`), the interface (`docs/interface.md`) or the meaning of a check. Describe the problem, the proposed behavior and how it can be tested. Small fixes can go straight to a pull request.

## Development

You need Go 1.26 on Linux, and Python 3 for the check of the paper's numbers in `make gate`.

```sh
git clone https://github.com/project-reliance/reliance.git
cd reliance
make gate
```

`make gate` runs gofmt, `go vet`, `go test -race` and the build. A pull request must pass it.

## Rules for changes

- Write the test first, and see it fail for the right reason.
- Use only the Go standard library. The one exception is `go.starlark.net`. A new module needs an issue first.
- Read documents from outside with the strict decoder of `internal/format`, never with `encoding/json`.
- No panics on any input. Return an error instead.
- A value that a specification document shows byte for byte is tested byte for byte.
- Comments say what the code is for and why, in plain English.

## Commits and pull requests

- Use Conventional Commits: `feat:`, `fix:`, `test:`, `docs:` or `chore:`, with an optional scope, such as `fix(store): ...`.
- The body says what the change does and why, in two or three sentences.
- Keep each pull request to one change.

By contributing, you agree that your contribution is licensed under the Apache License 2.0.
