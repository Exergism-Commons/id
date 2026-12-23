# Deployment

## Build once, run small

Production Droplets do **not** compile the resolver. GitHub Actions builds the Linux runtime assets, records the source commit and publishes SHA-256 checksums. The Droplet only downloads and verifies the prebuilt binary, checks out the matching repository revision and installs the runtime services.

The release workflow publishes:

- `idresolver-linux-amd64`;
- `idresolver-linux-arm64`;
- `DEPLOYMENT_MANIFEST.json` — authoritative source/runtime snapshot;
- `SHA256SUMS` — compatibility metadata;
- `SOURCE_COMMIT` — compatibility metadata;
- `BUILD_INFO`.

Pushes to `main` update the rolling prerelease tag `runtime-main`. Tags matching `v*` produce versioned release assets. For an immutable production deployment, set `RELEASE_TAG` to a version tag. `runtime-main` is convenient while bringing up or testing the service.

## DigitalOcean Droplet bootstrap

This bootstrap is for **initial host provisioning only**. After the deployment-attestation agent has been installed and validated, routine resolver releases must be applied by that agent rather than by re-running this script.

For a fresh supported Ubuntu or Debian Droplet, run:

```sh
curl -fsSL https://raw.githubusercontent.com/Exergism-Commons/id/main/deploy/setup-digitalocean.sh | sudo bash
```

The bootstrap script:

- updates installed operating-system packages;
- installs only runtime/administrative dependencies (`curl`, `git`, `jq`, `python3`, `util-linux`, `ufw`, Caddy and related base packages);
- captures `DEPLOYMENT_MANIFEST.json` from the selected GitHub Release before downloading the runtime;
- downloads the architecture-matched `idresolver` binary and verifies its SHA-256 against that captured manifest;
- checks out the repository tag referenced by `RELEASE_TAG`;
- refuses deployment if the checked-out commit does not match the manifest's `source_commit`;
- creates the restricted `idexergism` service account;
- installs the resolver at `/usr/local/bin/idresolver`;
- records the deployed release tag, source commit and binary checksum under `/usr/local/share/doc/idresolver`;
- installs and starts the hardened `id-exergism` systemd service;
- exposes only Caddy on ports 80/443 and keeps the resolver on `127.0.0.1:8080`;
- enables UFW for OpenSSH, HTTP and HTTPS;
- runs local HTML and Turtle negotiation smoke tests.

No Go toolchain, local compilation or build-time swap is required on the Droplet. A 512 MB VPS is therefore sufficient for the intended runtime.

## Public TLS policy (ADR-PQC-01)

Caddy terminates public TLS; the resolver remains HTTP on loopback. Caddy 2.10.0 introduced hybrid key agreement in the default TLS policy. Fresh provisioning requires a stable Caddy 2.11.9 or later from the official package source to include the reviewed security fixes. Upstream default TLS negotiation is intentional: supported clients can negotiate the RFC 10024 hybrid X25519MLKEM768 group; classical clients retain access to persistent identifiers. Do not pin a static curve list or globally disable TLS compatibility. Newer upstream groups can be adopted through reviewed Caddy upgrades.

This policy protects only sessions that actually negotiate hybrid key agreement. It does not make classical sessions or classical certificate signatures post-quantum secure. No changes to identifier representations, runtime manifests or SHA-256 integrity are required.

For an existing installation, use a separately reviewed Caddy upgrade/configuration maintenance operation (not the resolver bootstrap or routine agent update). Confirm the installed Caddy build and test hybrid TLS 1.3 negotiation with a supported client, as well as a classical client and HTML/Turtle responses, before declaring the migration successful. Preserve certificate validation. Retain the previous reviewed package/configuration for rollback; document any temporary loss of hybrid availability. Private attestation endpoints follow a different policy: hybrid key agreement is mandatory and must fail closed.

### Local verification of the public TLS policy

With Go 1.27 or later and Caddy 2.10 or later installed, run the ordinary resolver tests and the opt-in loopback integration fixture:

```sh
go test ./...
go vet ./...
bash -n deploy/setup-digitalocean.sh
caddy adapt --config deploy/Caddyfile --adapter caddyfile
go test -tags pqc_integration -count=20 -v ./deploy -run TestPublicTLSHybridAndClassical
```

The fixture checks the actual TLS 1.3 key agreement group and certificate validation using an ephemeral local certificate and Caddy configuration. It does not contact the public production service. A failed handshake is a failed test, not a reason to disable certificate validation. CI runs all 20 repetitions against the reviewed Caddy 2.11.9 release, verifying the SHA-256 digest of the downloaded Linux binary archive before use.

