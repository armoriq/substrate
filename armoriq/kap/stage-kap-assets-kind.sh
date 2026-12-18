#!/usr/bin/env bash
# Stage the KAP guest kernel and rootfs into a kind cluster's asset bucket and
# apply the microvm-kap SandboxConfig that pins them.
#
#   KAP_VMLINUX   the KAP guest kernel (intentd/guest/build-guest-kernel.sh)
#   KAP_ROOTFS    the KAP guest rootfs (intentd/guest/bake-guest-rootfs.sh)
#
# Run after `ate-setup --kind deploy ate-system`, which creates the bucket and
# stages upstream's Cloud Hypervisor and virtiofsd that this config reuses.
set -euo pipefail

KAP_VMLINUX="${KAP_VMLINUX:?set KAP_VMLINUX}"
KAP_ROOTFS="${KAP_ROOTFS:?set KAP_ROOTFS}"
NS="${ATE_NAMESPACE:-ate-system}"
BUCKET="${ATE_BUCKET_NAME:-ate-snapshots}"
CTX="${KUBE_CONTEXT:-kind-kind}"
AWS_IMAGE="${AWS_CLI_IMAGE:-amazon/aws-cli:2.38.5@sha256:c8156a0e74e13929a42d7e60f0d4e14e7d28d980cd21822505d4bff80e5460c1}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

kernel_sha="$(sha256sum "$KAP_VMLINUX" | cut -d' ' -f1)"
rootfs_sha="$(sha256sum "$KAP_ROOTFS" | cut -d' ' -f1)"

# The upload runs in the rustfs node's network namespace, which rustfs's
# NetworkPolicy admits, as ate-setup does.
node="$(kubectl --context "$CTX" -n "$NS" get pod -l app=rustfs -o jsonpath='{.items[0].spec.nodeName}')"
ip="$(kubectl --context "$CTX" -n "$NS" get svc rustfs -o jsonpath='{.spec.clusterIP}')"
aws() {
  docker run --rm -i --network "container:$node" \
    -e AWS_ACCESS_KEY_ID=rustfsadmin -e AWS_SECRET_ACCESS_KEY=rustfsadmin \
    -e AWS_REGION=us-east-1 -e AWS_ENDPOINT_URL="http://$ip:9000" \
    "$AWS_IMAGE" "$@"
}
for pair in "$KAP_VMLINUX:$kernel_sha" "$KAP_ROOTFS:$rootfs_sha"; do
  aws s3 cp - "s3://$BUCKET/microvm-assets/amd64/${pair##*:}" < "${pair%:*}"
done
aws s3 ls "s3://$BUCKET/microvm-assets/amd64/"

BUCKET_SCHEME=s3 ASSET_BUCKET_NAME="$BUCKET" \
  KAP_KERNEL_SHA256="$kernel_sha" KAP_ROOTFS_SHA256="$rootfs_sha" \
  envsubst < "$HERE/sandboxconfig-microvm-kap.yaml.tmpl" |
  kubectl --context "$CTX" apply -f -
echo "microvm-kap: kernel $kernel_sha rootfs $rootfs_sha"
