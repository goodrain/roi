# CNB offline release snapshots

New `roi download` runs resolve CNB assets from the exact platform release:

```sh
roi download --rbd-version v6.12.0-release --arch all
roi addon sourcebuild --multiarch
```

`--rbd-version` selects the platform's resource set. CNB image tags are upstream
Noble Builder/Run version tags, independent of the platform release tag. The
installer consumes the references in that set without resolving a newer image,
retagging to the platform version or substituting legacy image constants.

The fixed GitHub release must contain `cnb-release.json` and
`cnb-release.json.sha256`. Missing or invalid metadata stops the download; it
never falls back to `main`, `latest`, or the mutable TOS CNB directory.

A snapshot includes one complete image index archive (`architecture: all`) and
native dependency archives for amd64 and arm64. `dependencies` records must name
their real architecture; `architecture: all` is reserved for the complete image
archive. Every build node must have its own dependency package, or installation
fails before preparing nodes. Optional `images_by_arch` references preserve the
parent image repository and upstream tag while pinning its child digest. Package names, URLs and SHA256
come from the manifest. A native download still includes the complete image
index archive, so a later mixed-architecture installation cannot replace a
shared run-image tag with only one architecture.

The installer verifies the manifest and selected archive hashes before touching
nodes. It checks transferred files again on every node, checks imported image
index digests, publishes complete run-image indices, and fetches them back using
containerd's authenticated registry resolver to verify the remote index digest.
This supports both Basic and Bearer registry authentication without introducing
a new binary on target nodes. Digest and tag aliases are installed for local
builder references. Dependency archives are validated against path
traversal and links, then installed under a directory containing the manifest
hash and node architecture. The dependency mirror is switched only after all
nodes' imports and run-image publication succeed. A failure is reported; this is
not an atomic transaction across nodes or a business-application deployment.

The current sourcebuild addon requires a fixed release manifest and capability
Labels. Missing metadata stops before any node preparation; it cannot select old
CNB constants implicitly. The historical download option remains available for
asset acquisition with matching historical installers:

```sh
roi download --rbd-version v6.4.0-release --legacy-cnb
```

This mode uses historical mutable URLs and provides no snapshot consistency
guarantee. Use a separate directory; mixing fixed and legacy metadata is
rejected. Updating CNB assets does not rebuild or patch existing business images.

## Installation checks and API initialization

Fixed snapshots contain gzip OCI layouts and native gzip SDK archives. Before
changing any node, ROI validates the OCI manifest/config/layer closure and every
blob hash, checks Builder capability Labels on each actual Linux architecture,
and checks any supplied child digest pins. It never reconstructs Labels for old
images. The full original indices and image names/tags are retained when both
Builder and Run are published to the configured customer registry prefix.

Each SDK archive reuses the producer's existing `manifest.json`. ROI matches its
optional snapshot identity and exact CNB image references, then hashes
every native artifact and requires complete inventory coverage. The same image-bound SDK archive can be reused by multiple
platform release descriptors without rebuilding it for each platform tag. Missing or
mismatched inventory stops preparation. SDKs remain under
`/opt/rainbond/grdata/cnb/releases/<descriptor-sha>/<node-arch>` and activation
writes the existing local `BP_DEPENDENCY_MIRROR` file.

`roi up` waits for platform Pods and does not install sourcebuild assets. The API
must therefore start independently of CNB preparation and quickly expose build
environment unavailability. The fixed sourcebuild addon only requires the API
Deployment to exist; it does not wait for catalog or chaos readiness. Once every
node is prepared, both registry indices are verified, and every dependency mirror
is activated, ROI restarts the current API Pods once using their UID preconditions.
The existing `rbd-system/rbd-api` Deployment recreates them. ROI waits up to three
minutes for Ready replacement Pod UIDs, without changing the operator's desired
Deployment template or adding a controller/ConfigMap. Any resource failure skips
the restart; restart failure returns a retryable error. Ready replacement Pods
confirm the restart, while successful real offline builds require separate
acceptance.

## Platform publisher input contract

The platform publisher must first freeze the selected Builder and its paired Run
from CNB native metadata into the platform source. Their full `tag@sha256:...`
references must exactly equal `images.builder` and `images.run` in this platform
release's descriptor. Resource production binds the actual Builder dependency
inventory and native SDK archives to that descriptor before it is checksummed.
ROI checks the fixed descriptor and archive hashes; it does not recreate language
capabilities from a Go version table or invent missing SDK downloads.

New publisher calls supply this complete binding:

