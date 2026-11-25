import contextlib
import io
import json
import os
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
import time
import unittest
from unittest import mock

from upload_release_binary import main, upload_binary


class ReleaseUploadTests(unittest.TestCase):
    def setUp(self):
        self.directory = TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.source = self.root / 'roi-arm64'
        self.source.write_bytes(b'fixture')
        self.state = self.root / 'calls.json'
        self.tosutil = self.root / 'tosutil'

    def fake_client(self, behavior):
        self.tosutil.write_text(
            '#!' + sys.executable + '\n'
            'import json,sys,time\n'
            'from pathlib import Path\n'
            'path = Path(' + repr(str(self.state)) + ')\n'
            'state = json.loads(path.read_text()) if path.exists() else {"calls": []}\n'
            'state["calls"].append(sys.argv[1:])\n'
            'path.write_text(json.dumps(state))\n'
            'attempt = len(state["calls"])\n'
            'behavior = ' + repr(behavior) + '\n'
            'if behavior == "stall" or (behavior == "stall_once" and attempt == 1): time.sleep(30)\n'
            'if behavior == "fail" or (behavior == "fail_once" and attempt == 1): sys.exit(7)\n')
        self.tosutil.chmod(0o755)

    def upload(self):
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            return upload_binary(str(self.source), 'tos://test-bucket/release', tosutil=str(self.tosutil),
                                 timeout_seconds=1, multipart_timeout_seconds=1, retry_delay=0)

    def calls(self):
        return json.loads(self.state.read_text())['calls']

    def test_healthy_transfer_preserves_default_mode_and_checksum_verification(self):
        self.fake_client('success')
        self.assertEqual(self.upload(), 0)
        self.assertEqual(len(self.calls()), 1)
        command = self.calls()[0]
        for argument in ('-threshold=104857600', '-vchecksum',
                         '-contentType=application/octet-stream'):
            self.assertIn(argument, command)
        self.assertNotIn('-ps=5242880', command)

    def test_stalled_process_is_killed_and_retried(self):
        self.fake_client('stall_once')
        started = time.monotonic()
        self.assertEqual(self.upload(), 0)
        self.assertEqual(len(self.calls()), 2)
        self.assertLess(time.monotonic() - started, 6)
        fallback = self.calls()[1]
        for argument in ('-threshold=10485760', '-ps=5242880', '-p=8', '-vchecksum'):
            self.assertIn(argument, fallback)

    def test_transient_nonzero_exit_is_retried(self):
        self.fake_client('fail_once')
        self.assertEqual(self.upload(), 0)
        self.assertEqual(len(self.calls()), 2)

    def test_repeated_failures_are_bounded_and_propagated(self):
        self.fake_client('fail')
        self.assertEqual(self.upload(), 7)
        self.assertEqual(len(self.calls()), 3)

    def test_repeated_stalls_are_bounded_and_fail_closed(self):
        self.fake_client('stall')
        started = time.monotonic()
        self.assertEqual(self.upload(), 124)
        self.assertEqual(len(self.calls()), 3)
        self.assertLess(time.monotonic() - started, 6)

    def test_cli_arguments_reach_the_verified_uploader(self):
        self.fake_client('success')
        previous = Path.cwd()
        try:
            os.chdir(self.root)
            with mock.patch.object(sys, 'argv', ['upload_release_binary.py', str(self.source), 'tos://test-bucket/release']), \
                    contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(main(), 0)
        finally:
            os.chdir(previous)
        self.assertEqual(self.calls()[0][:3], ['cp', str(self.source), 'tos://test-bucket/release'])


if __name__ == '__main__':
    unittest.main()
