#!/usr/bin/env python3
"""Fetch one immutable Rainbond CNB release and verify every selected archive.

Only Python's standard library is required. The release manifest is published by
Rainbond, not derived from a mutable TOS directory or a buildpack's main branch.
A checksum fetched beside a GitHub asset provides transport/content integrity;
it is not a publisher signature or an independent trust root.
"""
import argparse
import hashlib
import http.client
import ipaddress
import socket
import ssl
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import tarfile
import tempfile
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, HTTPSHandler, ProxyHandler, Request, build_opener

RELEASE = re.compile(r'v[0-9]+\.[0-9]+\.[0-9]+-release\Z')
SHA256 = re.compile(r'[0-9a-f]{64}\Z')
SNAPSHOT = re.compile(r'[0-9a-f]{16}\Z')
IMAGE = re.compile(r'[a-z0-9][a-z0-9.:-]*/[a-z0-9._/-]+:[A-Za-z0-9_][A-Za-z0-9_.-]*@sha256:[0-9a-f]{64}\Z')
NAME = re.compile(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,199}\Z')
ARCHITECTURES = ('amd64', 'arm64')
IMAGE_ROLES = {'builder', 'run', 'php_builder', 'php_run', 'buildkit'}
MAX_MANIFEST_SIZE = 8 * 1024 * 1024


def checked_url(url):
    if not isinstance(url, str):
        raise ValueError('package URL must be HTTPS')
    parsed = urlsplit(url)
    if (parsed.scheme != 'https' or not parsed.hostname or parsed.username or
            parsed.password or parsed.fragment):
        raise ValueError('package URL must be HTTPS without embedded credentials or fragments')
    try:
        address = ipaddress.ip_address(parsed.hostname)
    except ValueError:
        address = None
    if address is not None and not address.is_global:
        raise ValueError('CNB download destination must be public')
    return url


class PublicHTTPSConnection(http.client.HTTPSConnection):
    """Dial only the public addresses actually verified by this lookup."""
    def connect(self):
        addresses = socket.getaddrinfo(self.host, self.port, type=socket.SOCK_STREAM)
        if not addresses or any(not ipaddress.ip_address(row[4][0]).is_global for row in addresses):
            raise ValueError('CNB download resolved to a non-public address')
        last_error = None
        for family, socktype, proto, _, address in addresses:
            candidate = socket.socket(family, socktype, proto)
            try:
                candidate.settimeout(self.timeout)
                candidate.connect(address)
                self.sock = self._context.wrap_socket(candidate, server_hostname=self.host)
                return
            except OSError as error:
                candidate.close()
                last_error = error
        raise OSError('could not connect to CNB download host') from last_error


class PublicHTTPSHandler(HTTPSHandler):
    def https_open(self, request):
        return self.do_open(PublicHTTPSConnection, request, context=ssl.create_default_context())


class HTTPSRedirects(HTTPRedirectHandler):
    def redirect_request(self, request, fp, code, msg, headers, newurl):
        checked_url(newurl)
        return super().redirect_request(request, fp, code, msg, headers, newurl)


def copy_https(url, destination):
    request = Request(checked_url(url), headers={'User-Agent': 'rainbond-cnb-release-downloader/1'})
    with build_opener(ProxyHandler({}), PublicHTTPSHandler(), HTTPSRedirects()).open(request, timeout=120) as response:
        with destination.open('wb') as output:
            shutil.copyfileobj(response, output, length=1024 * 1024)


def read_https(url, limit):
    request = Request(checked_url(url), headers={'User-Agent': 'rainbond-cnb-release-downloader/1'})
    with build_opener(ProxyHandler({}), PublicHTTPSHandler(), HTTPSRedirects()).open(request, timeout=120) as response:
        data = response.read(limit + 1)
    if len(data) > limit:
        raise ValueError('release metadata exceeds size limit')
    return data


def file_sha256(path):
    digest = hashlib.sha256()
    with path.open('rb') as source:
        for block in iter(lambda: source.read(1024 * 1024), b''):
            digest.update(block)
    return digest.hexdigest()


