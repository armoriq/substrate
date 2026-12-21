#!/usr/bin/env bash
# Publish the ArmorIQ KAP images next to the Substrate release images:
#
#   kap-demo-agent  the sample agent (ko, linux/amd64 and linux/arm64)
#   kap-report      the node forwarder that delivers KAP denials (linux/amd64)
#   kap-bundle      the guest kernel and rootfs, the forwarder manifest and
#                   mkgrant.py, in a FROM scratch image users unpack with docker
#
#   KO_DOCKER_REPO  registry repository, as for ate-setup publish release-images
#   VERSION         release tag, the same one the Substrate images carry
#   KAP_SRC         linux-kap's intentd directory
#   KAP_VMLINUX     the KAP guest kernel (intentd/guest/build-guest-kernel.sh)
#   KAP_ROOTFS      the KAP guest rootfs (intentd/guest/bake-guest-rootfs.sh)
set -euo pipefail

: "${KO_DOCKER_REPO:?set KO_DOCKER_REPO}" "${VERSION:?set VERSION}"
: "${KAP_SRC:?set KAP_SRC}" "${KAP_VMLINUX:?set KAP_VMLINUX}" "${KAP_ROOTFS:?set KAP_ROOTFS}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

cd "$ROOT"
KO_DOCKER_REPO="$KO_DOCKER_REPO/kap-demo-agent" hack/run-tool.sh ko build --bare \
  --tags "$VERSION" --platform linux/amd64,linux/arm64 ./armoriq/kap/kap-demo-agent

(cd "$KAP_SRC" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags=-s \
  -o "$work/report/kap-report" ./cmd/kap-report)
cat > "$work/report/Dockerfile" <<'DOCKERFILE'
FROM gcr.io/distroless/static-debian12@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2
COPY kap-report /kap-report
ENTRYPOINT ["/kap-report"]
DOCKERFILE
docker buildx build --platform linux/amd64 --push -t "$KO_DOCKER_REPO/kap-report:$VERSION" "$work/report"

mkdir -p "$work/bundle/kap"
cp "$KAP_VMLINUX" "$work/bundle/kap/vmlinux"
cp "$KAP_ROOTFS" "$work/bundle/kap/rootfs.img"
cp "$KAP_SRC/deploy/kap-forwarder.yaml.tmpl" "$KAP_SRC/guest/mkgrant.py" "$work/bundle/kap/"
(cd "$work/bundle/kap" && sha256sum vmlinux rootfs.img kap-forwarder.yaml.tmpl mkgrant.py > SHA256SUMS)
printf 'FROM scratch\nCOPY kap /kap\n' > "$work/bundle/Dockerfile"
docker buildx build --platform linux/amd64 --push -t "$KO_DOCKER_REPO/kap-bundle:$VERSION" "$work/bundle"
cat "$work/bundle/kap/SHA256SUMS"
