#!/usr/bin/env python3
"""Fetch one immutable Rainbond CNB release and verify every selected archive.

Only Python's standard library is required. The release manifest is published by
Rainbond, not derived from a mutable TOS directory or a buildpack's main branch.
A checksum fetched beside a GitHub asset provides transport/content integrity;
it is not a publisher signature or an independent trust root.
"""
import argparse
from concurrent.futures import ThreadPoolExecutor
import gzip
import hashlib
import http.client
import io
import ipaddress
import socket
import ssl
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import tarfile
import tempfile
import time
import urllib.error
from urllib.parse import urlencode, urlsplit, urlunsplit
from urllib.request import HTTPRedirectHandler, HTTPSHandler, ProxyHandler, Request, build_opener

RELEASE = re.compile(r'v([0-9]+)\.([0-9]+)\.([0-9]+)-release\Z')
SHA256 = re.compile(r'[0-9a-f]{64}\Z')
DIGEST = re.compile(r'sha256:[0-9a-f]{64}\Z')
SNAPSHOT = re.compile(r'[0-9a-f]{16}\Z')
IMAGE = re.compile(r'[a-z0-9][a-z0-9.:-]*/[a-z0-9._/-]+:[A-Za-z0-9_][A-Za-z0-9_.-]*@sha256:[0-9a-f]{64}\Z')
NAME = re.compile(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,199}\Z')
ARCHITECTURES = ('amd64', 'arm64')
IMAGE_ROLES = {'builder', 'run', 'php_builder', 'php_run', 'buildkit'}
CANONICAL_IMAGE_ROLES = ('builder', 'run', 'buildkit', 'php_builder', 'php_run')
MAX_MANIFEST_SIZE = 8 * 1024 * 1024
OCI_MANIFEST_ACCEPT = ', '.join((
    'application/vnd.oci.image.index.v1+json',
    'application/vnd.docker.distribution.manifest.list.v2+json',
    'application/vnd.oci.image.manifest.v1+json',
    'application/vnd.docker.distribution.manifest.v2+json',
))
SDK_BINDING_KIND = 'rainbond-cnb-snapshot-sdk-binding'
CNB_SDK_INDEX_BASE = 'https://buildpack.rainbond.com/cnb/images/sha256'
SENSITIVE_ENV_VARS = frozenset((
    'GH_TOKEN', 'GITHUB_TOKEN', 'CROSS_REPO_RELEASE_TOKEN', 'E2E_READ_TOKEN',
    'TOS_ACCESS_KEY', 'TOS_SECRET_KEY',
))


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


def copy_https(url, destination, *, attempts=3):
    checked = checked_url(url)
    last_error = None
    for attempt in range(attempts):
        request = Request(checked, headers={'User-Agent': 'rainbond-cnb-release-downloader/1'})
        try:
            with build_opener(ProxyHandler({}), PublicHTTPSHandler(), HTTPSRedirects()).open(request, timeout=120) as response:
                with destination.open('wb') as output:
                    shutil.copyfileobj(response, output, length=1024 * 1024)
            return
        except urllib.error.HTTPError as error:
            if destination.exists():
                destination.unlink()
            if 400 <= error.code < 500 or attempt + 1 >= attempts:
                raise
            last_error = error
        except (urllib.error.URLError, OSError, http.client.HTTPException) as error:
            if destination.exists():
                destination.unlink()
            if attempt + 1 >= attempts:
                raise
            last_error = error
        time.sleep(min(2 ** attempt, 4))
    if last_error is not None:
        raise last_error


def read_https(url, limit, timeout=30):
    request = Request(checked_url(url), headers={'User-Agent': 'rainbond-cnb-release-downloader/1'})
    with build_opener(ProxyHandler({}), PublicHTTPSHandler(), HTTPSRedirects()).open(request, timeout=timeout) as response:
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


def parse_sidecar_checksum(data, expected_name):
    parts = data.decode('ascii').strip().split()
    if len(parts) not in (1, 2) or not SHA256.fullmatch(parts[0]):
        raise ValueError('invalid SHA256 sidecar for ' + expected_name)
    if len(parts) == 2 and parts[1].lstrip('*') != expected_name:
        raise ValueError('checksum sidecar names another file')
    return parts[0]


def parse_checksum(data):
    parts = data.decode('ascii').strip().split()
    if len(parts) not in (1, 2) or not SHA256.fullmatch(parts[0]):
        raise ValueError('invalid manifest SHA256 sidecar')
    if len(parts) == 2 and parts[1].lstrip('*') != 'cnb-release.json':
        raise ValueError('manifest checksum names another file')
    return parts[0]


def _validate_relative_artifact_path(value):
    if not isinstance(value, str) or not value or '\\' in value:
        raise ValueError('unsafe CNB artifact path')
    posix = PurePosixPath(value)
    if posix.is_absolute() or '..' in posix.parts or str(posix) != value or value in ('.', 'manifest.json'):
        raise ValueError('unsafe CNB artifact path')
    return value


