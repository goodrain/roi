# CNB offline release snapshots

New `roi download` runs resolve CNB assets from the exact platform release:

```sh
roi download --rbd-version v6.12.0-release --arch all
roi addon sourcebuild --multiarch
```

The fixed GitHub release must contain `cnb-release.json` and
`cnb-release.json.sha256`. Missing or invalid metadata stops the download; it
never falls back to `main`, `latest`, or the mutable TOS CNB directory.

A snapshot includes one complete image index archive (`architecture: all`) and
native dependency archives for amd64 and arm64. Package names, URLs and SHA256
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

Existing sourcebuild assets without a release manifest continue using the old
installer path. To explicitly download assets for historical platform releases
that never had a manifest:

```sh
roi download --rbd-version v6.4.0-release --legacy-cnb
```

This mode uses historical mutable URLs and provides no snapshot consistency
guarantee. Use a separate directory; mixing fixed and legacy metadata is
rejected. Updating CNB assets does not rebuild or patch existing business images.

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