def parse_checksum(data):
    parts = data.decode('ascii').strip().split()
    if len(parts) not in (1, 2) or not SHA256.fullmatch(parts[0]):
        raise ValueError('invalid manifest SHA256 sidecar')
    if len(parts) == 2 and parts[1].lstrip('*') != 'cnb-release.json':
        raise ValueError('manifest checksum names another file')
    return parts[0]


def validate_manifest(manifest, release, architecture):
    if not isinstance(manifest, dict) or manifest.get('schema_version') != 1:
        raise ValueError('unsupported CNB release schema_version')
    if manifest.get('release') != release:
        raise ValueError('manifest release does not match requested release')
    snapshot = manifest.get('snapshot', '')
    if not isinstance(snapshot, str) or (snapshot and not SNAPSHOT.fullmatch(snapshot)):
        raise ValueError('invalid CNB release snapshot identity')
    images = manifest.get('images')
    if not isinstance(images, dict) or not {'builder', 'run'} <= images.keys():
        raise ValueError('manifest must provide builder and run image references')
    if bool(images.get('php_builder')) != bool(images.get('php_run')):
        raise ValueError('PHP builder and run images must be paired')
    for role, image in images.items():
        if role not in IMAGE_ROLES or not isinstance(image, str) or not IMAGE.fullmatch(image):
            raise ValueError('invalid or unpinned image reference for ' + str(role))
        if image.split('@', 1)[0].rsplit(':', 1)[1] in ('latest', 'main', 'master'):
            raise ValueError('mutable image tag is not allowed')
    by_arch = manifest.get('images_by_arch', {})
    if not isinstance(by_arch, dict):
        raise ValueError('images_by_arch must be an object')
    for arch, arch_images in by_arch.items():
        if arch not in ARCHITECTURES or not isinstance(arch_images, dict):
            raise ValueError('invalid images_by_arch entry')
        for role, image in arch_images.items():
            if (role not in images or not isinstance(image, str) or not IMAGE.fullmatch(image) or
                    image.split('@', 1)[0] != images[role].split('@', 1)[0]):
                raise ValueError('architecture-pinned image must preserve the frozen repository and tag')
        if not {'builder', 'run'} <= arch_images.keys():
            raise ValueError('architecture images must provide builder and run')
    packages = manifest.get('packages')
    if not isinstance(packages, list) or not packages:
        raise ValueError('manifest must provide offline packages')
    names, selectors = set(), set()
    for package in packages:
        if not isinstance(package, dict):
            raise ValueError('invalid package record')
        name = package.get('name', '')
        if not isinstance(name, str) or not NAME.fullmatch(name) or '..' in name:
            raise ValueError('unsafe package filename')
        if not name.endswith('.tar.gz'):
            raise ValueError('fixed package must be a tar.gz archive')
        if name in names:
            raise ValueError('duplicate package filename')
        names.add(name)
        selector = (package.get('kind'), package.get('architecture'))
        if selector[0] not in ('images', 'dependencies') or selector[1] not in (*ARCHITECTURES, 'all'):
            raise ValueError('unsupported package kind or architecture')
        if (selector[0] == 'images' and selector[1] != 'all') or (selector[0] == 'dependencies' and selector[1] == 'all'):
            raise ValueError('release requires complete image indices and architecture-specific dependencies')
        if selector in selectors:
            raise ValueError('duplicate package kind/architecture')
        selectors.add(selector)
        if not isinstance(package.get('sha256'), str) or not SHA256.fullmatch(package['sha256']):
            raise ValueError('package requires a SHA256 checksum')
        checked_url(package.get('url'))
    if ('images', 'all') not in selectors or any(kind == 'images' and arch != 'all' for kind, arch in selectors):
        raise ValueError('release requires one complete all-platform image archive')
    arches = ARCHITECTURES if architecture == 'all' else (architecture,)
    selected = []
    for arch in arches:
        for kind in ('images', 'dependencies'):
            matches = [p for p in packages if p['kind'] == kind and p['architecture'] in (arch, 'all')]
            if len(matches) != 1:
                raise ValueError('exactly one %s package is required for %s' % (kind, arch))
            if matches[0] not in selected:
                selected.append(matches[0])
    return selected


