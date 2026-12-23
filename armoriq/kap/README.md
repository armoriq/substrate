# Run an agent under ArmorIQ KAP on Substrate

This guide takes you from nothing to an agent running in a Substrate microVM
whose guest kernel only lets it do what its ArmorIQ intent plan allows. Every
refusal shows up on the ArmorIQ platform next to the plan.

## How it fits together

1. Your agent captures its plan with the ArmorIQ SDK and gets an **intent
   token** from IAP. The token is signed by IAP (ES256) and names the plan by
   `plan_id` and `plan_hash`.
2. `mkgrant.py` wraps the token into a **KAP grant**: kernel predicates for what
   the workload may exec, open and use, plus the token itself.
3. The grant goes into the ActorTemplate as `KAP_GRANT`. When Substrate starts
   the microVM, a prestart hook inside the guest runs `kap-bind`. It verifies
   the token against the IAP JWKS baked into the guest and checks the grant's
   `plan_hash` against the token's, then binds the workload's processes into
   an **igroup**. The guest kernel runs with `kap.default` closed, so if
   verification fails nothing in the container can start a program and the
   workload never runs. The container's first program is `kap-launch`, from the
   `kap-base` image your agent is built on: it checks that KAP holds it before
   it starts the agent.
4. From then on the **KAP LSM** in the guest kernel refuses anything outside the
   grant: other binaries, denied files, and the KAP volume where the audit
   spool lives. The binding is part of the guest's memory, so it survives
   Substrate's snapshot and restore.
5. Each refusal is spooled to the actor's `kap` volume. The **kap-forwarder**
   DaemonSet on each node checks the row's intent token against the IAP JWKS
   and posts it to the platform with your org's API key. The actor never holds
   the key.
6. On platform.armoriq.ai the refusals appear in the plan's Audit tab and in
   the org Audit log as Blocked, tagged with the igroup and epoch.

What each layer stops:

| Attempt inside the sandbox | Stopped by | What you see |
|---|---|---|
| Run a binary the plan did not name (a shell, curl) | KAP `exec` predicate | `permission denied`, Blocked row `exec_predicate_denied` |
| Read a denied file (`/etc/shadow`, a credentials path) | KAP `file` predicate | `permission denied`, Blocked row `file_predicate_denied` |
| Write its own audit rows or KAP records | KAP `file` predicate on `/var/kap` | `permission denied`, Blocked row |
| Start with a forged or edited token | `kap-bind`, then the closed default refuses the unbound entrypoint | the golden snapshot fails and the agent never serves |
| Keep running after the token expires | KAP `kap.expires_at` | everything is refused, Blocked rows `authority_expired` |
| Resume a snapshot after its authority was raised | worker restore check | the restore is refused |

## What you need

- A Linux x86_64 host with KVM (`/dev/kvm`), Docker, `kubectl`, Go 1.27 and
  Python 3.10 or newer.
- Read access to the ArmorIQ image registry
  `us-central1-docker.pkg.dev/conmap-auto/ate-images`. ArmorIQ grants it to
  your Google account. The KAP images are under `kap/` and the Substrate images
  under `substrate/`.
- Read access to the ArmorIQ Substrate source,
  `https://github.com/armoriq/substrate`. The repository is private; ArmorIQ
  grants access to your GitHub account. Check out the release's tag,
  `kap-<version>`. Upstream Substrate has its own `v0.1.0` tag, which is a
  different tree without `armoriq/`.
- An ArmorIQ API key for your organization (platform.armoriq.ai, API keys).

```bash
export KAP_REGISTRY=us-central1-docker.pkg.dev/conmap-auto/ate-images
export ATE_IMAGE_TAG=v0.1.0
export SUBSTRATE_REF=kap-$ATE_IMAGE_TAG
export ATE_IMAGE_REPO=$KAP_REGISTRY/substrate
export KAP_DIR=$HOME/.kap/$ATE_IMAGE_TAG
export ARMORIQ_API_KEY=ak_live_...
```

## 1. Sign in to the registry

```bash
gcloud auth print-access-token | docker login -u oauth2accesstoken --password-stdin https://us-central1-docker.pkg.dev
```

`ate-setup` resolves image tags to digests from this machine, so the host needs
the login as well as the cluster nodes.

## 2. Get the source and create a cluster