def _validate_sdk_binding(binding):
    if not isinstance(binding, dict):
        raise ValueError('sdk_binding must be an object')
    checked_url(binding.get('index_url'))
    if not isinstance(binding.get('index_sha256'), str) or not SHA256.fullmatch(binding['index_sha256']):
        raise ValueError('sdk_binding requires a valid index_sha256')
    checked_url(binding.get('manifest_url'))
    if not isinstance(binding.get('manifest_sha256'), str) or not SHA256.fullmatch(binding['manifest_sha256']):
        raise ValueError('sdk_binding requires a valid manifest_sha256')
    size = binding.get('manifest_size')
    if type(size) is not int or size <= 0:
        raise ValueError('sdk_binding requires a positive manifest_size')


def _validate_artifacts(artifacts):
    if not isinstance(artifacts, list):
        raise ValueError('artifacts must be a list')
    seen_paths = set()
    covered_arches = set()
    for artifact in artifacts:
        if not isinstance(artifact, dict):
            raise ValueError('invalid artifact record')
        rel = _validate_relative_artifact_path(artifact.get('path'))
        if rel in seen_paths:
            raise ValueError('duplicate artifact path: ' + rel)
        seen_paths.add(rel)
        if not isinstance(artifact.get('sha256'), str) or not SHA256.fullmatch(artifact['sha256']):
            raise ValueError('artifact requires a valid SHA256 checksum')
        arches = artifact.get('architectures')
        if (not isinstance(arches, list) or not arches or
                any(a not in ARCHITECTURES for a in arches) or len(set(arches)) != len(arches)):
            raise ValueError('artifact requires valid architecture list')
        covered_arches.update(arches)
    return covered_arches


def unique_manifest_images(manifest):
    """Return deduplicated (role, source_tag, digest, full_ref) in canonical order."""
    images = manifest['images']
    ordered_roles = [r for r in CANONICAL_IMAGE_ROLES if r in images]
    ordered_roles.extend(sorted(r for r in images if r not in CANONICAL_IMAGE_ROLES))
    seen = set()
    unique = []
    for role in ordered_roles:
        ref = images[role]
        if ref in seen:
            continue
        seen.add(ref)
        source, digest = ref.split('@', 1)
        unique.append((role, source, digest, ref))
    return unique


def is_online_delivery_manifest(manifest):
    packages = manifest.get('packages')
    if isinstance(packages, list) and any(
            isinstance(p, dict) and p.get('kind') == 'images' and p.get('architecture') == 'all'
            for p in packages):
        return False
    online_readiness = manifest.get('online_readiness')
    online_flag = isinstance(online_readiness, dict) and online_readiness.get('offline_archive_required') is False
    return bool(manifest.get('sdk_binding') or manifest.get('dependency_mirror') or online_flag)


def _validate_packages_list(packages):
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
    return selectors


def parse_release_version(value):
    if not isinstance(value, str):
        return None
    match = RELEASE.fullmatch(value)
    if not match:
        return None
    return tuple(int(part) for part in match.groups())


def is_compatible_release(manifest_release, expected_release):
    """Allow patch releases (e.g. v6.13.1-release) to reuse an earlier patch's
    frozen CNB manifest within the same major.minor series (e.g. v6.13.0-release)."""
    actual = parse_release_version(manifest_release)
    expected = parse_release_version(expected_release)
    if actual is None or expected is None:
        return False
    return actual[0] == expected[0] and actual[1] == expected[1] and actual[2] <= expected[2]


def validate_manifest(manifest, release, architecture):
    if not isinstance(manifest, dict) or manifest.get('schema_version') != 1:
        raise ValueError('unsupported CNB release schema_version')
    if not is_compatible_release(manifest.get('release'), release):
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

    image_children = manifest.get('image_children')
    if image_children is not None:
        if not isinstance(image_children, dict):
            raise ValueError('image_children must be an object')
        for role, children in image_children.items():
            if role not in images or not isinstance(children, dict) or not children:
                raise ValueError('invalid image_children entry for ' + str(role))
            for arch, digest in children.items():
                if arch not in ARCHITECTURES or not isinstance(digest, str) or not DIGEST.fullmatch(digest):
                    raise ValueError('invalid image_children digest for %s/%s' % (role, arch))

    buildkit_meta = manifest.get('buildkit')
    if buildkit_meta is not None:
        if not isinstance(buildkit_meta, dict):
            raise ValueError('buildkit metadata must be an object')
        bk_image = buildkit_meta.get('image')
        if bk_image is not None:
            if not isinstance(bk_image, str) or not IMAGE.fullmatch(bk_image):
                raise ValueError('invalid buildkit metadata image reference')
            if 'buildkit' in images and bk_image != images['buildkit']:
                raise ValueError('buildkit metadata image differs from images.buildkit')

    dependency_mirror = manifest.get('dependency_mirror')
    if dependency_mirror is not None and dependency_mirror != '':
        checked_url(dependency_mirror)
    sdk_binding = manifest.get('sdk_binding')
    if sdk_binding is not None:
        _validate_sdk_binding(sdk_binding)
    artifact_arches = set()
    if 'artifacts' in manifest and manifest['artifacts'] is not None:
        artifact_arches = _validate_artifacts(manifest['artifacts'])
    online_readiness = manifest.get('online_readiness')
    if online_readiness is not None and not isinstance(online_readiness, dict):
        raise ValueError('online_readiness must be an object')

    packages = manifest.get('packages')
    if packages is None:
        packages = []
    if not isinstance(packages, list):
        raise ValueError('manifest packages must be a list')
    selectors = _validate_packages_list(packages)
    if any(kind == 'images' and arch != 'all' for kind, arch in selectors):
        raise ValueError('release requires one complete all-platform image archive')

    arches = ARCHITECTURES if architecture == 'all' else (architecture,)
    has_images_archive = ('images', 'all') in selectors
    if has_images_archive:
        # Path B: legacy pre-built images/all + native dependency tarballs.
        selected = []
        for arch in arches:
            for kind in ('images', 'dependencies'):
                matches = [p for p in packages if p['kind'] == kind and p['architecture'] in (arch, 'all')]
                if len(matches) != 1:
                    raise ValueError('exactly one %s package is required for %s' % (kind, arch))
                if matches[0] not in selected:
                    selected.append(matches[0])
        return selected

    if not is_online_delivery_manifest(manifest):
        if not packages:
            raise ValueError('manifest must provide offline packages')
        raise ValueError('release requires one complete all-platform image archive')

    # Path A: formal Aliyun OCI images + Volcengine TOS SDKs (dependencies packages,
    # sdk_binding/sdk.json, or dependency_mirror + artifacts).
    selected = []
    has_artifact_mirror = bool(dependency_mirror) and bool(artifact_arches)
    for arch in arches:
        matches = [p for p in packages if p['kind'] == 'dependencies' and p['architecture'] == arch]
        if len(matches) == 1:
            if matches[0] not in selected:
                selected.append(matches[0])
            continue
        if sdk_binding is not None:
            continue
        if has_artifact_mirror and arch in artifact_arches:
            continue
        raise ValueError('exactly one dependencies package or verified TOS SDK source is required for %s' % arch)
    return selected


