import copy
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest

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


if __name__ == '__main__':
    unittest.main()
