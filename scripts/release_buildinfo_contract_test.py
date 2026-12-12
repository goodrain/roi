from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parents[1]


class ReleaseBuildinfoContractTests(unittest.TestCase):
    def test_makefile_linux_release_targets_enforce_static_trimpath_full_commit_and_package_dot(self):
        makefile = (ROOT / 'Makefile').read_text(encoding='utf-8')
        self.assertRegex(makefile, r'(?m)^GIT_COMMIT\s*[:?]?=\s*\$\(shell git rev-parse HEAD\b', msg='GIT_COMMIT must use full 40-char git rev-parse HEAD')
        self.assertNotIn('git rev-parse --short', makefile)
        self.assertIn(
            '-X github.com/rainbond/rainbond-offline-installer/pkg/version.RainbondVersion=$(RBD_VERSION)',
            makefile,
        )
        self.assertIn(
            '-X github.com/rainbond/rainbond-offline-installer/pkg/version.GitCommit=$(GIT_COMMIT)',
            makefile,
        )

        for arch in ('amd64', 'arm64'):
            expected_cmd = (
                f'CGO_ENABLED=0 GOOS=linux GOARCH={arch} $(GO) build '
                f'-trimpath -ldflags "$(LDFLAGS)" -o roi-{arch} .'
            )
            self.assertEqual(
                makefile.count(expected_cmd),
                2,
                f'expected {expected_cmd!r} in both build-{arch} and build-all-push',
            )
        self.assertNotRegex(makefile, r'build\b.*\bmain\.go\b')

    def test_release_workflow_checks_out_exact_sha_builds_clean_and_verifies_full_buildinfo(self):
        workflow = (ROOT / '.github/workflows/release-from-rainbond.yml').read_text(encoding='utf-8')
        self.assertRegex(
            workflow,
            r'-\s+name:\s+Checkout dispatched release commit\n'
            r'\s+uses:\s+actions/checkout@v4\n'
            r'\s+with:\n'
            r'\s+ref:\s+\$\{\{\s*github\.sha\s*\}\}',
        )

        make_check_idx = workflow.index('make check')
        build_idx = workflow.index('make build-amd64 build-arm64 RBD_VERSION="$TAG"')
        verify_idx = workflow.index('Verify embedded version and buildinfo')
        upload_idx = workflow.index('Upload to TOS')
        bump_idx = workflow.index('scripts/bump-rainbond-version.sh "$TAG"')

        self.assertLess(make_check_idx, build_idx)
        self.assertLess(build_idx, verify_idx)
        self.assertLess(verify_idx, upload_idx)
        self.assertLess(upload_idx, bump_idx)

        verify_section = workflow[verify_idx:upload_idx]
        for token in (
            'grep -F "$expected_sha" version.txt',
            'strings roi-arm64 | grep -F -- "$expected_sha" >/dev/null',
            r"\tpath\tgithub.com/rainbond/rainbond-offline-installer",
            r"\tbuild\t-trimpath=true",
            r"\tbuild\tCGO_ENABLED=0",
            r"\tbuild\tGOOS=linux",
            r"\tbuild\tGOARCH=",
            r"\tbuild\tvcs=git",
            r"\tbuild\tvcs.revision=",
            r"\tbuild\tvcs.modified=false",
            r"\tbuild\t-ldflags=",
            ".RainbondVersion=${TAG}",
            ".GitCommit=${expected_sha}",
        ):
            self.assertIn(token, verify_section, f'missing buildinfo assertion: {token}')
        self.assertNotIn('| grep -Fq', workflow, 'piping into grep -Fq under pipefail triggers SIGPIPE (exit 141)')

    def test_roi_package_workflow_checks_out_exact_sha(self):
        workflow = (ROOT / '.github/workflows/roi-package.yaml').read_text(encoding='utf-8')
        self.assertRegex(
            workflow,
            r'-\s+name:\s+Checkout packaging source\n'
            r'\s+uses:\s+actions/checkout@v4\n'
            r'\s+with:\n'
            r'\s+ref:\s+\$\{\{\s*github\.sha\s*\}\}',
        )


if __name__ == '__main__':
    unittest.main()