def _safe_subprocess_env():
    return {k: v for k, v in os.environ.items() if k not in SENSITIVE_ENV_VARS}


def _parse_www_authenticate(header):
    if not header:
        return None, {}
    parts = header.strip().split(None, 1)
    if len(parts) != 2:
        return parts[0].lower(), {}
    scheme, raw_params = parts[0].lower(), parts[1]
    params = {}
    for match in re.finditer(r'([A-Za-z0-9_-]+)=(?:"([^"]*)"|([^,\s]*))', raw_params):
        params[match.group(1)] = match.group(2) if match.group(2) is not None else match.group(3)
    return scheme, params


def _fetch_oci_bearer_token(params):
    realm = checked_url(params.get('realm'))
    parsed = urlsplit(realm)
    query_pairs = []
    if parsed.query:
        query_pairs.append(parsed.query)
    extra = {k: params[k] for k in ('service', 'scope') if params.get(k)}
    if extra:
        query_pairs.append(urlencode(extra))
    token_url = urlunsplit((parsed.scheme, parsed.netloc, parsed.path, '&'.join(query_pairs), ''))
    request = Request(checked_url(token_url), headers={'User-Agent': 'rainbond-cnb-release-downloader/1'})
    with build_opener(ProxyHandler({}), PublicHTTPSHandler(), HTTPSRedirects()).open(request, timeout=120) as response:
        payload = response.read(MAX_MANIFEST_SIZE + 1)
    if len(payload) > MAX_MANIFEST_SIZE:
        raise ValueError('OCI token response exceeds size limit')
    body = json.loads(payload)
    token = body.get('token') or body.get('access_token')
    if not isinstance(token, str) or not token:
        raise ValueError('OCI registry bearer token missing')
    return token


def _check_oci_digest_https(ref):
    source, expected_digest = ref.split('@', 1)
    name_no_tag = source.rsplit(':', 1)[0]
    registry, repo = name_no_tag.split('/', 1)
    manifest_url = checked_url('https://' + registry + '/v2/' + repo + '/manifests/' + expected_digest)
    opener = build_opener(ProxyHandler({}), PublicHTTPSHandler(), HTTPSRedirects())

    def send(method, token=None):
        headers = {
            'User-Agent': 'rainbond-cnb-release-downloader/1',
            'Accept': OCI_MANIFEST_ACCEPT,
        }
        if token:
            headers['Authorization'] = 'Bearer ' + token
        request = Request(manifest_url, method=method, headers=headers)
        return opener.open(request, timeout=120)

    token = None
    try:
        resp = send('HEAD')
    except urllib.error.HTTPError as err:
        if err.code != 401:
            raise ValueError('OCI image unavailable (%s): HTTP %d' % (ref, err.code)) from None
        scheme, params = _parse_www_authenticate(err.headers.get('WWW-Authenticate'))
        if scheme != 'bearer' or not params.get('realm'):
            raise ValueError('unsupported OCI registry authentication for ' + ref) from None
        token = _fetch_oci_bearer_token(params)
        try:
            resp = send('HEAD', token=token)
        except urllib.error.HTTPError as retry_err:
            raise ValueError('OCI image unavailable (%s): HTTP %d' % (ref, retry_err.code)) from None
    with resp:
        header_digest = resp.headers.get('Docker-Content-Digest')
        if header_digest:
            if header_digest.strip().lower() != expected_digest:
                raise ValueError('OCI image digest mismatch for ' + ref)
            return expected_digest
    # Fallback to bounded GET when the registry omits Docker-Content-Digest on HEAD.
    with send('GET', token=token) as resp:
        body = resp.read(MAX_MANIFEST_SIZE + 1)
    if len(body) > MAX_MANIFEST_SIZE:
        raise ValueError('OCI manifest exceeds size limit for ' + ref)
    actual = 'sha256:' + hashlib.sha256(body).hexdigest()
    if actual != expected_digest:
        raise ValueError('OCI image digest mismatch for ' + ref)
    return actual