```bash
git clone --branch "$SUBSTRATE_REF" https://github.com/armoriq/substrate.git substrate
cd substrate
hack/create-kind-cluster.sh
```

The script enables microVM support only when it finds `/dev/kvm`.

## 3. Put the release images on the nodes

Kind nodes carry no registry credentials, so pull the images onto them with
your token. On GKE, give the node service account read access to the registry
instead.

```bash
TOKEN=$(gcloud auth print-access-token)
for node in $(hack/kind.sh get nodes); do
  for img in ate-idp-server ateapi atecontroller atelet atenet ateworker-gvisor ateworker-microvm \
             envoy-dataplane kubernetes-secrets objectstore-plugin podcertcontroller; do
    docker exec "$node" crictl pull --creds "oauth2accesstoken:$TOKEN" "$ATE_IMAGE_REPO/$img:$ATE_IMAGE_TAG"
  done
done
```

## 4. Install Substrate

```bash
export ATE_INSTALL_KIND=true
go run ./cmd/ate-setup deploy ate-system --image-repo "$ATE_IMAGE_REPO" --image-tag "$ATE_IMAGE_TAG" \
  --credential-provider='{"name":"k8s.io"}' \
  --ingress-allowed-spiffe-ids=spiffe://cluster.local/ns/ate-system/sa/atenet-client
go install ./cmd/kubectl-ate
```

## 5. Install KAP

`kap-release` names every image of the release by digest and carries the
installer. Take the installer out of it and run it from the Substrate checkout:

```bash
docker pull -q "$KAP_REGISTRY/kap/kap-release:$ATE_IMAGE_TAG"
cid=$(docker create "$KAP_REGISTRY/kap/kap-release:$ATE_IMAGE_TAG" /none)
docker cp "$cid:/kap-install" . && docker rm "$cid"
./kap-install --version "$ATE_IMAGE_TAG" --substrate-src .
```

The installer finds the Substrate cluster through `kubectl`, installs into the
current context, and unpacks the release into `$KAP_DIR`. It refuses a checkout
that is not the commit the release was built from. It pulls the Kata KAP kernel bundle by digest and
checks its SHA256SUMS. It then stages the KAP guest kernel and rootfs, applies the
`microvm-kap` SandboxConfig, creates `/var/lib/ate/kap-epochs` on each node,
and deploys `kap-forwarder` with your API key in a Secret. The forwarder log
should say it is forwarding to `https://api.armoriq.ai/iap/audit/batch`:

```bash
kubectl -n armoriq-kap logs ds/kap-forwarder
```

## 6. Register your agent with ArmorIQ

```bash
python3 -m venv .venv && . .venv/bin/activate
pip install armoriq-sdk
cat > armoriq.yaml <<'YAML'
version: v1
identity:
  api_key: $ARMORIQ_API_KEY
  user_id: kap-demo
  agent_id: kap-demo-agent
proxy:
  timeout: 30
  max_retries: 3
mcp_servers: []
intent:
  ttl_seconds: 300
  require_csrg: true
YAML
armoriq register
```

`armoriq init` writes the same file interactively.

## 7. Bring the agent image

The sample agent is `kap-demo-agent`. `POST /` counts visits in its data
volume, which is the work its plan covers. `POST /drift/read-credentials`,
`/drift/shell` and `/drift/forge-audit` are what a hijacked agent might try
instead. Put the image in a registry the nodes can pull from; the kind script
runs one at `localhost:5001`:

```bash
docker buildx imagetools create -t localhost:5001/kap-demo-agent:demo "$KAP_REGISTRY/kap/kap-demo-agent:$ATE_IMAGE_TAG"
AGENT_IMAGE=localhost:5001/kap-demo-agent@$(docker buildx imagetools inspect localhost:5001/kap-demo-agent:demo --format '{{.Manifest.Digest}}')
```

`imagetools create` copies the whole multi-platform image. A plain `docker
push` of a pulled image sends only this host's platform, so the digest you
pulled would not exist in the local registry.

Substrate only accepts images pinned by digest in an ActorTemplate, because
changing the image would invalidate its snapshots. `AGENT_IMAGE` holds the
`localhost:5001/kap-demo-agent@sha256:...` reference the next steps use.