For local build verification, compile the unchanged resolver for Linux amd64 and arm64 with VCS stamping enabled, following the release workflow's build flags. Inspect each binary with `go version -m`. A candidate built from a modified tree must retain its base revision and `vcs.modified=true`; do not present it as a clean release artifact. Build and verify the actual reviewed commit again before publication.

Local candidate evidence (Go 1.27.1, Caddy 2.10.2, 20 samples per group): all 40 handshakes succeeded. Median elapsed time was 2.063 ms for X25519MLKEM768 and 1.453 ms for X25519 (p95 3.774 and 2.654 ms). These are loopback fixture measurements, not public-service performance guarantees. Unstripped local verification builds completed for amd64 in 30.736 s (9,744,581 bytes; job peak memory 339,447,808 bytes) and arm64 in 28.955 s (8,998,747 bytes; job peak memory 340,733,952 bytes). Both retained the base revision `5d1e8e8a4733e5d11188a84dc836a5b5c2209a75` and the modified-tree marker. Peak job memory is not service runtime memory.

The candidate is not a production deployment. Private receiver interoperability and the deployment-agent production gates are tracked separately; no remote attestation endpoint should be enabled solely on the strength of the public resolver tests.

## Handoff to deployment-attestation

The resolver release channel is already compatible with `Exergism-Commons/deployment-attestation`: `runtime-main` publishes a `DEPLOYMENT_MANIFEST.json` with repository `Exergism-Commons/id`, the exact source commit, and architecture-keyed runtime SHA-256 values.

After the base resolver/Caddy host exists, use [`install-deployment-attestation.sh`](install-deployment-attestation.sh) for the reviewed handoff. The script pins the exact deployment-attestation release, source commit and release-asset SHA-256 values, uses a root-owned executable trusted stage below `/var/lib/ec-deployment-attestation/bootstrap` (so hardened hosts may keep `/run` mounted `noexec`), then verifies agent health, smoke checks, artifact fencing and the periodic timer before declaring the handoff complete. If a prior transactional handoff left exactly one valid actionable install journal, the wrapper admits trusted recovery even when the resolver is intentionally quiesced; ambiguous or unsafe journal state still fails closed.

Run it only from a reviewed/trusted copy of this repository (or from an exact reviewed commit), not by piping a mutable `main` URL directly into a root shell:

```sh
sudo ./deploy/install-deployment-attestation.sh
```

The agent then owns routine source/runtime activation, health/smoke validation, rollback/recovery and periodic checks. The production host should not use `deploy/setup-digitalocean.sh` or manual `git pull`/binary replacement for normal updates after this handoff.

The deployment-attestation installer additionally applies the production artifact-fence drop-in for both `/srv/id.exergism.org` and `/usr/local/bin/idresolver`; the service unit in this repository already keeps its source tree read-only inside the resolver's mount namespace.

Updating deployment-attestation itself is a reviewed infrastructure change: update the pinned version/commit/digests in `install-deployment-attestation.sh`, let CI validate the handoff contract, and merge that change before applying it to production.

### Selecting a release

The default deployment channel is:

```sh
RELEASE_TAG=runtime-main
```

To deploy an immutable versioned release instead:

```sh
export RELEASE_TAG=v0.1.0
curl -fsSL https://raw.githubusercontent.com/Exergism-Commons/id/main/deploy/setup-digitalocean.sh | sudo -E bash
```

The script deliberately does **not** modify DNS. Keep the existing GitHub Pages target until the resolver is healthy locally. Then point the `id.exergism.org` A/AAAA records to the Droplet; Caddy will obtain the public TLS certificate once DNS resolves to the server.

Useful commands after setup:

```sh
systemctl status id-exergism
journalctl -u id-exergism -f
systemctl status caddy
cat /usr/local/share/doc/idresolver/release-tag.txt
cat /usr/local/share/doc/idresolver/source-revision.txt
cat /usr/local/share/doc/idresolver/binary-sha256.txt
```

Verify after DNS propagation:

```sh
curl -i -H 'Accept: text/html' https://id.exergism.org/funding
curl -i -H 'Accept: text/turtle' https://id.exergism.org/ontology/funding
```

## Redistribution

The runtime dependency surface is intentionally small. `idresolver` uses only the Go standard library plus repository-local code; Caddy runs as a separate upstream-installed process. See `../THIRD_PARTY_NOTICES.md`, `../EULA.md` and `../LICENSES/` before packaging or redistributing the resolver or a complete VM image.