def check_oci_image_digest(ref):
    """Verify that a digest-pinned OCI image exists and matches its exact digest."""
    if not isinstance(ref, str) or not IMAGE.fullmatch(ref):
        raise ValueError('invalid OCI image reference: ' + str(ref))
    _, expected_digest = ref.split('@', 1)
    crane = shutil.which('crane')
    if crane:
        result = subprocess.run(
            [crane, 'digest', ref],
            env=_safe_subprocess_env(),
            capture_output=True,
            timeout=120,
        )
        if result.returncode != 0:
            raise ValueError('OCI image unavailable via crane: ' + ref)
        actual = result.stdout.decode('utf-8', errors='replace').strip()
        if actual != expected_digest:
            raise ValueError('OCI image digest mismatch for ' + ref)
        return actual
    return _check_oci_digest_https(ref)


def _read_manifest_from_sdk_index(expected_builder, expected_sha256, read_fn):
    """Fetch the independently pinned cnb-release.json via immutable TOS sdk.json."""
    builder_digest = expected_builder.split('@', 1)[1]
    builder_hex = builder_digest.split(':', 1)[1]
    sdk_url = CNB_SDK_INDEX_BASE + '/' + builder_hex + '/sdk.json'
    sdk_raw = read_fn(sdk_url, MAX_MANIFEST_SIZE)
    sdk_doc = json.loads(sdk_raw)
    if (not isinstance(sdk_doc, dict) or sdk_doc.get('schema_version') != 1 or
            sdk_doc.get('kind') != SDK_BINDING_KIND):
        raise ValueError('invalid sdk.json document')
    if sdk_doc.get('builder', {}).get('digest') != builder_digest:
        raise ValueError('sdk.json builder digest differs from expected builder')
    ref = sdk_doc.get('manifestRef')
    if not isinstance(ref, dict):
        raise ValueError('sdk.json missing manifestRef')
    if ref.get('sha256') != expected_sha256:
        raise ValueError('sdk.json manifestRef SHA256 differs from pinned manifest SHA256')
    size = ref.get('size')
    if type(size) is not int or size <= 0 or size > MAX_MANIFEST_SIZE:
        raise ValueError('sdk.json manifestRef size invalid')
    manifest_url = checked_url(ref.get('url'))
    data = read_fn(manifest_url, MAX_MANIFEST_SIZE)
    if len(data) != size or hashlib.sha256(data).hexdigest() != expected_sha256:
        raise ValueError('manifest from sdk.json size or SHA256 mismatch')
    return data


def _fetch_release_manifest(release, manifest_sha256, expected_builder, read_fn):
    """Fetch cnb-release.json from GitHub Release, or pinned TOS sdk.json if unavailable."""
    base = 'https://github.com/goodrain/rainbond/releases/download/' + release
    if not manifest_sha256:
        expected = parse_checksum(read_fn(base + '/cnb-release.json.sha256', 512))
        data = read_fn(base + '/cnb-release.json', MAX_MANIFEST_SIZE)
        return expected, data
    expected = expected_checksum(manifest_sha256)
    try:
        data = read_fn(base + '/cnb-release.json', MAX_MANIFEST_SIZE)
    except (urllib.error.URLError, OSError):
        if not expected_builder:
            raise
        data = _read_manifest_from_sdk_index(expected_builder, expected, read_fn)
    return expected, data


def resolve_sdk_binding_manifest(manifest, read_url=None):
    """Fetch and verify sdk.json and its referenced immutable SDK manifest."""
    read_url = read_url or read_https
    binding = manifest['sdk_binding']
    sdk_raw = read_url(binding['index_url'], MAX_MANIFEST_SIZE)
    if hashlib.sha256(sdk_raw).hexdigest() != binding['index_sha256']:
        raise ValueError('sdk.json SHA256 mismatch')
    sdk_doc = json.loads(sdk_raw)
    if not isinstance(sdk_doc, dict) or sdk_doc.get('schema_version') != 1 or sdk_doc.get('kind') != SDK_BINDING_KIND:
        raise ValueError('invalid sdk.json document')
    builder_digest = manifest['images']['builder'].split('@', 1)[1]
    if sdk_doc.get('builder', {}).get('digest') != builder_digest:
        raise ValueError('sdk.json builder digest differs from release manifest')
    if manifest.get('snapshot') and sdk_doc.get('snapshot') != manifest['snapshot']:
        raise ValueError('sdk.json snapshot differs from release manifest')
    expected_ref = {
        'url': binding['manifest_url'],
        'sha256': binding['manifest_sha256'],
        'size': binding['manifest_size'],
    }
    if sdk_doc.get('manifestRef') != expected_ref:
        raise ValueError('sdk.json manifestRef differs from sdk_binding')
    sdk_manifest_raw = read_url(binding['manifest_url'], MAX_MANIFEST_SIZE)
    if len(sdk_manifest_raw) != binding['manifest_size'] or hashlib.sha256(sdk_manifest_raw).hexdigest() != binding['manifest_sha256']:
        raise ValueError('sdk.json referenced manifest size or SHA256 mismatch')
    sdk_manifest = json.loads(sdk_manifest_raw)
    if not isinstance(sdk_manifest, dict) or sdk_manifest.get('schema_version') != 1:
        raise ValueError('invalid SDK manifest referenced by sdk.json')
    if isinstance(sdk_manifest.get('packages'), list):
        _validate_packages_list(sdk_manifest['packages'])
    if sdk_manifest.get('dependency_mirror'):
        checked_url(sdk_manifest['dependency_mirror'])
    if sdk_manifest.get('artifacts') is not None:
        _validate_artifacts(sdk_manifest['artifacts'])
    return sdk_manifest


