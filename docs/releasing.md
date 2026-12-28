# Releasing

A release takes two steps: a pushed tag makes a draft release on GitHub, and
one command on an Apple Silicon Mac builds the driver, puts it in the draft and
publishes it. The driver builds on such a Mac only, and GitHub's are not used.

## The tag

| Tag | On | Published as | Who can push it |
|---|---|---|---|
| `vX.Y.Z-dev.N`, `vX.Y.Z-rc.N`, N from 1 | `program/componentization` | a GitHub pre-release, never marked latest | anyone with write access to this repository |
| `vX.Y.Z` | `main` | a release | only whom the repository's rule `release tags reserved` lets by: an admin of the organization, and the one GitHub app it names |

These are the relay's rules too. A second rule, `tags immutable`, lets nobody
move or delete a tag. Whoever has write access can also publish the draft: no
other approval is asked for.

Versions start at 1.0.0: the first pre-release is `v1.0.0-dev.1`. The version is
the tag's without its `v`, and the driver's `describe` gives it.
[`release.yml`](../.github/workflows/release.yml) refuses any other tag, and a
tag on another branch.

## What a release holds

| File | What | Made by |
|---|---|---|
| `warden-driver-vz-darwin-arm64` | The driver itself, for the one host it runs on, a Mac with Apple silicon | `make release` |
| `registry-entry-vz-darwin-arm64.json` | Its entry for a driver registry: what its `describe` states, its address in the release and its SHA-256 digest | `make release` |
| `third-party-licenses.txt` | The licence texts of everything in the driver | `release.yml` |

The driver holds Go code alone, the `warden-io` of the macOS image included,
under the Apache, MIT and BSD licences. It downloads the relay and macOS and
holds neither, so a release has no source to offer.

A tag is never moved and a published release never replaced: a fault is fixed by
a new version.

## To release

The Mac needs Go, the Xcode Command Line Tools and `gh`, GitHub's command line,
signed in (`gh auth login`) as someone who can write to this repository.

1. Tag a commit of the branch whose `ci` is green, and push the tag, alone:

   ```sh
   git tag v1.0.0-dev.1 <commit>
   git push origin v1.0.0-dev.1
   ```

2. Wait for the tag's `release` run on the Actions page. It leaves the draft,
   with its notes and the licence texts. Do not publish it by hand: it has no
   driver yet.
3. On the Mac, in a clone of this repository:

   ```sh
   git checkout v1.0.0-dev.1
   make release TAG=v1.0.0-dev.1
   ```

`make release` ([`release.sh`](../tools/release/release.sh)) takes a new clone of
the tag from GitHub, so that nothing uncommitted on the Mac can be in a release.
There it builds the driver with the version of Go that `go.mod` names, and with
nothing of the shell's environment but `PATH`, `HOME`, `TMPDIR`,
`CODESIGN_IDENTITY` and the proxies (`HTTPS_PROXY`, `NO_PROXY`), signs it
with the virtualization entitlement, and stops unless the signature holds, the
file itself says that it was built from the tag's commit with nothing changed,
and the driver contract's static checks pass on it. It then makes the entry from
the driver's own `describe`, uploads both files, and publishes once the draft has
exactly the three files, with the digests GitHub gives being those of the files
it checked.

The signature is ad hoc unless `CODESIGN_IDENTITY` names a certificate, as with
`make build`. The file is not notarized, and the notes say so.

## When something fails

Until its last step the release is a draft, which only those with write access
see. So whatever stopped `make release`, run it again: it builds anew and
replaces the files an earlier run left.

| It says | Do |
|---|---|
| `GitHub shows this login no draft release` | Wait for the tag's `release` run, or run it again from the Actions page with **Re-run failed jobs**; `gh auth status` shows who is signed in |
| `has more than one release` | Re-run the tag's `release` run (**Re-run all jobs**), which makes its one draft anew |
| `is already released` | Nothing, when an earlier run did publish it: the release is whole. Otherwise tag another version |
| `is not that of <commit>` | Check the tag out, with no change to `tools/release/release.sh` |

A fault in the code needs a new version: the one that failed stays unused, and
its draft can be deleted on GitHub.

## A dry run

`make release-dry-run`, on the Mac, builds, signs and checks the checkout's
commit the same way, as version `0.0.0-dryrun`, which no tag can release. It
leaves the driver and its entry, whose address does not exist, in `dist/release`,
and asks GitHub for nothing. Changes not committed are not in it.

A pull request labelled `release` gets a dry run of GitHub's half, on its own head
and again at each push: the licence texts and the notes, kept for 14 days as the
run's artifact `draft`. It makes no draft release.
