#!/bin/sh
# The Mac's half of a release (docs/releasing.md), which make release and make
# release-dry-run run on an Apple Silicon Mac:
#
#   release.sh <tag>      build, sign and check the driver of a pushed tag, add
#                         it and its registry entry to the draft release that
#                         release.yml made for the tag, and publish it
#   release.sh -dry-run   the same build and checks of this checkout's commit,
#                         as version 0.0.0-dryrun, into dist/release; it asks
#                         GitHub for nothing and changes nothing there
#
# What it builds is never this checkout's files but a new clone of the commit,
# so that nothing uncommitted, untracked or ignored here can be in a release.
# Until its last step the release is a draft, which only those who can write to
# the repository see: a run that fails anywhere before is just run again.
#
# It is plain sh, as macOS's own shell is too old for much of bash.
set -eu

repo=buildwarden/buildwarden-driver-vz
file=warden-driver-vz-darwin-arm64
entry=registry-entry-vz-darwin-arm64.json
licenses=third-party-licenses.txt

fail() {
	echo "release: $*" >&2
	exit 1
}

if [ $# -ne 1 ] || [ -z "$1" ]; then
	echo "usage: release.sh <tag> | release.sh -dry-run" >&2
	exit 2
fi
tag=$1
[ "$(uname -s)/$(uname -m)" = Darwin/arm64 ] ||
	fail "the vz driver builds only on an Apple Silicon Mac"

root=$(CDPATH= cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' HUP TERM
src=$work/src
files=$work/files

if [ "$tag" = -dry-run ]; then
	commit=$(git -C "$root" rev-parse HEAD)
	git clone -q --no-checkout "$root" "$src"
	git -C "$src" checkout -q --detach "$commit"
else
	command -v gh > /dev/null ||
		fail "it needs gh, GitHub's command line: brew install gh, then gh auth login"
	git clone -q --no-checkout "https://github.com/$repo.git" "$src"
	git -C "$src" checkout -q --detach "refs/tags/$tag" ||
		fail "GitHub has no tag $tag: push it first"
	commit=$(git -C "$src" rev-parse HEAD)
fi
cmp -s "$0" "$src/tools/release/release.sh" ||
	fail "this checkout's tools/release/release.sh is not that of $commit, which it is to release: check that commit out, clean, and run it again"

# clean runs a command that builds, signs or checks the driver, every one of
# them, with the environment written here and nothing else of the caller's: a
# setting of Go's, the C compiler's or the SDK's would change the file, and
# make's own MAKEFLAGS, as make -i release exports it, would skip a check, with
# nothing later to show either. Go is the version go.mod names, whose licence
# release.yml put in the draft; an installed Go that is another downloads it.
# The caller's PATH finds the tools, HOME the caches and the keychain, and the
# proxies the downloads, which Go verifies. gh runs outside it, with whatever
# its login needs.
toolchain=go$(awk '$1 == "go" { print $2 }' "$src/go.mod")
clean() {
	env -i PATH="$PATH" HOME="$HOME" GOENV=off GOWORK=off GOTOOLCHAIN="$toolchain" \
		${TMPDIR:+"TMPDIR=$TMPDIR"} \
		${CODESIGN_IDENTITY:+"CODESIGN_IDENTITY=$CODESIGN_IDENTITY"} \
		${HTTPS_PROXY:+"HTTPS_PROXY=$HTTPS_PROXY"} \
		${https_proxy:+"https_proxy=$https_proxy"} \
		${NO_PROXY:+"NO_PROXY=$NO_PROXY"} \
		${no_proxy:+"no_proxy=$no_proxy"} \
		"$@"
}

if [ "$tag" = -dry-run ]; then
	version=0.0.0-dryrun
else
	version=$(cd "$src" && clean go tool driver-release check-tag "$tag")
	# As "<draft> <id>", a line for each. GitHub lists a draft only to a login
	# that can write.
	release=$(TAG=$tag gh api --paginate "repos/$repo/releases" \
		--jq '.[] | select(.tag_name == env.TAG) | "\(.draft) \(.id)"')
	case $release in
	"") fail "GitHub shows this login no draft release of $tag: the tag's release run makes it (docs/releasing.md, \"A failed run\"), and gh must be signed in as someone who can write to $repo" ;;
	*"
"*) fail "GitHub has more than one release of $tag: re-run the tag's release run, which makes its one draft anew" ;;
	"true "*) id=${release#true } ;;
	*) fail "$tag is already released, and a release is never replaced: tag another version" ;;
	esac
fi

# make sign only warns when codesign fails, so the signature is checked here.
clean make -C "$src" build VERSION="$version"
clean make -C "$src" test-assets
driver=$src/dist/warden-driver-vz
clean codesign --verify --strict "$driver"
clean codesign -d --entitlements - "$driver" 2>&1 | grep -q com.apple.security.virtualization ||
	fail "the driver is not signed with the virtualization entitlement"
# What Go recorded in the file itself: the commit it was built from, with
# nothing changed.
built=$(clean go version -m "$driver")
case $built in
*"vcs.revision=$commit"*"vcs.modified=false"*) ;;
*) fail "the driver does not say that it was built from $commit with nothing changed: $built" ;;
esac
clean make -C "$src" driver-conformance DRIVER=dist/warden-driver-vz \
	DRIVER_CONFORMANCE_FLAGS="--tier static"

# That same file, by its name in a release, and its entry, from its own
# describe.
mkdir "$files"
cp "$driver" "$files/$file"
(cd "$src" && clean go tool driver-release entry -name vz -o "$files" \
	-url "https://github.com/$repo/releases/download/v$version" "$files/$file")

if [ "$tag" = -dry-run ]; then
	rm -rf "$root/dist/release"
	mkdir -p "$root/dist"
	cp -R "$files" "$root/dist/release"
	echo "release: dry run of $commit: dist/release has the driver and its entry; nothing was published"
	exit 0
fi

# --clobber replaces what an earlier run left in the draft. Then the draft must
# hold the three files of a release and no other, and GitHub's own digests be
# those of the files checked above.
gh release upload "$tag" --repo "$repo" --clobber "$files/$file" "$files/$entry"
digest() { shasum -a 256 "$files/$1" | cut -d' ' -f1; }
want="$entry sha256:$(digest "$entry")
$licenses
$file sha256:$(digest "$file")"
have=$(LICENSES=$licenses gh api "repos/$repo/releases/$id/assets" --jq 'sort_by(.name)[] |
	if .name == env.LICENSES then .name else "\(.name) \(.digest)" end')
[ "$have" = "$want" ] || fail "nothing is published: the draft of $tag has
$have
and must have
$want"

# A tag with a suffix is a pre-release, and never the latest.
pre=false latest=true
case $tag in *-*) pre=true latest=false ;; esac
gh release edit "$tag" --repo "$repo" --draft=false --prerelease=$pre --latest=$latest
echo "release: $tag is published: https://github.com/$repo/releases/tag/$tag"
