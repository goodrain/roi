import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


class OfflineWatcherTests(unittest.TestCase):
    def run_watcher(self, helper_fails=False):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            bindir = root / 'bin'
            bindir.mkdir()
            calls = root / 'helper-calls.json'
            helper = 'import json,os,sys\nfrom pathlib import Path\nPath(os.environ["HELPER_CALLS"]).write_text(json.dumps(sys.argv[1:]))\nsys.exit(' + str(1 if helper_fails else 0) + ')\n'
            fakecurl = '#!' + sys.executable + '\n' + '''import sys, json, os
args=sys.argv[1:]; url=args[-1]
if "releases/latest" in url: print(json.dumps({"tag_name":"v6.12.0-release"}))
elif "/commits/main" in url: print(json.dumps({"sha":"a"*40}))
elif "/contents/scripts/download-cnb-release.py?ref=" in url: print(os.environ["HELPER_SOURCE"])
elif "-sI" in args: print("HTTP/1.1 200 OK\\r\\nContent-Length: 42\\r\\n")
else: sys.exit(90)
'''
            for name, code in [('curl', fakecurl), ('date', '#!/bin/sh\necho 2026-12-02T00:00:00Z\n')]:
                path = bindir / name
                path.write_text(code)
                path.chmod(0o755)
            script = Path(__file__).parents[1] / 'package-scripts/offline-release-watch.sh'
            env = {**os.environ, 'PATH': str(bindir) + os.pathsep + os.environ['PATH'],
                   'ENV_FILE': str(root / 'absent.env'), 'STATE_DIR': str(root / 'state'),
                   'HELPER_SOURCE': helper, 'HELPER_CALLS': str(calls)}
            result = subprocess.run(['bash', str(script)], env=env, capture_output=True, text=True)
            return result, json.loads(calls.read_text()) if calls.exists() else None

    def test_existing_platform_packages_still_check_fixed_cnb_snapshot(self):
        result, arguments = self.run_watcher()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(arguments, ['--release', 'v6.12.0-release', '--architecture', 'all', '--check-availability'])

    def test_missing_cnb_snapshot_blocks_success_even_if_platform_packages_exist(self):
        result, arguments = self.run_watcher(helper_fails=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIsNotNone(arguments)
        self.assertIn('CNB', result.stderr)
