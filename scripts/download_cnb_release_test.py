import copy
import hashlib
import importlib.util
import io
import json
import os
import subprocess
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


if __name__ == '__main__':
    unittest.main()
