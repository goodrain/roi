import copy
import hashlib
import importlib.util
import io
import json
import os
import subprocess
import sys
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location('download_cnb_release', Path(__file__).with_name('download-cnb-release.py'))
module = importlib.util.module_from_spec(spec)


class DownloadReleaseTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec.loader.exec_module(module)

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.output = self.root / 'offline-packages'
        archive = io.BytesIO()
        with tarfile.open(fileobj=archive, mode='w:gz') as tar:
            member = tarfile.TarInfo('dist/runtime.tgz')
            member.size = 7
            tar.addfile(member, io.BytesIO(b'runtime'))
        self.payload = archive.getvalue()
        self.requests = []
        self.manifest = {
            'schema_version': 1, 'release': 'v6.12.0-release',
            'images': {
                name: 'registry.example.invalid/cnb/%s:v1@sha256:%s' % (name, 'a' * 64)
                for name in ('builder', 'run', 'php_builder', 'php_run', 'buildkit')
            },
            'packages': [
                {'name': 'cnb-%s-%s.tar.gz' % (kind, arch), 'kind': kind, 'architecture': arch,
                 'url': 'https://packages.example.invalid/releases/snapshot/%s/%s.tar.gz' % (kind, arch),
                 'sha256': hashlib.sha256(self.payload).hexdigest()}
                for kind, arch in (('images', 'all'), ('dependencies', 'amd64'), ('dependencies', 'arm64'))
            ],
        }

    def invoke(self, manifest=None, expected=None, copier=None):
        data = json.dumps(manifest or self.manifest).encode()
        path = self.root / 'manifest.json'
        path.write_bytes(data)
        return module.download_release('v6.12.0-release', self.output, 'all',
            manifest_file=path, manifest_sha256=expected or hashlib.sha256(data).hexdigest(),
            copy_url=copier or self.copy_url)

    def copy_url(self, url, destination):
        self.requests.append(url)
        destination.write_bytes(self.payload)

    def test_downloads_both_architectures_and_preserves_fixed_images(self):
        self.invoke()
        self.assertEqual(len(self.requests), 3)
        self.assertEqual(json.loads((self.output / 'cnb-release.json').read_text()), self.manifest)
        self.assertTrue((self.output / 'cnb-release.json.sha256').is_file())
        self.assertTrue(all((self.output / p['name']).is_file() for p in self.manifest['packages']))
        self.invoke()
        self.assertEqual(len(self.requests), 3, 'verified cached packages should not redownload')

    def test_expected_platform_pair_is_independent_of_platform_version(self):
        # The publisher freezes upstream version tags before compiling platform.
        self.manifest['images']['builder'] = 'registry.example.invalid/cnb/ubuntu-noble-builder:0.0.119@sha256:' + 'a' * 64
        self.manifest['images']['run'] = 'registry.example.invalid/cnb/ubuntu-noble-run:0.0.85@sha256:' + 'b' * 64
        data = json.dumps(self.manifest).encode()
        manifest_file = self.root / 'manifest.json'
        manifest_file.write_bytes(data)
        result = module.download_release('v6.12.0-release', self.output, 'all',
            manifest_file=manifest_file, manifest_sha256=hashlib.sha256(data).hexdigest(),
            expected_builder=self.manifest['images']['builder'], expected_run=self.manifest['images']['run'],
            copy_url=self.copy_url)
        self.assertEqual(result['images'], self.manifest['images'])

    def test_rejects_platform_pair_drift_before_downloading(self):
        data = json.dumps(self.manifest).encode()
        path = self.root / 'manifest.json'
        path.write_bytes(data)
        for expected_builder, expected_run in (
                (self.manifest['images']['builder'], None),
                (None, self.manifest['images']['run']),
                (self.manifest['images']['builder'].replace(':v1@', ':v2@'), self.manifest['images']['run']),
                (self.manifest['images']['builder'], self.manifest['images']['run'].replace('a' * 64, 'b' * 64))):
            with self.subTest(builder=expected_builder, run=expected_run), self.assertRaises(ValueError):
                module.download_release('v6.12.0-release', self.output, 'all',
                    manifest_file=path, manifest_sha256=hashlib.sha256(data).hexdigest(),
                    expected_builder=expected_builder, expected_run=expected_run, copy_url=self.copy_url)
        self.assertEqual(self.requests, [])

    def test_rejects_architecture_independent_sdk_and_drifted_child_tag(self):
        for change in ('sdk', 'child'):
            with self.subTest(change=change):
                manifest = copy.deepcopy(self.manifest)
                if change == 'sdk':
                    manifest['packages'][1]['architecture'] = 'all'
                else:
                    manifest['images_by_arch'] = {'amd64': dict(manifest['images'])}
                    manifest['images_by_arch']['amd64']['builder'] = manifest['images']['builder'].replace(':v1@', ':latest@')
                with self.assertRaises(ValueError):
                    self.invoke(manifest)
        self.assertEqual(self.requests, [])

    def test_snapshot_identity_is_optional_and_preserves_valid_value(self):
        for snapshot in ('', '0123456789abcdef'):
            with self.subTest(snapshot=snapshot):
                manifest = copy.deepcopy(self.manifest)
                manifest['snapshot'] = snapshot
                selected = module.validate_manifest(manifest, 'v6.12.0-release', 'all')
                self.assertEqual(len(selected), 3)
                self.assertEqual(manifest['snapshot'], snapshot)
        self.assertEqual(len(module.validate_manifest(self.manifest, 'v6.12.0-release', 'all')), 3)

    def test_rejects_malformed_snapshot_before_downloading(self):
        for snapshot in ('unfixed', '0123456789abcde', '0123456789abcdeff', '0123456789ABCDEF', 123, [], {}, None):
            with self.subTest(snapshot=snapshot):
                manifest = copy.deepcopy(self.manifest)
                manifest['snapshot'] = snapshot
                with self.assertRaisesRegex(ValueError, 'snapshot'):
                    self.invoke(manifest)
        self.assertEqual(self.requests, [])

    def test_fixed_packages_require_gzip_archives(self):
        for index in (0, 1):
            with self.subTest(kind=self.manifest['packages'][index]['kind']):
                manifest = copy.deepcopy(self.manifest)
                manifest['packages'][index]['name'] = manifest['packages'][index]['name'].removesuffix('.tar.gz') + '.tar.zst'
                with self.assertRaisesRegex(ValueError, 'tar.gz'):
                    module.validate_manifest(manifest, 'v6.12.0-release', 'all')

    def test_corrupt_package_never_becomes_installed_manifest(self):
        def corrupt(url, destination):
            destination.write_bytes(b'corrupt')
        with self.assertRaisesRegex(ValueError, 'SHA256 mismatch'):
            self.invoke(copier=corrupt)
        self.assertFalse((self.output / 'cnb-release.json').exists())
        self.assertFalse(list(self.output.glob('*.tar.gz')))

    def test_rejects_manifest_digest_mismatch_before_downloading(self):
        with self.assertRaisesRegex(ValueError, 'manifest SHA256 mismatch'):
            self.invoke(expected='b' * 64)
        self.assertEqual(self.requests, [])

    def test_rejects_missing_arch_and_duplicate_or_traversal_packages(self):
        for change in ('missing', 'duplicate', 'traversal'):
            with self.subTest(change=change):
                manifest = copy.deepcopy(self.manifest)
                if change == 'missing':
                    manifest['packages'].pop()
                elif change == 'duplicate':
                    manifest['packages'].append(dict(manifest['packages'][0]))
                else:
                    manifest['packages'][0]['name'] = '../escaped.tar.gz'
                with self.assertRaises(ValueError):
                    self.invoke(manifest)
        self.assertEqual(self.requests, [])

    def test_rejects_unpinned_images_http_urls_and_wrong_release(self):
        for field in ('image', 'url', 'release'):
            with self.subTest(field=field):
                manifest = copy.deepcopy(self.manifest)
                if field == 'image':
                    manifest['images']['builder'] = 'registry.example.invalid/builder:latest'
                elif field == 'url':
                    manifest['packages'][0]['url'] = 'http://packages.example.invalid/archive.tar.gz'
                else:
                    manifest['release'] = 'v6.11.0-release'
                with self.assertRaises(ValueError):
                    self.invoke(manifest)
        self.assertEqual(self.requests, [])

    def test_rejects_dependency_archive_traversal_even_with_correct_digest(self):
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode='w:gz') as tar:
            member = tarfile.TarInfo('../escape')
            member.size = 1
            tar.addfile(member, io.BytesIO(b'x'))
        self.payload = buf.getvalue()
        for item in self.manifest['packages']:
            item['sha256'] = hashlib.sha256(self.payload).hexdigest()
        with self.assertRaisesRegex(ValueError, 'unsafe archive'):
            self.invoke()
        self.assertFalse((self.output / 'cnb-release.json').exists())

    def test_rejects_different_release_in_existing_directory(self):
        self.output.mkdir()
        (self.output / 'cnb-release.json').write_text(json.dumps({'release': 'v6.11.0-release'}))
        with self.assertRaisesRegex(ValueError, 'different release'):
            self.invoke()


class CNBNetworkTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec.loader.exec_module(module)

    def test_rejects_private_https_urls_and_dns_answers(self):
        from unittest import mock
        for url in ('https://127.0.0.1/archive', 'https://10.0.0.1/archive',
                    'https://169.254.169.254/archive', 'https://[::1]/archive'):
            with self.subTest(url=url), self.assertRaises(ValueError):
                module.checked_url(url)
        connection = module.PublicHTTPSConnection('packages.example.invalid')
        with mock.patch.object(module.socket, 'getaddrinfo', return_value=[
                (2, 1, 6, '', ('127.0.0.1', 443))]), self.assertRaises(ValueError):
            connection.connect()

    def test_availability_binds_publisher_checksum_and_frozen_pair(self):
        fixture = DownloadReleaseTests()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        for package in fixture.manifest['packages']:
            package['size'] = len(fixture.payload)
        raw = json.dumps(fixture.manifest).encode()
        expected = hashlib.sha256(raw).hexdigest()
        kwargs = dict(manifest_sha256=expected, expected_builder=fixture.manifest['images']['builder'],
                      expected_run=fixture.manifest['images']['run'])
        with mock.patch.object(module, 'read_https', return_value=raw) as read:
            module.check_release_availability('v6.12.0-release', head=lambda *_: None, **kwargs)
        self.assertEqual(read.call_count, 1, 'independent checksum must not be replaced by a downloaded sidecar')
        for field in ('manifest_sha256', 'expected_builder', 'expected_run'):
            bad = dict(kwargs)
            bad[field] = 'b' * 64 if field == 'manifest_sha256' else kwargs[field].replace(':v1@', ':v2@')
            with mock.patch.object(module, 'read_https', return_value=raw), self.assertRaises(ValueError):
                module.check_release_availability('v6.12.0-release', head=lambda *_: self.fail('HEAD before binding validation'), **bad)

    def test_expected_pair_requires_independent_checksum_before_network(self):
        with mock.patch.object(module, 'read_https', side_effect=AssertionError('network before input validation')):
            for kwargs in ({'expected_builder': 'builder'}, {'expected_run': 'run'},
                           {'expected_builder': 'builder', 'expected_run': 'run'}):
                with self.subTest(kwargs=kwargs), self.assertRaises(ValueError):
                    module.check_release_availability('v6.12.0-release', **kwargs)

    def test_python_descriptor_limit_matches_go_eight_mib(self):
        fixture = DownloadReleaseTests()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        for package in fixture.manifest['packages']:
            package['size'] = len(fixture.payload)
        raw = json.dumps(fixture.manifest).encode()
        body = raw + b' ' * (8 * 1024 * 1024 - len(raw))
        def metadata(url, limit):
            if len(body) > limit:
                raise ValueError('release metadata exceeds size limit')
            return body
        with mock.patch.object(module, 'read_https', side_effect=metadata):
            module.check_release_availability('v6.12.0-release', manifest_sha256=hashlib.sha256(body).hexdigest(), head=lambda *_: None)

    def test_availability_checks_exact_manifest_and_all_package_sizes(self):
        from unittest import mock
        fixture = DownloadReleaseTests()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        for package in fixture.manifest['packages']:
            package['size'] = len(fixture.payload)
        raw = json.dumps(fixture.manifest).encode()
        checksum = hashlib.sha256(raw).hexdigest().encode()
        checked = []
        def metadata(url, limit):
            return checksum if url.endswith('.sha256') else raw
        def head(url, size):
            checked.append((url, size))
        with mock.patch.object(module, 'read_https', side_effect=metadata):
            module.check_release_availability('v6.12.0-release', head=head)
        self.assertEqual(len(checked), 3)
        with mock.patch.object(module, 'read_https', side_effect=metadata):
            with self.assertRaisesRegex(ValueError, 'unavailable'):
                module.check_release_availability('v6.12.0-release', head=lambda *_: (_ for _ in ()).throw(ValueError('unavailable')))