def pull_oci_image_crane(ref, layout_dir, *, attempts=3):
    crane = shutil.which('crane')
    if not crane:
        raise ValueError('crane is required in PATH to pull direct formal OCI images')
    last_stderr = ''
    for attempt in range(attempts):
        if attempt > 0 and layout_dir.exists():
            shutil.rmtree(layout_dir)
            layout_dir.mkdir(parents=True, exist_ok=True)
        result = subprocess.run(
            [crane, 'pull', '--format=oci', ref, str(layout_dir)],
            env=_safe_subprocess_env(),
            capture_output=True,
            timeout=3600,
        )
        if result.returncode == 0:
            return
        last_stderr = result.stderr.decode('utf-8', errors='replace').strip()
        if attempt + 1 < attempts:
            time.sleep((attempt + 1) * 5)
    raise ValueError('crane pull failed for %s: %s' % (ref, last_stderr))


def _walk_oci_descriptor(desc, blobs_dir, collected, depth=0):
    if depth > 64:
        raise ValueError('OCI descriptor graph depth exceeds bound')
    if not isinstance(desc, dict):
        raise ValueError('invalid OCI descriptor')
    digest = desc.get('digest', '')
    size = desc.get('size', -1)
    if not isinstance(digest, str) or not DIGEST.fullmatch(digest) or type(size) is not int or size < 0:
        raise ValueError('invalid OCI descriptor digest or size')
    hex_digest = digest[7:]
    blob_path = blobs_dir / hex_digest
    if not blob_path.is_file() or blob_path.is_symlink():
        raise ValueError('missing OCI blob ' + digest)
    if blob_path.stat().st_size != size:
        raise ValueError('OCI blob size mismatch for ' + digest)
    if hex_digest not in collected:
        if file_sha256(blob_path) != hex_digest:
            raise ValueError('OCI blob SHA256 mismatch for ' + digest)
        collected[hex_digest] = blob_path
    media = desc.get('mediaType', '')
    if media in (
        'application/vnd.oci.image.index.v1+json',
        'application/vnd.docker.distribution.manifest.list.v2+json',
    ):
        doc = json.loads(blob_path.read_bytes())
        manifests = doc.get('manifests')
        if not isinstance(manifests, list) or not manifests:
            raise ValueError('empty OCI image index')
        for child in manifests:
            _walk_oci_descriptor(child, blobs_dir, collected, depth + 1)
        if doc.get('subject'):
            _walk_oci_descriptor(doc['subject'], blobs_dir, collected, depth + 1)
    elif media in (
        'application/vnd.oci.image.manifest.v1+json',
        'application/vnd.docker.distribution.manifest.v2+json',
    ):
        doc = json.loads(blob_path.read_bytes())
        if not isinstance(doc.get('config'), dict):
            raise ValueError('OCI image manifest missing config')
        _walk_oci_descriptor(doc['config'], blobs_dir, collected, depth + 1)
        for layer in doc.get('layers', []):
            _walk_oci_descriptor(layer, blobs_dir, collected, depth + 1)
        if doc.get('subject'):
            _walk_oci_descriptor(doc['subject'], blobs_dir, collected, depth + 1)
    elif media == 'application/vnd.oci.artifact.manifest.v1+json':
        doc = json.loads(blob_path.read_bytes())
        for item in doc.get('blobs', []):
            _walk_oci_descriptor(item, blobs_dir, collected, depth + 1)
        if doc.get('subject'):
            _walk_oci_descriptor(doc['subject'], blobs_dir, collected, depth + 1)


def _cached_oci_archive_matches(archive_path, sidecar_path, manifest):
    if not archive_path.is_file() or archive_path.is_symlink():
        return False
    if not sidecar_path.is_file() or sidecar_path.is_symlink():
        return False
    try:
        expected_sha = parse_sidecar_checksum(sidecar_path.read_bytes(), archive_path.name)
    except (OSError, ValueError):
        return False
    if file_sha256(archive_path) != expected_sha:
        return False
    expected_pairs = {(source, digest) for _, source, digest, _ in unique_manifest_images(manifest)}
    try:
        with tarfile.open(archive_path, 'r:gz') as archive:
            index_member = archive.getmember('index.json')
            extracted = archive.extractfile(index_member)
            if extracted is None:
                return False
            root = json.loads(extracted.read())
    except (OSError, ValueError, KeyError, tarfile.TarError):
        return False
    actual_pairs = set()
    for desc in root.get('manifests', []):
        ann = desc.get('annotations') or {}
        name = ann.get('io.containerd.image.name') or ann.get('org.opencontainers.image.ref.name')
        actual_pairs.add((name, desc.get('digest')))
    return actual_pairs == expected_pairs


def _normalize_tarinfo(tarinfo):
    tarinfo.uid = 0
    tarinfo.gid = 0
    tarinfo.uname = ''
    tarinfo.gname = ''
    tarinfo.mtime = 0
    tarinfo.mode = 0o644
    return tarinfo