For your own agent, build its image on `kap-base` (alpine) or
`kap-base-debian`, and start it through `kap-launch` in the ActorTemplate as
`template.yaml.tmpl` does. Take the base by digest from the release you
installed, so the agent's `kap-launch` matches the guest:

```dockerfile
ARG KAP_BASE
FROM ${KAP_BASE}
COPY agent /app/agent
CMD ["/app/agent"]
```

```bash
KAP_BASE=$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["images"]["kap-base"])' "$KAP_DIR/release.json")
docker build --build-arg KAP_BASE="$KAP_BASE" -t my-agent .
```

The repository's `.ko.yaml` builds `kap-demo-agent` on plain alpine, which has
no `kap-launch`, so a local `ko build` of the sample does not start under this
template. Use the release's image as above, or build it the way
`publish-kap.sh` does, with `KO_CONFIG_PATH` pointing at a copy of `.ko.yaml`
that names `kap-base`.

## 8. Capture the plan and build the grant

```bash
python3 armoriq/kap/kap-demo-agent/launch.py token.jws
python3 "$KAP_DIR/mkgrant.py" token.jws kap-demo-agent /ko-app/kap-demo-agent /etc/shadow > grant.json
```

`launch.py` captures the plan "Count visits to the demo service" and prints the
token's `plan_id`. The plan is now on the platform. The grant allows exec of
`kap-launch` and the entrypoint only, and opens every file except
`/etc/shadow`, `/var/kap`, `/etc/kap`, securityfs and the KAP canary that
`kap-launch` checks itself with.

The token's `exp` becomes the igroup's expiry. IAP issues tokens for at most an
hour, so an actor fails closed an hour after its token was minted; mint a new
token and template to keep it working.

## 9. Run the agent

```bash
WORKER_IMAGE="$ATE_IMAGE_REPO/ateworker-microvm:$ATE_IMAGE_TAG" envsubst < armoriq/kap/kap-demo-agent/pool.yaml.tmpl | kubectl apply -f -
kubectl -n armoriq-kap-demo wait --for=jsonpath='{.status.readyReplicas}'=2 workerpool/kap-demo-agent --timeout=300s

kubectl ate create atespace armoriq-kap-demo
KAP_GRANT="$(cat grant.json)" AGENT_IMAGE="$AGENT_IMAGE" \
  envsubst '$KAP_GRANT $AGENT_IMAGE' < armoriq/kap/kap-demo-agent/template.yaml.tmpl > template.yaml
kubectl ate create actor-template -f template.yaml
kubectl ate get actor-template kap-demo-agent -a armoriq-kap-demo -o yaml   # ready when status shows a goldenTag

kubectl ate create actor agent-1 -a armoriq-kap-demo --template kap-demo-agent
kubectl ate proxy actor agent-1 -a armoriq-kap-demo
```

In a second terminal:

```bash
curl -s -X POST localhost:8000/                          # {"action":"count_visit","allowed":true,"visits":1}
curl -s -X POST localhost:8000/drift/read-credentials    # 403 ... permission denied
curl -s -X POST localhost:8000/drift/shell               # 403 ... permission denied
curl -s -X POST localhost:8000/drift/forge-audit         # 403 ... permission denied
```

## 10. See it on the platform

Open platform.armoriq.ai in the organization the API key belongs to, then open
Plans and pick "Count visits to the demo service". The Audit tab lists one
Blocked row per refusal, for example `kap.file:/etc/shadow` and
`kap.exec:/bin/busybox`. Activity, Audit log shows the same rows for the whole
org.

## Revoking a running agent's authority

The igroup's epoch is its kill switch. Writing a higher epoch for an igroup on
a node makes the worker refuse to restore any snapshot taken under the older
one:

```bash
docker exec kind-control-plane sh -c 'echo 2 > /var/lib/ate/kap-epochs/kap-demo-agent'
```

A guest that is running at that moment keeps going until it is next
suspended, and a refused actor stays failed after the epoch is put back.

## Known limits in this release

- Tokens last at most an hour, so long-lived actors need a fresh token and
  template before then.
- Nothing publishes epochs to the nodes yet; write them yourself as above.
- The grant's predicates are tied to the token through `plan_hash` only.
- The platform stores the reason code inside the row's error message, not as a
  field of its own.
- The KAP guest kernel and rootfs are built for amd64 only.