def validate_expected_images(manifest, expected_builder, expected_run):
    # The platform publisher supplies the exact pair frozen into platform code.
    # ROI never discovers a latest Builder or derives its tag from platform tag.
    if expected_builder is None and expected_run is None:
        return
    for role, expected in (('builder', expected_builder), ('run', expected_run)):
        if manifest['images'][role] != expected:
            raise ValueError('CNB manifest ' + role + ' differs from the frozen platform reference')


def validate_publisher_inputs(manifest_sha256, expected_builder, expected_run):
    expected_checksum(manifest_sha256)
    if expected_builder is None and expected_run is None:
        return
    if not manifest_sha256 or not expected_builder or not expected_run:
        raise ValueError('publisher binding requires manifest SHA256 and both frozen image references')
    if not all(isinstance(ref, str) and IMAGE.fullmatch(ref) for ref in (expected_builder, expected_run)):
        raise ValueError('expected platform images must be tag@sha256 pinned')


def expected_checksum(value):
    if value is not None and (not isinstance(value, str) or not SHA256.fullmatch(value)):
        raise ValueError('invalid independently pinned manifest SHA256')
    return value


def validate_dependency_archive(path):
    # tarfile in supported system Pythons understands gzip but not zstd. Keep
    # zstd packages checksum verified; the remote installer validates listings.
    if path.name.endswith('.zst'):
        return
    with tarfile.open(path, 'r:gz') as archive:
        for member in archive:
            name = PurePosixPath(member.name)
            if (name.is_absolute() or '..' in name.parts or '\\' in member.name or
                    not (member.isfile() or member.isdir())):
                raise ValueError('unsafe archive member: ' + member.name)


def atomic_write(destination, data):
    fd, temp = tempfile.mkstemp(prefix='.cnb-metadata-', dir=destination.parent)
    try:
        with os.fdopen(fd, 'wb') as output:
            output.write(data)
        os.replace(temp, destination)
    finally:
        if os.path.exists(temp):
            os.unlink(temp)


def download_release(release, output_dir, architecture='all', *, manifest_file=None,
                     manifest_sha256=None, expected_builder=None, expected_run=None, copy_url=copy_https):
    if not RELEASE.fullmatch(release):
        raise ValueError('expected a fixed release tag vX.Y.Z-release')
    if architecture not in (*ARCHITECTURES, 'all'):
        raise ValueError('unsupported architecture')
    validate_publisher_inputs(manifest_sha256, expected_builder, expected_run)
    if manifest_file is not None:
        if not manifest_sha256 or not SHA256.fullmatch(manifest_sha256):
            raise ValueError('--manifest-file requires an independently supplied --manifest-sha256')
        data = Path(manifest_file).read_bytes()
        expected = manifest_sha256
    else:
        base = 'https://github.com/goodrain/rainbond/releases/download/' + release
        expected = manifest_sha256 or parse_checksum(read_https(base + '/cnb-release.json.sha256', 512))
        data = read_https(base + '/cnb-release.json', MAX_MANIFEST_SIZE)
    if len(data) > MAX_MANIFEST_SIZE:
        raise ValueError('release metadata exceeds size limit')
    if hashlib.sha256(data).hexdigest() != expected:
        raise ValueError('manifest SHA256 mismatch')
    manifest = json.loads(data)
    selected = validate_manifest(manifest, release, architecture)
    validate_expected_images(manifest, expected_builder, expected_run)
    output_dir = Path(output_dir)
    output_dir.mkdir(parents=True, exist_ok=True)
    if output_dir.is_symlink():
        raise ValueError('output directory cannot be a symlink')
    current = output_dir / 'cnb-release.json'
    if current.exists() and current.read_bytes() != data:
        raise ValueError('output directory already contains a different release; choose a new directory')
    with tempfile.TemporaryDirectory(prefix='.cnb-release-', dir=output_dir) as temp:
        staging = Path(temp)
        downloaded = []
        for package in selected:
            destination = output_dir / package['name']
            if destination.is_symlink():
                raise ValueError('package destination cannot be a symlink')
            if destination.is_file() and file_sha256(destination) == package['sha256']:
                if package['kind'] == 'dependencies':
                    validate_dependency_archive(destination)
                continue
            temporary = staging / package['name']
            copy_url(package['url'], temporary)
            if file_sha256(temporary) != package['sha256']:
                raise ValueError('package SHA256 mismatch: ' + package['name'])
            if package['kind'] == 'dependencies':
                validate_dependency_archive(temporary)
            downloaded.append((temporary, destination))
        for temporary, destination in downloaded:
            os.replace(temporary, destination)
        # The manifest is the commit marker. No partial download gets a manifest.
        atomic_write(output_dir / 'cnb-release.json.sha256', (expected + '  cnb-release.json\n').encode())
        atomic_write(current, data)
    return manifest