def _open_deterministic_targz(destination):
    raw_out = destination.open('wb')
    gz = gzip.GzipFile(filename='', mode='wb', fileobj=raw_out, mtime=0)
    tar = tarfile.open(fileobj=gz, mode='w')
    return raw_out, gz, tar


def pull_and_pack_oci_images(manifest, destination, *, pull_oci=None):
    """Pull every unique digest-pinned image via OCI layout and pack cnb-images-all.tar.gz."""
    pull_oci = pull_oci or pull_oci_image_crane
    unique = unique_manifest_images(manifest)
    with tempfile.TemporaryDirectory(prefix='.cnb-oci-', dir=destination.parent) as work:
        work_path = Path(work)
        collected_blobs = {}
        combined_manifests = []
        for index, (role, source, digest, full_ref) in enumerate(unique):
            role_dir = work_path / ('role-%d-%s' % (index, role))
            role_dir.mkdir()
            pull_oci(full_ref, role_dir)
            layout_file = role_dir / 'oci-layout'
            index_file = role_dir / 'index.json'
            if not layout_file.is_file() or not index_file.is_file():
                raise ValueError('pulled OCI layout missing oci-layout or index.json for ' + role)
            layout = json.loads(layout_file.read_bytes())
            if layout.get('imageLayoutVersion') != '1.0.0':
                raise ValueError('unsupported OCI layout version for ' + role)
            root = json.loads(index_file.read_bytes())
            manifests = root.get('manifests')
            if root.get('schemaVersion') != 2 or not isinstance(manifests, list) or len(manifests) != 1:
                raise ValueError('expected single root OCI descriptor for ' + role)
            descriptor = dict(manifests[0])
            if descriptor.get('digest') != digest:
                raise ValueError('pulled OCI digest mismatch for ' + role)
            _walk_oci_descriptor(descriptor, role_dir / 'blobs' / 'sha256', collected_blobs)
            annotations = dict(descriptor.get('annotations') or {})
            annotations['io.containerd.image.name'] = source
            annotations['org.opencontainers.image.ref.name'] = source
            descriptor['annotations'] = annotations
            combined_manifests.append(descriptor)

        oci_layout_bytes = b'{"imageLayoutVersion":"1.0.0"}'
        index_bytes = json.dumps({'schemaVersion': 2, 'manifests': combined_manifests}, separators=(',', ':')).encode()
        raw_out, gz, tar = _open_deterministic_targz(destination)
        try:
            for name, payload in (('oci-layout', oci_layout_bytes), ('index.json', index_bytes)):
                info = _normalize_tarinfo(tarfile.TarInfo(name))
                info.size = len(payload)
                tar.addfile(info, io.BytesIO(payload))
            for hex_digest in sorted(collected_blobs):
                blob_path = collected_blobs[hex_digest]
                tar.add(blob_path, arcname='blobs/sha256/' + hex_digest, recursive=False, filter=_normalize_tarinfo)
        finally:
            tar.close()
            gz.close()
            raw_out.close()
    return file_sha256(destination)


def pack_dependency_artifacts(manifest, arch, destination, *, copy_url=copy_https, artifact_cache=None):
    """Download verified TOS dependency artifacts for arch and pack cnb-packages-<arch>.tar.gz."""
    mirror = manifest['dependency_mirror'].rstrip('/')
    arch_artifacts = [a for a in manifest['artifacts'] if arch in a['architectures']]
    if not arch_artifacts:
        raise ValueError('no dependency artifacts declared for ' + arch)
    with tempfile.TemporaryDirectory(prefix='.cnb-deps-', dir=destination.parent) as work:
        work_path = Path(work)

        def fetch_one(item):
            idx, artifact = item
            rel = _validate_relative_artifact_path(artifact['path'])
            cached_file = (artifact_cache / artifact['sha256']) if artifact_cache is not None else None
            if cached_file is not None and cached_file.is_file() and file_sha256(cached_file) == artifact['sha256']:
                return rel, cached_file
            temp_file = work_path / ('artifact-%d' % idx)
            copy_url(mirror + '/' + rel, temp_file)
            if file_sha256(temp_file) != artifact['sha256']:
                raise ValueError('dependency artifact SHA256 mismatch: ' + rel)
            if cached_file is not None:
                os.replace(temp_file, cached_file)
                return rel, cached_file
            return rel, temp_file

        indexed = list(enumerate(arch_artifacts))
        if copy_url is copy_https and len(indexed) > 1:
            with ThreadPoolExecutor(max_workers=8) as pool:
                staged = list(pool.map(fetch_one, indexed))
        else:
            staged = [fetch_one(item) for item in indexed]
        dep_manifest = {
            'schema_version': 1,
            'release': manifest['release'],
            'snapshot': manifest.get('snapshot', ''),
            'images': manifest['images'],
            'artifacts': [
                {'path': a['path'], 'sha256': a['sha256'], 'architectures': [arch]}
                for a in arch_artifacts
            ],
            'buildpacks': [
                bp for bp in manifest.get('buildpacks', [])
                if isinstance(bp, dict) and bp.get('arch') == arch
            ],
        }
        manifest_bytes = json.dumps(dep_manifest, sort_keys=True, separators=(',', ':')).encode()
        raw_out, gz, tar = _open_deterministic_targz(destination)
        try:
            info = _normalize_tarinfo(tarfile.TarInfo('manifest.json'))
            info.size = len(manifest_bytes)
            tar.addfile(info, io.BytesIO(manifest_bytes))
            for rel, temp_file in sorted(staged, key=lambda pair: pair[0]):
                tar.add(temp_file, arcname=rel, recursive=False, filter=_normalize_tarinfo)
        finally:
            tar.close()
            gz.close()
            raw_out.close()
    validate_dependency_archive(destination)
    return file_sha256(destination)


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


