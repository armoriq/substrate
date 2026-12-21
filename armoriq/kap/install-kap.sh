#!/usr/bin/env bash
# Add KAP to a kind cluster that already runs Substrate
# (ate-setup deploy ate-system). Fetches the Kata KAP kernel bundle, stages the
# KAP guest kernel and rootfs, applies the microvm-kap SandboxConfig, prepares
# the nodes' KAP epoch directory and deploys the kap-forwarder DaemonSet.
# kap-install runs this with the release's digests; it also runs on its own.
#
#   ATE_IMAGE_REPO    the release's Substrate repository (<registry>/substrate)
#   ATE_IMAGE_TAG     release tag
#   KAP_KERNEL_IMAGE  kap-kernel-kata (default <registry>/kap/kap-kernel-kata:TAG)
#   KAP_REPORT_IMAGE  kap-report (default <registry>/kap/kap-report:TAG)
#   ARMORIQ_API_KEY   the org API key the forwarder reports with; it goes
#                     straight into a Secret and is not written to disk
#   ARMORIQ_KAP_DIR   where to unpack the bundle (default ./armoriq-kap)
#   KUBE_CONTEXT      the kind cluster's context (default: the current one)
set -euo pipefail

: "${ATE_IMAGE_REPO:?set ATE_IMAGE_REPO}" "${ATE_IMAGE_TAG:?set ATE_IMAGE_TAG}"
: "${ARMORIQ_API_KEY:?set ARMORIQ_API_KEY}"
KAP_REPO="${ATE_IMAGE_REPO%/substrate}/kap"
KAP_KERNEL_IMAGE="${KAP_KERNEL_IMAGE:-$KAP_REPO/kap-kernel-kata:$ATE_IMAGE_TAG}"
KAP_REPORT_IMAGE="${KAP_REPORT_IMAGE:-$KAP_REPO/kap-report:$ATE_IMAGE_TAG}"
# kap-install found Substrate through the current context, so install there.
CTX="${KUBE_CONTEXT:-$(kubectl config current-context)}"
[[ "$CTX" == kind-* || -n "${KIND_CLUSTER_NAME:-}" ]] ||
  { echo "install-kap.sh: $CTX is not a kind context; set KUBE_CONTEXT and KIND_CLUSTER_NAME" >&2; exit 1; }
CLUSTER="${KIND_CLUSTER_NAME:-${CTX#kind-}}"
DIR="${ARMORIQ_KAP_DIR:-$PWD/armoriq-kap}"
IAP_JWKS_URL="${IAP_JWKS_URL:-https://iap.armoriq.ai/.well-known/jwks.json}"
KAP_REPORT_URL="${KAP_REPORT_URL:-https://api.armoriq.ai/iap/audit/batch}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
kind() { (cd "$ROOT" && hack/kind.sh "$@"); }

echo "== unpack $KAP_KERNEL_IMAGE into $DIR"
docker pull -q --platform linux/amd64 "$KAP_KERNEL_IMAGE" >/dev/null
cid="$(docker create --platform linux/amd64 "$KAP_KERNEL_IMAGE" /none)"
archive="" jwks=""
trap 'docker rm "$cid" >/dev/null; rm -f "$archive" "$jwks"' EXIT
rm -rf "$DIR" && mkdir -p "$(dirname "$DIR")"
docker cp "$cid:/kap" "$DIR" >/dev/null
(cd "$DIR" && sha256sum -c SHA256SUMS)

echo "== stage the KAP guest kernel and rootfs, apply microvm-kap"
KAP_VMLINUX="$DIR/vmlinux" KAP_ROOTFS="$DIR/rootfs.img" KUBE_CONTEXT="$CTX" "$HERE/stage-kap-assets-kind.sh"

echo "== KAP epoch directory on every node"
for node in $(kind get nodes --name "$CLUSTER"); do
  docker exec "$node" mkdir -p /var/lib/ate/kap-epochs
done

echo "== kap-forwarder"
# Kind nodes hold no registry credentials, so load the image from this host.
# kind re-serializes what it loads, so a registry digest would not match inside
# the cluster: pull by whatever KAP_REPORT_IMAGE names, then load that image
# under a local tag. The image is multi-platform and kind imports every
# platform it is handed, so save only the nodes' own.
plat="linux/$(docker version --format '{{.Server.Arch}}')"
docker pull -q --platform "$plat" "$KAP_REPORT_IMAGE" >/dev/null
report="$KAP_REPO/kap-report:kap-install-$ATE_IMAGE_TAG"
docker tag "$KAP_REPORT_IMAGE" "$report"
if docker save --help | grep -q -- --platform; then
  archive="$(mktemp)"
  docker save --platform "$plat" -o "$archive" "$report"
  kind load image-archive "$archive" --name "$CLUSTER" >/dev/null
else
  # Docker before 28 cannot save one platform, but its image store then holds
  # only the platform pulled above.
  kind load docker-image "$report" --name "$CLUSTER" >/dev/null
fi
kubectl --context "$CTX" create namespace armoriq-kap --dry-run=client -o yaml | kubectl --context "$CTX" apply -f - >/dev/null
jwks="$(mktemp)"
curl -fsS --proto '=https' "$IAP_JWKS_URL" -o "$jwks"
kubectl --context "$CTX" -n armoriq-kap create configmap kap-iap-jwks --from-file=jwks.json="$jwks" \
  --dry-run=client -o yaml | kubectl --context "$CTX" apply -f - >/dev/null
printf '%s' "$ARMORIQ_API_KEY" | kubectl --context "$CTX" -n armoriq-kap create secret generic kap-report-api-key \
  --from-file=api-key=/dev/stdin --dry-run=client -o yaml | kubectl --context "$CTX" apply -f - >/dev/null
# shellcheck disable=SC2016 # envsubst takes the variable names literally
KAP_REPORT_IMAGE="$report" KAP_REPORT_URL="$KAP_REPORT_URL" \
  envsubst '$KAP_REPORT_IMAGE $KAP_REPORT_URL' < "$DIR/kap-forwarder.yaml.tmpl" | kubectl --context "$CTX" apply -f -
kubectl --context "$CTX" -n armoriq-kap rollout restart ds/kap-forwarder >/dev/null
kubectl --context "$CTX" -n armoriq-kap rollout status ds/kap-forwarder --timeout=180s
echo "KAP installed. mkgrant.py is in $DIR."