| Publisher value | Python CLI | Shell environment / workflow input |
| --- | --- | --- |
| Descriptor SHA256 from the frozen release | `--manifest-sha256` | `CNB_MANIFEST_SHA256` / `cnb_manifest_sha256` |
| Frozen Builder tag and digest | `--expected-builder` | `CNB_EXPECTED_BUILDER` / `cnb_expected_builder` |
| Frozen paired Run tag and digest | `--expected-run` | `CNB_EXPECTED_RUN` / `cnb_expected_run` |

The expected pair requires the independent descriptor checksum. Metadata is
verified and the two references compared before package downloads or HTTP package
availability checks. A downloaded checksum sidecar cannot replace the publisher's
independent checksum. `--check-availability` checks package public sizes without
downloading multi-gigabyte archives; content hashes are verified by `roi download`
and again during installation. Historical manual callers may omit the publisher
binding. Workflow inputs remain optional for those callers, but when any binding
input is present all three are required. This compatibility path does not verify
agreement with compiled platform defaults and must not be used by the new publisher.

```sh
VERSION=v6.13.0-release ARCH=all OUTPUT_DIR=offline-packages \
  CNB_MANIFEST_SHA256="$FROZEN_DESCRIPTOR_SHA256" \
  CNB_EXPECTED_BUILDER="$FROZEN_BUILDER_REFERENCE" \
  CNB_EXPECTED_RUN="$FROZEN_RUN_REFERENCE" \
  bash package-scripts/prepare-cnb-release.sh
```

The platform packaging Action must build ROI from the reviewed fixed ROI commit
that implements this contract, using `go build` for each target architecture (or
`make build-amd64 build-arm64 RBD_VERSION="$PLATFORM_RELEASE"`). Record the full
source SHA and binary checksums, and inspect `go version -m` to verify VCS identity
and a clean source tree. A mutable binary download or a newer ROI source PR by
itself does not prove that an installation package contains this implementation.
The platform publisher owns the cross-repository source allowlist, pin and exact
binary inclusion; this ROI change does not update production variables or invoke
a release.

## Packaging

After the platform release's existing publication approvals, its normal ROI
release workflow automatically invokes `roi-package` for amd64 and arm64 on
separate standard GitHub-hosted runners. No self-hosted machine is required.
The CNB resource packages were already produced by the platform preparation;
these jobs check that fixed snapshot and package platform images for the same
release. Both jobs must succeed for the ROI release workflow to complete.

`roi-package` checks the fixed CNB manifest checksum and each package's public
HTTP size, then calls the real platform-image entry point
`package-scripts/release.sh`. It does not download the large CNB archives again;
installers download and SHA256-verify them. For manual package preparation use
`package-scripts/prepare-cnb-release.sh`. The formerly referenced
root `release.sh` does not exist. The compatibility entry point
`sync-cnb-from-tos.sh` now delegates to fixed-release acquisition and never
recursively downloads the TOS prefix.

```sh
VERSION=v6.12.0-release ARCH=all OUTPUT_DIR=offline-packages \
  bash package-scripts/prepare-cnb-release.sh
```

For an already downloaded manifest and an independently obtained checksum:

```sh
VERSION=v6.12.0-release CNB_MANIFEST_FILE=/path/to/cnb-release.json \
  CNB_MANIFEST_SHA256="$EXPECTED_MANIFEST_SHA256" \
  bash package-scripts/prepare-cnb-release.sh
```

The workflow uses the existing `TOS_ACCESS_KEY`, `TOS_SECRET_KEY`, `TOSUTIL_URL`
and `TOSUTIL_SHA256` configuration. It fails when required configuration is
missing; this change does not provision upload credentials or publish a release.
Large CNB packages are already hosted at the immutable URLs in the platform
manifest and are not duplicated into Actions artifact storage.

SHA256 prevents accidental corruption and content substitution relative to the
selected manifest. A checksum downloaded alongside the manifest is not a
publisher signature. Trust therefore depends on the fixed GitHub release and
TLS, or the independently pinned checksum used for an offline manifest.

## Scheduled packaging host

`offline-release-watch.sh` checks the fixed CNB release even when all platform
image archives already exist. It validates the manifest checksum and the public
sizes of all three immutable packages. SHA256 verification of archive contents
still happens on `roi download` and again during installation; a HEAD check is
not represented as content verification.

The watcher resolves its ROI helper scripts to one commit SHA per run. Newly
installed scripts inherit the same fixed revision, so an update cannot mix a
packaging script from one main revision with a helper from another. This does
not require extra upload credentials or download large CNB archives on every
30-minute timer tick.

Public CNB snapshot downloads require HTTPS and reject redirects or DNS results
pointing to loopback, private, link-local or reserved addresses. They do not
inherit ambient proxy configuration or proxy credentials. Legacy package
network behavior remains unchanged behind `--legacy-cnb`.