def _download_verified_package(package, output_dir, staging, copy_url, *, write_sidecar=False):
    destination = output_dir / package['name']
    if destination.is_symlink():
        raise ValueError('package destination cannot be a symlink')
    if destination.is_file() and file_sha256(destination) == package['sha256']:
        if package['kind'] == 'dependencies':
            validate_dependency_archive(destination)
        if write_sidecar:
            sidecar = output_dir / (package['name'] + '.sha256')
            if not sidecar.is_file():
                atomic_write(sidecar, (package['sha256'] + '  ' + package['name'] + '\n').encode())
        return None
    temporary = staging / package['name']
    copy_url(package['url'], temporary)
    if file_sha256(temporary) != package['sha256']:
        raise ValueError('package SHA256 mismatch: ' + package['name'])
    if package['kind'] == 'dependencies':
        validate_dependency_archive(temporary)
    return temporary, destination, package['sha256']


def download_release(release, output_dir, architecture='all', *, manifest_file=None,
                     manifest_sha256=None, expected_builder=None, expected_run=None,
                     copy_url=copy_https, pull_oci=None, read_url=None, include_images=True):
    if not RELEASE.fullmatch(release):
        raise ValueError('expected a fixed release tag vX.Y.Z-release')
    if architecture not in (*ARCHITECTURES, 'all'):
        raise ValueError('unsupported architecture')
    validate_publisher_inputs(manifest_sha256, expected_builder, expected_run)
    read_fn = read_url or read_https
    if manifest_file is not None:
        if not manifest_sha256 or not SHA256.fullmatch(manifest_sha256):
            raise ValueError('--manifest-file requires an independently supplied --manifest-sha256')
        data = Path(manifest_file).read_bytes()
        expected = manifest_sha256
    else:
        expected, data = _fetch_release_manifest(release, manifest_sha256, expected_builder, read_fn)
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

    arches = ARCHITECTURES if architecture == 'all' else (architecture,)
    has_images_archive = any(p['kind'] == 'images' and p['architecture'] == 'all' for p in selected)

    with tempfile.TemporaryDirectory(prefix='.cnb-release-', dir=output_dir) as temp:
        staging = Path(temp)
        downloaded = []
        sidecars = []
        for package in selected:
            if not include_images and package['kind'] == 'images':
                continue
            result = _download_verified_package(package, output_dir, staging, copy_url)
            if result is not None:
                downloaded.append((result[0], result[1]))

        if not has_images_archive:
            if include_images:
                # Path A: pack direct formal OCI images into cnb-images-all.tar.gz.
                images_name = 'cnb-images-all.tar.gz'
                images_dest = output_dir / images_name
                images_sidecar = output_dir / (images_name + '.sha256')
                if images_dest.is_symlink() or images_sidecar.is_symlink():
                    raise ValueError('package destination cannot be a symlink')
                if not _cached_oci_archive_matches(images_dest, images_sidecar, manifest):
                    images_temp = staging / images_name
                    images_sha = pull_and_pack_oci_images(manifest, images_temp, pull_oci=pull_oci)
                    downloaded.append((images_temp, images_dest))
                    sidecars.append((images_sidecar, (images_sha + '  ' + images_name + '\n').encode()))

            # Resolve any architecture whose dependency archive was not directly in manifest['packages'].
            selected_dep_arches = {p['architecture'] for p in selected if p['kind'] == 'dependencies'}
            missing_dep_arches = [a for a in arches if a not in selected_dep_arches]
            if missing_dep_arches:
                sdk_manifest = resolve_sdk_binding_manifest(manifest, read_url=read_fn) if manifest.get('sdk_binding') else manifest
                sdk_packages = sdk_manifest.get('packages') if isinstance(sdk_manifest.get('packages'), list) else []
                artifact_cache = None
                if len(missing_dep_arches) > 1:
                    artifact_cache = staging / '.artifact-cache'
                    artifact_cache.mkdir(exist_ok=True)
                for arch in missing_dep_arches:
                    dep_name = 'cnb-packages-' + arch + '.tar.gz'
                    dep_dest = output_dir / dep_name
                    dep_sidecar = output_dir / (dep_name + '.sha256')
                    if dep_dest.is_symlink() or dep_sidecar.is_symlink():
                        raise ValueError('package destination cannot be a symlink')
                    matches = [p for p in sdk_packages if p.get('kind') == 'dependencies' and p.get('architecture') == arch]
                    if len(matches) == 1:
                        pkg_entry = dict(matches[0], name=dep_name)
                        result = _download_verified_package(pkg_entry, output_dir, staging, copy_url, write_sidecar=True)
                        if result is not None:
                            downloaded.append((result[0], result[1]))
                            sidecars.append((dep_sidecar,
                                             (result[2] + '  ' + dep_name + '\n').encode()))
                    else:
                        cached_ok = False
                        if dep_dest.is_file() and dep_sidecar.is_file():
                            try:
                                cached_sha = parse_sidecar_checksum(dep_sidecar.read_bytes(), dep_name)
                                if file_sha256(dep_dest) == cached_sha:
                                    validate_dependency_archive(dep_dest)
                                    cached_ok = True
                            except (OSError, ValueError, tarfile.TarError):
                                cached_ok = False
                        if not cached_ok:
                            dep_temp = staging / dep_name
                            dep_sha = pack_dependency_artifacts(
                                sdk_manifest, arch, dep_temp,
                                copy_url=copy_url, artifact_cache=artifact_cache,
                            )
                            downloaded.append((dep_temp, dep_dest))
                            sidecars.append((dep_sidecar, (dep_sha + '  ' + dep_name + '\n').encode()))

        for temporary, destination in downloaded:
            os.replace(temporary, destination)
        for sidecar_path, sidecar_bytes in sidecars:
            atomic_write(sidecar_path, sidecar_bytes)
        # The manifest is the commit marker. No partial download gets a manifest.
        atomic_write(output_dir / 'cnb-release.json.sha256', (expected + '  cnb-release.json\n').encode())
        atomic_write(current, data)
    return manifest