class PrepareContractTests(unittest.TestCase):
    def test_shell_wrapper_forwards_exact_frozen_trio_and_rejects_partial(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            fake_python = root / 'python3'
            fake_python.write_text('#!/bin/sh\nprintf "%s\\n" "$@" > "$CAPTURE_ARGS"\n')
            fake_python.chmod(0o755)
            capture = root / 'args'
            env = dict(os.environ, PATH=str(root) + os.pathsep + os.environ['PATH'], CAPTURE_ARGS=str(capture),
                       VERSION='v6.12.0-release', CNB_MANIFEST_SHA256='a' * 64,
                       CNB_EXPECTED_BUILDER='registry.example.invalid/cnb/ubuntu-noble-builder:0.0.119@sha256:' + 'b' * 64,
                       CNB_EXPECTED_RUN='registry.example.invalid/cnb/ubuntu-noble-run:0.0.85@sha256:' + 'c' * 64)
            script = Path(__file__).parents[1] / 'package-scripts/prepare-cnb-release.sh'
            subprocess.run(['bash', str(script)], env=env, check=True, capture_output=True)
            args = capture.read_text().splitlines()
            for flag, value in (('--manifest-sha256', env['CNB_MANIFEST_SHA256']),
                                ('--expected-builder', env['CNB_EXPECTED_BUILDER']), ('--expected-run', env['CNB_EXPECTED_RUN'])):
                self.assertEqual(args[args.index(flag) + 1], value)
            capture.unlink()
            del env['CNB_EXPECTED_RUN']
            result = subprocess.run(['bash', str(script)], env=env, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(capture.exists(), 'partial publisher inputs reached the downloader')


class DirectFormalOCITests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        spec.loader.exec_module(module)

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.output = self.root / 'offline-packages'
        self.snapshot = '6d76cd1fd77dcac7'
        self.mirror = 'https://buildpack.rainbond.com/cnb/releases/' + self.snapshot + '/dependencies'

        # Build realistic deterministic OCI layouts for builder, run, and buildkit.
        self.oci_layouts = {}
        self.images = {}
        for role, tag in (
            ('builder', 'registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-builder:0.0.238'),
            ('run', 'registry.cn-hangzhou.aliyuncs.com/goodrain/ubuntu-noble-run:0.0.85'),
            ('buildkit', 'registry.cn-hangzhou.aliyuncs.com/goodrain/buildkit:v0.25.1'),
        ):
            blobs = {}
            def put_blob(data, media_type):
                raw = data if isinstance(data, bytes) else json.dumps(data, sort_keys=True, separators=(',', ':')).encode()
                h = hashlib.sha256(raw).hexdigest()
                blobs[h] = raw
                return {'mediaType': media_type, 'digest': 'sha256:' + h, 'size': len(raw)}

            children = []
            for arch in ('amd64', 'arm64'):
                cfg = put_blob({'os': 'linux', 'architecture': arch, 'config': {'Labels': {}}}, 'application/vnd.oci.image.config.v1+json')
                layer = put_blob(('layer-' + role + '-' + arch).encode(), 'application/vnd.oci.image.layer.v1.tar+gzip')
                child = put_blob({'schemaVersion': 2, 'mediaType': 'application/vnd.oci.image.manifest.v1+json', 'config': cfg, 'layers': [layer]},
                                 'application/vnd.oci.image.manifest.v1+json')
                child['platform'] = {'os': 'linux', 'architecture': arch}
                children.append(child)
            root_desc = put_blob({'schemaVersion': 2, 'mediaType': 'application/vnd.oci.image.index.v1+json', 'manifests': children},
                                 'application/vnd.oci.image.index.v1+json')
            ref = tag + '@' + root_desc['digest']
            self.images[role] = ref
            self.oci_layouts[ref] = (root_desc, blobs)

        # Shared-noble aliases: php_builder == builder, php_run == run.
        self.images['php_builder'] = self.images['builder']
        self.images['php_run'] = self.images['run']

        # Build a valid dependency tar.gz payload for amd64 and arm64.
        self.dep_payload = self._make_dep_tar()
        self.dep_sha = hashlib.sha256(self.dep_payload).hexdigest()

    def _make_dep_tar(self):
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode='w:gz') as tar:
            member = tarfile.TarInfo('dist/runtime.tgz')
            member.size = 7
            tar.addfile(member, io.BytesIO(b'runtime'))
        return buf.getvalue()

    def _fake_pull_oci(self, pulled_refs):
        def pull(ref, layout_dir):
            pulled_refs.append(ref)
            root_desc, blobs = self.oci_layouts[ref]
            blobs_dir = Path(layout_dir) / 'blobs' / 'sha256'
            blobs_dir.mkdir(parents=True, exist_ok=True)
            for h, raw in blobs.items():
                (blobs_dir / h).write_bytes(raw)
            (Path(layout_dir) / 'oci-layout').write_bytes(b'{"imageLayoutVersion":"1.0.0"}')
            (Path(layout_dir) / 'index.json').write_bytes(json.dumps({'schemaVersion': 2, 'manifests': [root_desc]}).encode())
        return pull

    def test_online_manifest_with_deps_packages_and_no_images_all_availability_and_download(self):
        manifest = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'dependency_mirror': self.mirror,
            'images': dict(self.images),
            'packages': [
                {
                    'name': 'cnb-packages-%s.tar.gz' % arch,
                    'kind': 'dependencies',
                    'architecture': arch,
                    'url': 'https://buildpack.rainbond.com/cnb/releases/%s/packages/%s/cnb-packages-%s.tar.gz' % (self.snapshot, self.dep_sha, arch),
                    'sha256': self.dep_sha,
                    'size': len(self.dep_payload),
                }
                for arch in ('amd64', 'arm64')
            ],
        }
        raw = json.dumps(manifest).encode()
        raw_sha = hashlib.sha256(raw).hexdigest()

        checked_images = []
        checked_heads = []
        module.check_release_availability(
            'v6.13.0-release', 'all',
            manifest_sha256=raw_sha,
            expected_builder=self.images['builder'],
            expected_run=self.images['run'],
            head=lambda url, size: checked_heads.append((url, size)),
            check_image=lambda ref: checked_images.append(ref),
            read_url=lambda url, limit: raw,
        )
        # Under shared-noble (php_builder==builder, php_run==run), only 3 unique images checked!
        self.assertEqual(checked_images, [self.images['builder'], self.images['run'], self.images['buildkit']])
        self.assertEqual(len(checked_heads), 2)

        # Download & pack into offline-packages.
        manifest_path = self.root / 'online-manifest.json'
        manifest_path.write_bytes(raw)
        pulled_refs = []
        copied_urls = []
        def copy_url(url, dest):
            copied_urls.append(url)
            dest.write_bytes(self.dep_payload)

        module.download_release(
            'v6.13.0-release', self.output, 'all',
            manifest_file=manifest_path,
            manifest_sha256=raw_sha,
            expected_builder=self.images['builder'],
            expected_run=self.images['run'],
            copy_url=copy_url,
            pull_oci=self._fake_pull_oci(pulled_refs),
        )
        self.assertEqual(pulled_refs, [self.images['builder'], self.images['run'], self.images['buildkit']])
        self.assertEqual(len(copied_urls), 2)
        self.assertEqual((self.output / 'cnb-release.json').read_bytes(), raw)
        self.assertTrue((self.output / 'cnb-images-all.tar.gz').is_file())
        self.assertTrue((self.output / 'cnb-images-all.tar.gz.sha256').is_file())

        # Inspect packed OCI archive format expected by roi/internal/sourcebuild/cnb_image_archive.go.
        with tarfile.open(self.output / 'cnb-images-all.tar.gz', 'r:gz') as tar:
            names = set(tar.getnames())
            self.assertIn('oci-layout', names)
            self.assertIn('index.json', names)
            index = json.loads(tar.extractfile('index.json').read())
            self.assertEqual(len(index['manifests']), 3)
            got_pairs = {
                (m['annotations']['io.containerd.image.name'], m['digest'])
                for m in index['manifests']
            }
            want_pairs = {tuple(self.images[r].split('@', 1)) for r in ('builder', 'run', 'buildkit')}
            self.assertEqual(got_pairs, want_pairs)

        # Second run reuses verified cached cnb-images-all.tar.gz without re-pulling.
        module.download_release(
            'v6.13.0-release', self.output, 'all',
            manifest_file=manifest_path,
            manifest_sha256=raw_sha,
            copy_url=copy_url,
            pull_oci=self._fake_pull_oci(pulled_refs),
        )
        self.assertEqual(len(pulled_refs), 3)

    def test_online_manifest_with_sdk_binding_json_availability_and_download(self):
        sdk_manifest = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'images': dict(self.images),
            'packages': [
                {
                    'name': 'cnb-packages-%s.tar.gz' % arch,
                    'kind': 'dependencies',
                    'architecture': arch,
                    'url': 'https://buildpack.rainbond.com/cnb/releases/%s/packages/%s/cnb-packages-%s.tar.gz' % (self.snapshot, self.dep_sha, arch),
                    'sha256': self.dep_sha,
                    'size': len(self.dep_payload),
                }
                for arch in ('amd64', 'arm64')
            ],
        }
        sdk_manifest_raw = json.dumps(sdk_manifest, sort_keys=True).encode()
        sdk_manifest_sha = hashlib.sha256(sdk_manifest_raw).hexdigest()
        sdk_manifest_url = 'https://buildpack.rainbond.com/cnb/releases/%s/manifests/%s/cnb-release.json' % (self.snapshot, sdk_manifest_sha)

        builder_digest = self.images['builder'].split('@', 1)[1]
        sdk_doc = {
            'schema_version': 1,
            'kind': 'rainbond-cnb-snapshot-sdk-binding',
            'snapshot': self.snapshot,
            'builder': {'digest': builder_digest, 'roles': ['builder', 'php_builder'], 'architectures': ['amd64', 'arm64']},
            'manifestRef': {'url': sdk_manifest_url, 'sha256': sdk_manifest_sha, 'size': len(sdk_manifest_raw)},
        }
        sdk_raw = json.dumps(sdk_doc, sort_keys=True).encode()
        sdk_sha = hashlib.sha256(sdk_raw).hexdigest()
        sdk_url = 'https://buildpack.rainbond.com/cnb/images/sha256/%s/sdk.json' % builder_digest[7:]

        manifest = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'dependency_mirror': self.mirror,
            'images': dict(self.images),
            'packages': [],
            'sdk_binding': {
                'index_url': sdk_url,
                'index_sha256': sdk_sha,
                'manifest_url': sdk_manifest_url,
                'manifest_sha256': sdk_manifest_sha,
                'manifest_size': len(sdk_manifest_raw),
            },
        }
        raw = json.dumps(manifest).encode()
        raw_sha = hashlib.sha256(raw).hexdigest()

        url_map = {
            'https://github.com/goodrain/rainbond/releases/download/v6.13.0-release/cnb-release.json': raw,
            sdk_url: sdk_raw,
            sdk_manifest_url: sdk_manifest_raw,
        }
        checked_images, checked_heads = [], []
        module.check_release_availability(
            'v6.13.0-release', 'all',
            manifest_sha256=raw_sha,
            head=lambda url, size: checked_heads.append((url, size)),
            check_image=lambda ref: checked_images.append(ref),
            read_url=lambda url, limit: url_map[url],
        )
        self.assertEqual(len(checked_images), 3)
        self.assertEqual(len(checked_heads), 2)

        # Tampered sdk.json must fail availability check!
        tampered_map = dict(url_map)
        tampered_map[sdk_url] = b'{"tampered":true}'
        with self.assertRaisesRegex(ValueError, 'sdk.json SHA256 mismatch'):
            module.check_release_availability(
                'v6.13.0-release', 'all',
                manifest_sha256=raw_sha,
                head=lambda *_: None,
                check_image=lambda *_: None,
                read_url=lambda url, limit: tampered_map[url],
            )

        # Download mode resolves sdk.json and saves packages + sidecars.
        manifest_path = self.root / 'sdk-binding-manifest.json'
        manifest_path.write_bytes(raw)
        pulled_refs = []
        module.download_release(
            'v6.13.0-release', self.output, 'all',
            manifest_file=manifest_path,
            manifest_sha256=raw_sha,
            copy_url=lambda url, dest: dest.write_bytes(self.dep_payload),
            pull_oci=self._fake_pull_oci(pulled_refs),
            read_url=lambda url, limit: url_map[url],
        )
        self.assertEqual(len(pulled_refs), 3)
        self.assertTrue((self.output / 'cnb-packages-amd64.tar.gz').is_file())
        self.assertTrue((self.output / 'cnb-packages-amd64.tar.gz.sha256').is_file())
        self.assertTrue((self.output / 'cnb-packages-arm64.tar.gz').is_file())
        self.assertTrue((self.output / 'cnb-images-all.tar.gz').is_file())

    def test_online_manifest_with_dependency_mirror_and_artifacts_packs_dep_archives(self):
        art_bytes = b'verified-sdk-tarball-bytes'
        art_sha = hashlib.sha256(art_bytes).hexdigest()
        manifest = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'dependency_mirror': self.mirror,
            'images': dict(self.images),
            'packages': [],
            'artifacts': [
                {'path': 'dist/runtime.tgz', 'sha256': art_sha, 'architectures': ['amd64', 'arm64']},
            ],
            'buildpacks': [
                {'arch': 'amd64', 'id': 'goodrain/node', 'version': '1.0.0'},
                {'arch': 'arm64', 'id': 'goodrain/node', 'version': '1.0.0'},
            ],
        }
        raw = json.dumps(manifest).encode()
        raw_sha = hashlib.sha256(raw).hexdigest()

        checked_heads = []
        module.check_release_availability(
            'v6.13.0-release', 'all',
            manifest_sha256=raw_sha,
            head=lambda url, size: checked_heads.append((url, size)),
            check_image=lambda ref: None,
            read_url=lambda url, limit: raw,
        )
        self.assertEqual(checked_heads, [(self.mirror + '/dist/runtime.tgz', None)])

        manifest_path = self.root / 'artifacts-manifest.json'
        manifest_path.write_bytes(raw)
        pulled_refs = []
        module.download_release(
            'v6.13.0-release', self.output, 'all',
            manifest_file=manifest_path,
            manifest_sha256=raw_sha,
            copy_url=lambda url, dest: dest.write_bytes(art_bytes),
            pull_oci=self._fake_pull_oci(pulled_refs),
        )
        for arch in ('amd64', 'arm64'):
            dep_archive = self.output / ('cnb-packages-%s.tar.gz' % arch)
            self.assertTrue(dep_archive.is_file())
            self.assertTrue((self.output / ('cnb-packages-%s.tar.gz.sha256' % arch)).is_file())
            with tarfile.open(dep_archive, 'r:gz') as tar:
                embedded = json.loads(tar.extractfile('manifest.json').read())
                self.assertEqual(embedded['artifacts'][0]['architectures'], [arch])
                self.assertEqual(tar.extractfile('dist/runtime.tgz').read(), art_bytes)

    def test_pulled_oci_digest_mismatch_prevents_committing_manifest(self):
        manifest = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'dependency_mirror': self.mirror,
            'images': dict(self.images),
            'packages': [
                {
                    'name': 'cnb-packages-amd64.tar.gz',
                    'kind': 'dependencies',
                    'architecture': 'amd64',
                    'url': 'https://buildpack.rainbond.com/cnb/releases/%s/packages/%s/cnb-packages-amd64.tar.gz' % (self.snapshot, self.dep_sha),
                    'sha256': self.dep_sha,
                    'size': len(self.dep_payload),
                },
            ],
        }
        raw = json.dumps(manifest).encode()
        raw_sha = hashlib.sha256(raw).hexdigest()
        manifest_path = self.root / 'bad-oci.json'
        manifest_path.write_bytes(raw)

        def bad_pull(ref, layout_dir):
            root_desc, blobs = self.oci_layouts[ref]
            blobs_dir = Path(layout_dir) / 'blobs' / 'sha256'
            blobs_dir.mkdir(parents=True, exist_ok=True)
            for h, data in blobs.items():
                (blobs_dir / h).write_bytes(data)
            (Path(layout_dir) / 'oci-layout').write_bytes(b'{"imageLayoutVersion":"1.0.0"}')
            tampered = dict(root_desc, digest='sha256:' + '0' * 64)
            (Path(layout_dir) / 'index.json').write_bytes(json.dumps({'schemaVersion': 2, 'manifests': [tampered]}).encode())

        with self.assertRaisesRegex(ValueError, 'pulled OCI digest mismatch'):
            module.download_release(
                'v6.13.0-release', self.output, 'amd64',
                manifest_file=manifest_path,
                manifest_sha256=raw_sha,
                copy_url=lambda url, dest: dest.write_bytes(self.dep_payload),
                pull_oci=bad_pull,
            )
        self.assertFalse((self.output / 'cnb-release.json').exists())

    def test_https_oci_digest_check_handles_bearer_challenge_and_rejects_mismatch(self):
        ref = self.images['builder']
        expected_digest = ref.split('@', 1)[1]

        class FakeResp:
            def __init__(self, headers, body=b''):
                self.headers = headers
                self._body = body
            def read(self, _n=-1):
                return self._body
            def __enter__(self):
                return self
            def __exit__(self, *args):
                return False

        calls = []
        def fake_open(req, timeout=120):
            calls.append((req.get_method(), req.full_url, req.get_header('Authorization')))
            if len(calls) == 1:
                raise module.urllib.error.HTTPError(
                    req.full_url, 401, 'Unauthorized',
                    {'WWW-Authenticate': 'Bearer realm="https://auth.example.invalid/token",service="registry.cn-hangzhou.aliyuncs.com",scope="repository:goodrain/ubuntu-noble-builder:pull"'},
                    None,
                )
            if 'auth.example.invalid' in req.full_url:
                return FakeResp({}, json.dumps({'token': 'tok-123'}).encode())
            return FakeResp({'Docker-Content-Digest': expected_digest})

        fake_opener = mock.Mock()
        fake_opener.open.side_effect = fake_open
        with mock.patch.object(module, 'build_opener', return_value=fake_opener):
            got = module._check_oci_digest_https(ref)
        self.assertEqual(got, expected_digest)
        self.assertEqual(calls[2][2], 'Bearer tok-123')

    def test_pinned_availability_falls_back_to_sdk_index_when_github_unavailable(self):
        art_bytes = b'verified-sdk-tarball-bytes'
        art_sha = hashlib.sha256(art_bytes).hexdigest()
        manifest = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'dependency_mirror': self.mirror,
            'images': dict(self.images),
            'image_children': {
                'builder': {'amd64': 'sha256:' + '1' * 64, 'arm64': 'sha256:' + '2' * 64},
                'run': {'amd64': 'sha256:' + '3' * 64, 'arm64': 'sha256:' + '4' * 64},
            },
            'buildkit': {'image': self.images['buildkit'], 'version': '0.25.1'},
            'packages': [],
            'artifacts': [
                {'path': 'dist/runtime.tgz', 'sha256': art_sha, 'architectures': ['amd64', 'arm64']},
            ],
        }
        raw = json.dumps(manifest, sort_keys=True).encode()
        raw_sha = hashlib.sha256(raw).hexdigest()
        builder_digest = self.images['builder'].split('@', 1)[1]
        sdk_url = module.CNB_SDK_INDEX_BASE + '/' + builder_digest[7:] + '/sdk.json'
        manifest_url = 'https://buildpack.rainbond.com/cnb/releases/%s/manifests/%s/cnb-release.json' % (self.snapshot, raw_sha)
        sdk_doc = {
            'schema_version': 1,
            'kind': module.SDK_BINDING_KIND,
            'snapshot': self.snapshot,
            'builder': {'digest': builder_digest, 'roles': ['builder', 'php_builder'], 'architectures': ['amd64', 'arm64']},
            'manifestRef': {'url': manifest_url, 'sha256': raw_sha, 'size': len(raw)},
        }
        sdk_raw = json.dumps(sdk_doc, sort_keys=True).encode()

        def read_with_github_404(url, limit):
            if url.startswith('https://github.com/'):
                raise module.urllib.error.HTTPError(url, 404, 'Not Found', {}, None)
            if url == sdk_url:
                return sdk_raw
            if url == manifest_url:
                return raw
            raise AssertionError('unexpected URL: ' + url)

        checked_images, checked_heads = [], []
        got = module.check_release_availability(
            'v6.13.0-release', 'all',
            manifest_sha256=raw_sha,
            expected_builder=self.images['builder'],
            expected_run=self.images['run'],
            head=lambda url, size: checked_heads.append((url, size)),
            check_image=lambda ref: checked_images.append(ref),
            read_url=read_with_github_404,
        )
        self.assertEqual(got['release'], 'v6.13.0-release')
        self.assertEqual(len(checked_images), 3)
        self.assertEqual(checked_heads, [(self.mirror + '/dist/runtime.tgz', None)])

        # Unpinned availability must NOT fall back when GitHub fails.
        with self.assertRaises(module.urllib.error.HTTPError):
            module.check_release_availability(
                'v6.13.0-release', 'all',
                head=lambda *_: None,
                check_image=lambda *_: None,
                read_url=read_with_github_404,
            )

        # Tampered manifestRef SHA256 in sdk.json must fail closed.
        bad_sdk = copy.deepcopy(sdk_doc)
        bad_sdk['manifestRef']['sha256'] = '0' * 64
        bad_sdk_raw = json.dumps(bad_sdk).encode()
        def read_bad_sdk(url, limit):
            if url.startswith('https://github.com/'):
                raise OSError('connection reset')
            if url == sdk_url:
                return bad_sdk_raw
            return raw
        with self.assertRaisesRegex(ValueError, 'manifestRef SHA256'):
            module.check_release_availability(
                'v6.13.0-release', 'all',
                manifest_sha256=raw_sha,
                expected_builder=self.images['builder'],
                expected_run=self.images['run'],
                head=lambda *_: None,
                check_image=lambda *_: None,
                read_url=read_bad_sdk,
            )

    def test_validates_image_children_and_buildkit_metadata(self):
        art_sha = hashlib.sha256(b'x').hexdigest()
        base = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'dependency_mirror': self.mirror,
            'images': dict(self.images),
            'packages': [],
            'artifacts': [{'path': 'dist/runtime.tgz', 'sha256': art_sha, 'architectures': ['amd64', 'arm64']}],
        }
        # Invalid image_children role, arch, digest, and drifted buildkit.image must fail.
        cases = [
            ('bad-role', {'image_children': {'unknown': {'amd64': 'sha256:' + '1' * 64}}}),
            ('bad-arch', {'image_children': {'builder': {'ppc64le': 'sha256:' + '1' * 64}}}),
            ('bad-digest', {'image_children': {'builder': {'amd64': 'not-a-digest'}}}),
            ('drifted-buildkit', {'buildkit': {'image': 'registry.cn-hangzhou.aliyuncs.com/goodrain/buildkit:v0.99.0@sha256:' + '9' * 64}}),
        ]
        for label, extra in cases:
            with self.subTest(case=label):
                bad = copy.deepcopy(base)
                bad.update(extra)
                with self.assertRaises(ValueError):
                    module.validate_manifest(bad, 'v6.13.0-release', 'all')

    def test_artifact_cache_deduplicates_shared_arch_downloads(self):
        art_bytes = b'shared-sdk-bytes'
        art_sha = hashlib.sha256(art_bytes).hexdigest()
        manifest = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'dependency_mirror': self.mirror,
            'images': dict(self.images),
            'packages': [],
            'artifacts': [
                {'path': '@yarnpkg/cli-dist/-/cli-dist-4.18.1.tgz', 'sha256': art_sha, 'architectures': ['amd64', 'arm64']},
            ],
            'buildpacks': [
                {'arch': 'amd64', 'id': 'goodrain/node', 'version': '1.0.0'},
                {'arch': 'arm64', 'id': 'goodrain/node', 'version': '1.0.0'},
            ],
        }
        raw = json.dumps(manifest).encode()
        raw_sha = hashlib.sha256(raw).hexdigest()
        manifest_path = self.root / 'shared-art.json'
        manifest_path.write_bytes(raw)
        downloads = []
        def copy_url(url, dest):
            downloads.append(url)
            dest.write_bytes(art_bytes)
        pulled_refs = []
        module.download_release(
            'v6.13.0-release', self.output, 'all',
            manifest_file=manifest_path,
            manifest_sha256=raw_sha,
            copy_url=copy_url,
            pull_oci=self._fake_pull_oci(pulled_refs),
        )
        self.assertEqual(len(downloads), 1, 'shared amd64+arm64 artifact should only be downloaded once')
        for arch in ('amd64', 'arm64'):
            with tarfile.open(self.output / ('cnb-packages-%s.tar.gz' % arch), 'r:gz') as tar:
                self.assertEqual(tar.extractfile('@yarnpkg/cli-dist/-/cli-dist-4.18.1.tgz').read(), art_bytes)

    def test_patch_release_reuses_earlier_minor_cnb_manifest(self):
        art_bytes = b'python-3.14.11-bytes'
        art_sha = hashlib.sha256(art_bytes).hexdigest()
        manifest = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'dependency_mirror': self.mirror,
            'images': dict(self.images),
            'packages': [],
            'artifacts': [
                {'path': 'ftp/python/3.14.11/Python-3.14.11.tgz', 'sha256': art_sha, 'architectures': ['amd64', 'arm64']},
            ],
        }
        # Patch release v6.13.1-release accepts frozen v6.13.0-release CNB manifest.
        module.validate_manifest(manifest, 'v6.13.1-release', 'amd64')
        # Future patch manifest for older release must be rejected.
        future = copy.deepcopy(manifest)
        future['release'] = 'v6.13.2-release'
        with self.assertRaisesRegex(ValueError, 'manifest release'):
            module.validate_manifest(future, 'v6.13.1-release', 'amd64')
        # Different minor series must be rejected.
        with self.assertRaisesRegex(ValueError, 'manifest release'):
            module.validate_manifest(manifest, 'v6.14.0-release', 'amd64')

    def test_deterministic_packing_and_skip_images(self):
        art_bytes = b'deterministic-sdk-bytes'
        art_sha = hashlib.sha256(art_bytes).hexdigest()
        manifest = {
            'schema_version': 1,
            'release': 'v6.13.0-release',
            'snapshot': self.snapshot,
            'dependency_mirror': self.mirror,
            'images': dict(self.images),
            'packages': [],
            'artifacts': [
                {'path': 'ftp/python/3.14.11/Python-3.14.11.tgz', 'sha256': art_sha, 'architectures': ['amd64', 'arm64']},
            ],
        }
        raw = json.dumps(manifest).encode()
        raw_sha = hashlib.sha256(raw).hexdigest()
        manifest_path = self.root / 'det.json'
        manifest_path.write_bytes(raw)

        out1 = self.root / 'out1'
        out2 = self.root / 'out2'
        out3 = self.root / 'out3'
        for out in (out1, out2):
            module.download_release(
                'v6.13.1-release', out, 'amd64',
                manifest_file=manifest_path, manifest_sha256=raw_sha,
                copy_url=lambda _u, d: d.write_bytes(art_bytes),
                pull_oci=self._fake_pull_oci([]),
            )
        self.assertEqual(module.file_sha256(out1 / 'cnb-images-all.tar.gz'), module.file_sha256(out2 / 'cnb-images-all.tar.gz'))
        self.assertEqual(module.file_sha256(out1 / 'cnb-packages-amd64.tar.gz'), module.file_sha256(out2 / 'cnb-packages-amd64.tar.gz'))

        pulled_skip = []
        module.download_release(
            'v6.13.1-release', out3, 'arm64',
            manifest_file=manifest_path, manifest_sha256=raw_sha,
            copy_url=lambda _u, d: d.write_bytes(art_bytes),
            pull_oci=self._fake_pull_oci(pulled_skip),
            include_images=False,
        )
        self.assertEqual(pulled_skip, [])
        self.assertFalse((out3 / 'cnb-images-all.tar.gz').exists())
        self.assertTrue((out3 / 'cnb-packages-arm64.tar.gz').is_file())
        self.assertTrue((out3 / 'cnb-release.json').is_file())

    def test_upload_cnb_release_script_uploads_versioned_artifacts(self):
        script = Path(__file__).parents[1] / 'package-scripts/upload-cnb-release.sh'
        for arch, expected_uploads in (
            ('amd64', ['cnb-packages-6.13.1-amd64.tar.gz', 'cnb-packages-6.13.1-amd64.tar.gz.sha256',
                       'cnb-images-6.13.1-all.tar.gz', 'cnb-images-6.13.1-all.tar.gz.sha256',
                       'cnb-release-6.13.1.json', 'cnb-release-6.13.1.json.sha256']),
            ('arm64', ['cnb-packages-6.13.1-arm64.tar.gz', 'cnb-packages-6.13.1-arm64.tar.gz.sha256']),
        ):
            with self.subTest(arch=arch):
                case_dir = self.root / ('upload-' + arch)
                bin_dir = case_dir / 'bin'
                store_dir = case_dir / 'tos'
                bin_dir.mkdir(parents=True)
                store_dir.mkdir(parents=True)
                fake_py = bin_dir / 'python3'
                fake_py.write_text('#!' + sys.executable + '\n' + '''import sys
from pathlib import Path
args = sys.argv[1:]
out = Path(args[args.index('--output-dir') + 1])
arch = args[args.index('--architecture') + 1]
skip_images = '--skip-images' in args
(out / ('cnb-packages-' + arch + '.tar.gz')).write_bytes(b'dep-' + arch.encode())
if not skip_images:
    (out / 'cnb-images-all.tar.gz').write_bytes(b'img-all')
(out / 'cnb-release.json').write_bytes(b'{"release":"v6.13.0-release"}')
''')
                fake_py.chmod(0o755)
                fake_tosutil = bin_dir / 'tosutil'
                fake_tosutil.write_text('#!' + sys.executable + '\n' + '''import os, shutil, sys
from pathlib import Path
store = Path(os.environ['FAKE_TOS_STORE'])
cmd = sys.argv[1]
if cmd == 'config':
    sys.exit(0)
if cmd == 'stat':
    name = sys.argv[2].rsplit('/', 1)[-1]
    sys.exit(0 if (store / name).exists() else 1)
if cmd == 'cp':
    src, dst = sys.argv[2], sys.argv[3]
    name = dst.rsplit('/', 1)[-1]
    shutil.copyfile(src, store / name)
    sys.exit(0)
sys.exit(2)
''')
                fake_tosutil.chmod(0o755)
                fake_curl = bin_dir / 'curl'
                fake_curl.write_text('#!' + sys.executable + '\n' + '''import os, sys
from pathlib import Path
store = Path(os.environ['FAKE_TOS_STORE'])
url = sys.argv[-1]
name = url.rsplit('/', 1)[-1]
target = store / name
if not target.exists():
    sys.exit(22)
sys.stdout.buffer.write(target.read_bytes())
''')
                fake_curl.chmod(0o755)
                env = dict(
                    os.environ,
                    PATH=str(bin_dir) + os.pathsep + os.environ['PATH'],
                    FAKE_TOS_STORE=str(store_dir),
                    TOSUTIL_BIN=str(fake_tosutil),
                    TOS_ACCESS_KEY='ak',
                    TOS_SECRET_KEY='sk',
                    VERSION='v6.13.1-release',
                    ARCH=arch,
                    CNB_OUTPUT_DIR=str(case_dir / 'work'),
                )
                result = subprocess.run(['bash', str(script)], env=env, capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
                actual_files = sorted(p.name for p in store_dir.iterdir())
                self.assertEqual(actual_files, sorted(expected_uploads))
                # Legacy unversioned files must never be touched.
                for legacy in ('cnb-images-amd64.tar.zst', 'cnb-packages-amd64.tar.zst'):
                    self.assertFalse((store_dir / legacy).exists())


if __name__ == '__main__':
    unittest.main()
