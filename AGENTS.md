# AGENTS.md

Context for AI agents working in this repository.

This is the BuildWarden vz driver (`buildwarden/buildwarden-driver-vz`), a component of the
componentization program. Its design, and the standards it follows until it
has its own, live in
[`buildwarden/buildwarden`](https://github.com/buildwarden/buildwarden):

- the program: `docs/design/componentization.md` and
  `docs/design/program-north-star.md`;
- the standards: `docs/development/README.md`;
- the Loop Contract (LOOP-01 to LOOP-09), the rules the development loop runs
  under in every repository it works in: `docs/development/loop-contract.md`,
  until it moves to
  [`buildwarden/buildwarden-ai-workflow`](https://github.com/buildwarden/buildwarden-ai-workflow), the
  loop's repository.

How work is designed, queued, reviewed and merged here is `LOOP.md` in
[`buildwarden/buildwarden-ai-workflow`](https://github.com/buildwarden/buildwarden-ai-workflow);
this repository's profile under it is [`loop-profile.yaml`](loop-profile.yaml).
Before pushing, run `make lint` and `make test`, and `make lint` with
`GOOS=darwin` and `GOOS=windows` when you touched files built for them.

## Where things are

| You need | Read |
|---|---|
| The binary's `main` | [`cmd/warden-driver-vz/`](cmd/warden-driver-vz/) |
| The driver: its commands for the kit, run, reap, doctor, images, the cgo bindings | [`internal/vz/`](internal/vz/); `command.go` maps the contract's commands |
| The image tooling | [`tools/vz-image-prep/`](tools/vz-image-prep/) |
| The entitlement `make build` signs the driver with | [`entitlements.plist`](entitlements.plist) |
| What a user reads | [`docs/guide.md`](docs/guide.md) |
| The driver's flow, as pseudocode | [`docs/how-it-works.md`](docs/how-it-works.md): a change to the flow updates it in the same change (FLOW-15) |
| The kit, `warden`, the Go relay, `warden-io` and the contract's suite | `github.com/buildwarden/buildwarden` at the version `go.mod` requires (the kit pin); `make build` and `make driver-conformance` build them from it |

The kit pin moves by an ordinary item: `go get
github.com/buildwarden/buildwarden@<commit>`, then `make tidy`. Comments
in the moved code that name a path this repository does not have, such as
`specs/driver-contract/v1.md`, mean buildwarden's. The driver imports only
the kit of buildwarden's module: `driver`, `driver/buildlink`,
`driver/drivercmd`, `driver/linuxguest`, `driver/relaysource`,
`driver/relayvm`, `driver/resolvers`, `driver/winguest`, `ledger` and
`relaycfg` (a test in `cmd/warden-driver-vz` checks). buildwarden keeps a
frozen copy of the driver until its removal; changes are made here.

## Tests

`make test` runs the unit tests and the driver contract's static tier
against the driver built for the host: off an Apple Silicon Mac, the build
with the stand-ins for its bindings. CI, on Linux only, runs `make lint` for
Linux, macOS and Windows, `make test` and `go mod tidy`. The cgo build, its
signature and the darwin-only tests run in native validation.

How `macos-vz` validates, in the item's worktrees at the pushed heads, with
no other `warden-driver-vz` on `PATH` and an image prepared in
`~/.cache/warden/images`:

1. Build: `make build`, `make test` (the darwin-only tests: live `reap`, the
   main goroutine) and `make lint`. `dist/warden-driver-vz` carries the
   entitlement (the profile's check); `dist/warden` carries none and was
   built without cgo (`go version -m`). `dist/warden driver list` shows `vz`
   at `dist/warden-driver-vz`, beside warden.
2. A build: `dist/warden build --driver vz` of a script that fetches over
   HTTPS runs to its end, `warden inspect` verifies its ledger, and
   `driver.json` names the driver, its digest and `found: beside-warden`.
3. Image prepare: `sudo dist/warden image prepare --driver vz` refreshes the
   active image in place, installing `warden-io` from beside the driver, and
   a build from it passes with `prepared by warden dev`. A session that
   cannot run `sudo` gives the step back with the reason.
4. Ends: `kill -9` of `warden` mid-build, after which the driver tears down
   by itself; `kill -9` of the driver alone, after which `warden` reaps; the
   driver stopped with `kill -STOP` and `warden` killed, after which `warden
   clean --driver vz` kills the `run` process and the relay and removes the
   work directory, and a second clean removes 0. After each, no
   `warden-driver-vz run`, VM process, `warden-relay-<id>` or
   `warden-vz-<id>-*` is left (`ps -A -ww -o pid,ppid,lstart,args`).
5. The suite: `make driver-conformance`, both tiers, the flags used recorded.
6. Comparison: `doctor`, `image list`, `image verify` and case 2's output
   against buildwarden's `make build` at the pin on the same Mac (its warden
   and its copy of the driver): they differ only in paths, build IDs,
   digests and the bug address.
7. The build link: `make build-link`, which needs no `sudo` and no other
   macOS VM running, exits 0: no line fails and every case ran, a
   `relay-side` line being neither (the guide's "The build link", DRV-83).
   Its evidence directory, which it names last, is the step's.

## Working here

- `program/componentization` is the program trunk. It is not a trunk: it moves only by
  merged pull requests, and no agent pushes to it directly, force-pushes it or
  deletes it.
- Never push `main`, force-push, or delete a remote branch (FLOW-16, FLOW-17).
- Agent sessions are recorded only to `buildwarden/buildwarden-sessions` (FLOW-18):
  `.entire/settings.json` names it, and the `sessions-private` check enforces
  it.