def check_https_size(url, expected_size):
    request = Request(checked_url(url), method='HEAD', headers={'User-Agent': 'rainbond-cnb-release-downloader/1'})
    with build_opener(ProxyHandler({}), PublicHTTPSHandler(), HTTPSRedirects()).open(request, timeout=120) as response:
        length = int(response.headers.get('Content-Length', '-1'))
        if expected_size is None:
            if length <= 0:
                raise ValueError('CNB resource is unavailable or empty')
        elif length != expected_size:
            raise ValueError('CNB package is unavailable or has the wrong size')


def check_release_availability(release, architecture='all', *, manifest_sha256=None,
                               expected_builder=None, expected_run=None, head=check_https_size,
                               check_image=None, read_url=None):
    """Lightweight watcher check; content hashes are still checked on download."""
    if not RELEASE.fullmatch(release):
        raise ValueError('expected a fixed release tag vX.Y.Z-release')
    if architecture not in (*ARCHITECTURES, 'all'):
        raise ValueError('unsupported architecture')
    validate_publisher_inputs(manifest_sha256, expected_builder, expected_run)
    read_fn = read_url or read_https
    image_checker = check_image or check_oci_image_digest
    expected, data = _fetch_release_manifest(release, manifest_sha256, expected_builder, read_fn)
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

    has_images_archive = any(p['kind'] == 'images' and p['architecture'] == 'all' for p in selected)
    if not has_images_archive:
        # Path A: verify every unique formal OCI image digest directly against the registry.
        for _, _, _, full_ref in unique_manifest_images(manifest):
            image_checker(full_ref)
        arches = ARCHITECTURES if architecture == 'all' else (architecture,)
        selected_dep_arches = {p['architecture'] for p in selected if p['kind'] == 'dependencies'}
        missing_dep_arches = [a for a in arches if a not in selected_dep_arches]
        if missing_dep_arches:
            sdk_manifest = resolve_sdk_binding_manifest(manifest, read_url=read_fn) if manifest.get('sdk_binding') else manifest
            sdk_packages = sdk_manifest.get('packages') if isinstance(sdk_manifest.get('packages'), list) else []
            checked_artifacts = set()
            pending_artifact_urls = []
            for arch in missing_dep_arches:
                matches = [p for p in sdk_packages if p.get('kind') == 'dependencies' and p.get('architecture') == arch]
                if len(matches) == 1:
                    size = matches[0].get('size')
                    if type(size) is not int or size <= 0:
                        raise ValueError('SDK package availability requires a positive release size')
                    head(matches[0]['url'], size)
                else:
                    mirror = sdk_manifest.get('dependency_mirror', '').rstrip('/')
                    artifacts = [a for a in sdk_manifest.get('artifacts', []) if arch in a.get('architectures', [])]
                    if not mirror or not artifacts:
                        raise ValueError('missing verified TOS SDK artifacts for ' + arch)
                    for artifact in artifacts:
                        url = mirror + '/' + artifact['path']
                        if url not in checked_artifacts:
                            checked_artifacts.add(url)
                            pending_artifact_urls.append(url)
            if pending_artifact_urls:
                if head is check_https_size and len(pending_artifact_urls) > 1:
                    with ThreadPoolExecutor(max_workers=8) as pool:
                        futures = [pool.submit(head, url, None) for url in pending_artifact_urls]
                        for future in futures:
                            future.result()
                else:
                    for url in pending_artifact_urls:
                        head(url, None)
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
    parser.add_argument('--skip-images', action='store_true', help='Skip pulling and packing cnb-images-all.tar.gz (only pack dependency archives and manifest)')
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
                                        expected_builder=args.expected_builder, expected_run=args.expected_run,
                                        include_images=not args.skip_images)
    except (OSError, ValueError, tarfile.TarError) as error:
        parser.exit(1, 'CNB release download failed: %s\n' % error)
    action = 'CNB package availability checked' if args.check_availability else 'Verified CNB release'
    print('%s %s (%s)' % (action, manifest['release'], args.architecture))


if __name__ == '__main__':
    main()
