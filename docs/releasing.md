# Releasing

A tag makes a release, with no other approval: GitHub builds the driver on a
Mac, signs it, checks it and publishes it. Push one tag at a time.

## The tag

| Tag | On | Published as | Who can push it |
|---|---|---|---|
| `vX.Y.Z-dev.N`, `vX.Y.Z-rc.N`, N from 1 | `program/componentization` | a GitHub pre-release, never marked latest | anyone with write access to this repository |
| `vX.Y.Z` | `main` | a release | only whom the repository's rule `release tags reserved` lets by: an admin of the organization, and the one GitHub app it names |

These are the relay's rules too. A second rule, `tags immutable`, lets nobody
move or delete a tag.

Versions start at 1.0.0: the first pre-release is `v1.0.0-dev.1`. The version is
the tag's without its `v`, and the driver's `describe` gives it.
[`release.yml`](../.github/workflows/release.yml) refuses any other tag, and a
tag on another branch, before it builds anything.

## What a release holds

| File | What |
|---|---|
| `warden-driver-vz-darwin-arm64` | The driver itself, for the one host it runs on, a Mac with Apple silicon |
| `registry-entry-vz-darwin-arm64.json` | Its entry for a driver registry: what its `describe` states, its address in the release and its SHA-256 digest |
| `third-party-licenses.txt` | The licence texts of everything in the driver |

The driver is built on GitHub's `macos-26` runner, a Mac with Apple silicon,
by `make build`, with the version of Go that `go.mod` names. No other workflow
uses GitHub's Macs, and neither do CI and the tests. The release stops there
unless, on that exact file:

- the guest file inside is whole and runs;
- the signature holds, with the virtualization entitlement;
- the file says that it is for macOS 13 or later, and that it was built from the
  tag's commit with nothing changed;
- the driver contract's static checks pass, and its entry is what its
  `describe` gives.

It is published once the draft has exactly the three files, with the digests
GitHub gives being those of the files the build left. No macOS build is run with
it: GitHub's Macs are VMs, which cannot start another. That is for native
validation, with a dry run's file (`AGENTS.md`, "Tests").

The signature is ad hoc, as GitHub is given no certificate, and the file is not
notarized; the notes say so.

The driver holds Go code alone, the `warden-io` of the macOS image included,
under the Apache, MIT and BSD licences. It downloads the relay and macOS and
holds neither, so a release has no source to offer.

A tag is never moved and a published release never replaced: a fault is fixed by
a new version.

## Tagging

Tag a commit of the branch whose `ci` passed, and push the tag, alone:

```sh
git tag v1.0.0-dev.2 <commit>
git push origin v1.0.0-dev.2
```

## A dry run

Label a pull request `release`: the workflow runs everything but the tag's check
and the publishing, on the pull request's own head, and again at each push,
which cancels the run of the older head. Its version is `0.0.0-dryrun`, and its
entry names an address that does not exist. The files are kept for 14 days, as
the run's artifact `release`, which does not keep the execute permission:

```sh
run=$(gh run list -w release.yml -c "$(git rev-parse HEAD)" -L 1 --json databaseId -q '.[0].databaseId')
gh run download "$run" -n release -D dist/release
chmod +x dist/release/warden-driver-vz-darwin-arm64
```

## A failed run

Run it again from the Actions page with **Re-run failed jobs**. The publish job
takes the files the build left, for 14 days, and replaces a draft that a failed
run left. A fault in the code needs a new version: the one that failed stays
unused.