def check_https_size(url, expected_size):
    request = Request(checked_url(url), method='HEAD', headers={'User-Agent': 'rainbond-cnb-release-downloader/1'})
    with build_opener(ProxyHandler({}), PublicHTTPSHandler(), HTTPSRedirects()).open(request, timeout=120) as response:
        if int(response.headers.get('Content-Length', '-1')) != expected_size:
            raise ValueError('CNB package is unavailable or has the wrong size')


def check_release_availability(release, architecture='all', *, manifest_sha256=None,
                               expected_builder=None, expected_run=None, head=check_https_size):
    """Lightweight watcher check; content hashes are still checked on download."""
    if not RELEASE.fullmatch(release):
        raise ValueError('expected a fixed release tag vX.Y.Z-release')
    validate_publisher_inputs(manifest_sha256, expected_builder, expected_run)
    base = 'https://github.com/goodrain/rainbond/releases/download/' + release
    expected = expected_checksum(manifest_sha256) or parse_checksum(read_https(base + '/cnb-release.json.sha256', 512))
    data = read_https(base + '/cnb-release.json', MAX_MANIFEST_SIZE)
    if hashlib.sha256(data).hexdigest() != expected:
        raise ValueError('manifest SHA256 mismatch')
    manifest = json.loads(data)
    selected = validate_manifest(manifest, release, architecture)
    validate_expected_images(manifest, expected_builder, expected_run)
    for package in selected:
        size = package.get('size')
        if type(size) is not int or size <= 0:
            raise ValueError('package availability requires a positive release size')
        head(package['url'], size)
    return manifest

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--release', required=True)
    parser.add_argument('--output-dir', default='offline-packages')
    parser.add_argument('--architecture', choices=(*ARCHITECTURES, 'all'), default='all')
    parser.add_argument('--manifest-file', type=Path)
    parser.add_argument('--manifest-sha256', help='Independent fixed descriptor checksum from the platform publisher')
    parser.add_argument('--expected-builder', help='Exact Builder tag@digest frozen into platform code')
    parser.add_argument('--expected-run', help='Exact paired Run tag@digest frozen into platform code')
    parser.add_argument('--metadata-output', type=Path, help='Optional metadata-only JSON output for a CI availability summary')
    parser.add_argument('--check-availability', action='store_true', help='Verify fixed release metadata and package HTTP sizes without downloading full archives')
    args = parser.parse_args()
    try:
        if args.check_availability:
            if args.manifest_file:
                raise ValueError('--check-availability uses fixed release attachments')
            manifest = check_release_availability(args.release, args.architecture,
                manifest_sha256=args.manifest_sha256, expected_builder=args.expected_builder, expected_run=args.expected_run)
            if args.metadata_output:
                atomic_write(args.metadata_output, (json.dumps(manifest, sort_keys=True, indent=2) + '\n').encode())
        else:
            if args.metadata_output:
                raise ValueError('--metadata-output is only supported with --check-availability')
            manifest = download_release(args.release, args.output_dir, args.architecture,
                                        manifest_file=args.manifest_file, manifest_sha256=args.manifest_sha256,
                                        expected_builder=args.expected_builder, expected_run=args.expected_run)
    except (OSError, ValueError, tarfile.TarError) as error:
        parser.exit(1, 'CNB release download failed: %s\n' % error)
    action = 'CNB package availability checked' if args.check_availability else 'Verified CNB release'
    print('%s %s (%s)' % (action, manifest['release'], args.architecture))


if __name__ == '__main__':
    main()
