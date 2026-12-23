#!/usr/bin/env bash
# Publishes the Substrate half of a KAP release. linux-kap's
# intentd/release/publish.sh runs it after the core images exist:
#
#   <registry>/substrate/*          the Substrate release images
#   <registry>/kap/kap-demo-agent   the sample agent, on kap-base so that
#                                   kap-launch is there to start it
#
#   REGISTRY        registry root the release is built into (one with kap/ and
#                   substrate/ paths)
#   VERSION         release tag
#   KAP_BASE_IMAGE  kap-base from the same release, by digest
#   SUBSTRATE_REFS  file to write the pushed Substrate image references to
set -euo pipefail

: "${REGISTRY:?set REGISTRY}" "${VERSION:?set VERSION}"
: "${KAP_BASE_IMAGE:?set KAP_BASE_IMAGE}" "${SUBSTRATE_REFS:?set SUBSTRATE_REFS}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd "$ROOT"

VERSION="$VERSION" go run ./cmd/ate-setup publish release-images \
  --ko-docker-repo "$REGISTRY/substrate" | tee "$work/pushed"
grep '@sha256:' "$work/pushed" >"$SUBSTRATE_REFS" || {
  echo "ate-setup pushed nothing for $VERSION; publish a new VERSION" >&2
  exit 1
}

# ko replaces the base's entrypoint with the app, so the ActorTemplate starts
# kap-launch explicitly. The repository's .ko.yaml keeps alpine for local
# builds; the release build points the agent at kap-base instead.
mkdir -p "$work/ko"
sed "s|^\(  go.ate.dev/substrate/armoriq/kap/kap-demo-agent:\).*|\1 $KAP_BASE_IMAGE|" .ko.yaml >"$work/ko/.ko.yaml"
grep -qF "kap-demo-agent: $KAP_BASE_IMAGE" "$work/ko/.ko.yaml"
KO_CONFIG_PATH="$work/ko" KO_DOCKER_REPO="$REGISTRY/kap/kap-demo-agent" hack/run-tool.sh ko build --bare \
  --tags "$VERSION" --platform linux/amd64,linux/arm64 ./armoriq/kap/kap-demo-agent
