#!/usr/bin/env bash
# Builds the Hub/Agent image, pushes it to Docker Hub and prints the index
# digest to put into deploy/40, deploy/50 and deploy/60 (TASK-012 Scope 6,
# TASK-014 Scope 7).
#
# Run it on the Mac, in this repository, on the commit to publish. The person
# who runs it decides to publish: it pushes to a public repository
# (ADR-010 D3·D5). The AI session never runs it and holds no registry
# credential; this script reads none either. It assumes `docker login` was
# done beforehand and fails on the push if it was not.
#
#   scripts/build-push.sh                   build, push, print the digest
#   scripts/build-push.sh --write-manifests also rewrite image: in deploy/40, 50
#                                           and 60 in the working tree
#
# Nothing is committed here. Tell the digest to the session (or review the
# rewritten deploy files), and it is committed on the Task branch.
#
# The image is built from the clean working tree's HEAD: GIT_SHA is exactly
# that commit, so the version the binaries report is the commit they came from.
# A dirty tree is refused, because the image would then not match any commit.
set -euo pipefail

IMG=${IMG:-docker.io/leeon3345/k3s-ha-observer}
PLATFORM=linux/arm64
WRITE=no

die() {
	printf 'ERROR: %s\n' "$1" >&2
	exit 1
}

case ${1:-} in
"") ;;
--write-manifests) WRITE=yes ;;
-h | --help)
	sed -n '2,19p' "$0"
	exit 0
	;;
*) die "unknown argument: $1 (try --help)" ;;
esac

repo_root=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo_root"

command -v docker >/dev/null 2>&1 || die "docker not found (Docker Desktop on the Mac)"
docker buildx version >/dev/null 2>&1 || die "docker buildx is not available"
git rev-parse --git-dir >/dev/null 2>&1 || die "not inside a git repository"

[ -z "$(git status --porcelain)" ] ||
	die "the working tree is not clean; the image would not match any commit. Commit or stash first"

SHA=$(git rev-parse HEAD)
printf '%s' "$SHA" | grep -Eq '^[0-9a-f]{40}$' || die "HEAD is not a 40 hex character SHA: $SHA"
TAG=sha-${SHA:0:7}
BRANCH=$(git rev-parse --abbrev-ref HEAD)

printf '== build and push ==\n'
printf '  image    %s:%s\n' "$IMG" "$TAG"
printf '  commit   %s (%s)\n' "$SHA" "$BRANCH"
printf '  platform %s\n' "$PLATFORM"
printf '  This publishes to Docker Hub. Ctrl-C now to stop.\n'
sleep 5

# attestation stays at the buildx default (provenance mode=min, no SBOM):
# mode=min carries no build-arg value (ADR-010 D5). GIT_SHA is the only
# build-arg and is a commit SHA, not a credential.
log=$(mktemp "${TMPDIR:-/tmp}/build-push.XXXXXX")
trap 'rm -f "$log"' EXIT
docker buildx build --platform "$PLATFORM" \
	--build-arg "GIT_SHA=$SHA" -t "$IMG:$TAG" --push --progress=plain . 2>&1 | tee "$log"
grep -E 'go version go|pushing manifest|exporting manifest list' "$log" || true

printf '\n== registry ==\n'
inspect=$(docker buildx imagetools inspect "$IMG:$TAG") || die "could not inspect $IMG:$TAG after the push"
printf '%s\n' "$inspect"

DIGEST=$(printf '%s\n' "$inspect" | awk '/^Digest:/ {print $2; exit}')
printf '%s' "$DIGEST" | grep -Eq '^sha256:[0-9a-f]{64}$' || die "could not read the index digest from the output above"

# One runnable platform only; the unknown/unknown attestation entries do not
# count (ADR-010 Verification).
runnable=$(printf '%s\n' "$inspect" | awk '/^ *Platform:/ {print $2}' | grep -vc '^unknown/unknown$' || true)
if [ "$runnable" != 1 ] || ! printf '%s\n' "$inspect" | grep -q "Platform: *$PLATFORM"; then
	printf 'WARN: expected exactly one runnable platform (%s), found %s\n' "$PLATFORM" "$runnable" >&2
fi

REF="$IMG@$DIGEST"
printf '\n== result ==\n'
printf '  commit  %s\n' "$SHA"
printf '  digest  %s\n' "$DIGEST"
printf '  image:  %s\n' "$REF"

if [ "$WRITE" = yes ]; then
	for f in deploy/40-hub-deployment.yaml deploy/50-agent-daemonset.yaml deploy/60-collector-daemonset.yaml; do
		n=$(grep -c "^ *image: ${IMG}@sha256:" "$f" || true)
		[ "$n" = 1 ] || die "$f has $n image: lines for $IMG, expected 1; not rewriting"
		tmp=$(mktemp "${TMPDIR:-/tmp}/deploy.XXXXXX")
		sed -E "s#^( *image: )${IMG}@sha256:[0-9a-f]{64}#\\1${REF}#" "$f" >"$tmp" && cat "$tmp" >"$f"
		rm -f "$tmp"
	done
	printf '\nrewritten:\n'
	git --no-pager diff --stat -- deploy/
else
	printf '\nTo rewrite deploy/40 and deploy/50 yourself: run again with --write-manifests,\n'
	printf 'or tell the session the digest above and it commits the change.\n'
fi
