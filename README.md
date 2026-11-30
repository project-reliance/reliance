# reliance

reliance checks code written by a coding assistant against an agreement that a person approved. The agreement is a table of the allowed outcomes for every input in a finite scope. The check is exact: the code runs on every input, and each outcome is compared with the table.

**Status: proof of concept.** It is under active development, its interfaces change, and it is not meant for production use.

## Why

An assistant is not a compiler. The same request in English can give different code on each run, so the request cannot be the source of truth. reliance moves that role to the agreement:

- Where the readings of a request differ, it asks the person about concrete cases and records the answers.
- The approved agreement is the reference that any assistant, in any session, works against.
- Code is accepted only when the exact check passes, and the build uses only the bytes that passed.

## Example

Request: "Engineers can deploy from 9 to 5 on weekdays, unless there is a release freeze. Admins can deploy at any time."

- The input is a day, a freeze flag, a role and a time in steps of 30 minutes: 2,016 cases.
- Four reasonable readings of the sentence disagree on 341 of them.
- Two questions settle it: an engineer at 17:00 on a Monday, and an admin at midnight during a freeze.
- A rewrite that treats everyone who is not an admin as an engineer gives the right answer on both question cases. The check refutes it on 80 cases. The first is a contractor on Monday at 09:00 with no freeze: the agreement says refused, the code says allowed.

The files are in [examples/deploy-window](examples/deploy-window). `internal/agreement/deploy_test.go` runs the agreement part in a test, and the demo below runs the whole story.

## What works today

- The data format: canonical text and hashes, scope descriptions, agreement tables, coverage and the exact function check ([docs/format.md](docs/format.md)).
- A content-addressed store and the `judge` command.
- The Starlark dialect and the runtime profile. Generated code runs in a worker process with a seccomp filter, Landlock and resource limits.
- Agreements: questions, answers, combining candidates, and adoption signed with the maintainer's SSH key.
- A local service that owns the store, on a unix socket. It knows each caller by the account it runs under, and each account has one role: maintainer, assistant or build.
- `reliance review`, the maintainer's console, which shows the questions and records the answers and the adoption.
- `reliance-mcp`, an MCP adapter that coding assistants use to propose readings, read the agreement and submit code.
- `reliance accept` and `reliance call`, for the build: accept takes only the exact bytes that passed the check, and call runs the accepted release on one input.
- `reliance layer check`, which checks the accounts, groups, sudo rules, owners and modes of a setup.

## Build and test

Requires Go 1.26 on Linux, and Python 3 for the check of the paper's numbers.

```sh
make gate    # gofmt, go vet, go test -race, and the build
make build   # writes bin/reliance, bin/reliance-mcp and bin/reliance-demo
```

The only module outside the Go standard library is the Starlark interpreter, `go.starlark.net`, pinned in `go.mod`.

## Run the demo

The demo plays the deploy window story with each party under its own Linux account, through the real service, console and adapter. The assistant steps are written by hand and saved, so the run needs no model and gives the same story each time. After the story, it runs attack checks against the setup, each with a control that shows the check can pass.

It changes the machine, so use a throwaway virtual machine or container. It needs root, and these accounts, each a member of the group `rltest-clients`: `rltest-service`, `rltest-asst-a`, `rltest-asst-b` and `rltest-ci`. The setup creates the maintainer account `rltest-maint` and its key, `/opt/reliance`, `/etc/reliance` and `/var/lib/reliance`. One attack check adds a sudo rule for a moment and removes it.

```sh
make build
sudo demo/run.sh               # in a network namespace with no interface up
sudo demo/run.sh --network-on  # where no namespace can be made, such as a rootless container
sudo demo/teardown.sh          # before the next run; keeps the accounts and the key
```

The run ends with status 0 only when the story ran as told and every attack check passed. It prints a folder that holds the transcript, a summary, the setup check and the attack results.

## Limits

These are the known limits of this stage. The demo prints them too.

- A registry put back to an older copy, or removed and made again after `layer.json` is removed, is not detected.
- `reliance layer check` sees the setup at the time it runs. A later change is not detected, and access control lists are not read.
- A decision cannot be replaced. A wrong answer needs a new task.
- One machine, one store and one revision per task.
- The registry keeps the receipts of every project in one list that only grows, and every request reads it. Many submissions slow every project, and a registry past 64 MiB no longer reads.
- The console shows up to five rows of each clause, not the whole table. With one candidate no question is asked, so the maintainer reads only the statements and those rows.
- A change of the key in the trust file damages every adopted task for good, because the service checks each adoption signature against the key the trust file holds now.
- Workers run as the service account, which owns the store, so the store rests on the worker restriction (interface section 7).
- `reliance layer check` reads accounts and groups only from `/etc/passwd` and `/etc/group`, not from other sources such as LDAP.
- `reliance accept` hashes the file it is given. The build must accept a copy that only it can write, and build from that copy.
- The maintainer account owns the trust file and holds the signing key, so no assistant and no other untrusted code may run as it. The demonstration's key has no passphrase.
- The demonstration runs programs from its checkout as root, so the checkout must be writable only by the administrator.

## Layout

| Path | Contents |
| --- | --- |
| `cmd/reliance` | The command: service, console, build commands, setup check, judge |
| `cmd/reliance-mcp` | The adapter for coding assistants |
| `cmd/reliance-demo` | The driver of the saved demo |
| `internal/format` | Values, canonical text, the strict decoder, documents |
| `internal/scope`, `internal/table` | Scopes, tables, coverage and the exact check |
| `internal/judge` | The `judge` command |
| `internal/store` | The content-addressed store |
| `internal/dialect`, `internal/profile` | The Starlark dialect and the runtime profile |
| `internal/worker` | Restricted worker processes for generated code |
| `internal/build`, `internal/tabulate` | Building scopes, agreement tables and code tables from Starlark |
| `internal/agreement` | Questions, decisions, combining and adoption |
| `internal/sshsig` | The approval signature check |
| `internal/layer`, `internal/service` | What the service keeps in the store, and the service |
| `internal/wire`, `internal/proto` | The socket and its messages |
| `internal/console`, `internal/layercmd` | The console and the commands that talk to the service |
| `demo`, `examples` | The demo scripts and the deploy window example |
| `docs` | The data format and the interface |
| `docs/paper` | The paper on where the boundary for machine-written code belongs, its prototype and the prototype's output |

## Ways to help

reliance is an open experiment, and anyone who wants to explore the idea is welcome. The paper [Delegation, Not Compilation](docs/paper/delegation-not-compilation.md) explains the idea, measures the limits of this stage, and gives the design of the next one. These are good places to start:

- Run the demo on a throwaway machine and report what breaks, or what is unclear.
- Point your own coding assistant at `reliance-mcp` and see how well it proposes readings and writes code against an adopted agreement.
- Work on an open question:
  - How an assistant should propose readings, so that an ambiguity no reading covers is not missed.
  - Agreements that allow more than one outcome for a case (permissions), and replacing a decision.
  - Scopes too large to check case by case, and code with effects.
  - Languages other than Starlark.
  - The predictions in section 8 of the paper, such as whether people reject licenses that their intent breaks. None of them has been tested with people.

Open an issue to discuss an idea before a large change. See [CONTRIBUTING.md](CONTRIBUTING.md) for how to build and test, and report security problems as described in [SECURITY.md](SECURITY.md).

## License

Apache License 2.0. See [LICENSE](LICENSE).
