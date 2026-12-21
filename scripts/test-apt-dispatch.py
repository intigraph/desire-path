"""Exercise the release workflow's apt notification without contacting GitHub."""

import json
import subprocess
import tempfile
import unittest
from pathlib import Path

import yaml

WORKFLOW = Path(__file__).resolve().parents[1] / ".github/workflows/release.yml"
JOB = yaml.safe_load(WORKFLOW.read_text())["jobs"]["notify-apt"]
STEP, = JOB["steps"]
LEAK_MARKER = "not-a-secret-marker"
REPO = "intigraph/desire-path"
TAG = "v1.2.3"


class AptDispatch(unittest.TestCase):
    def test_publication_gate(self):
        self.assertEqual(JOB["needs"], "goreleaser")
        self.assertEqual(JOB["if"], "always() && needs.goreleaser.result == 'success'")
        self.assertEqual(JOB["permissions"], {})
        self.assertEqual(STEP["env"], {
            "APT_DISPATCH_TOKEN": "${{ secrets.APT_DISPATCH_TOKEN }}",
            "RELEASE_TAG": "${{ needs.goreleaser.outputs.release_tag }}",
        })

    def test_dispatch(self):
        for token, code, transport, success in [
            ("", 204, 0, True),
            (LEAK_MARKER, 204, 0, True),
            (LEAK_MARKER, 204, 28, False),
            (LEAK_MARKER, 200, 0, False),
            (LEAK_MARKER, 302, 0, False),
            (LEAK_MARKER, 403, 0, False),
        ]:
            with self.subTest(code=code, transport=transport, configured=bool(token)), \
                    tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                curl = root / "curl"
                curl.write_text("""#!/bin/bash
printf '%s\\n' "$@" > args
cat > headers
printf '%s' "$CODE"
exit "$TRANSPORT"
""")
                curl.chmod(0o700)
                result = subprocess.run(
                    ["bash", "-c", STEP["run"]], cwd=root, text=True,
                    capture_output=True, timeout=5, env={
                        "PATH": f"{root}:/usr/bin:/bin",
                        "APT_DISPATCH_TOKEN": token, "GITHUB_REPOSITORY": REPO,
                        "RELEASE_TAG": TAG, "CODE": str(code), "TRANSPORT": str(transport),
                    },
                )
                self.assertNotIn(LEAK_MARKER, result.stdout + result.stderr)
                self.assertEqual(result.returncode == 0, success, result.stderr)
                if not token:
                    self.assertFalse((root / "args").exists())
                    self.assertIn("::warning::APT_DISPATCH_TOKEN", result.stdout)
                    self.assertIn("scheduled", result.stdout)
                    continue
                self.assertNotIn("::warning::", result.stdout + result.stderr)
                args = (root / "args").read_text().splitlines()
                self.assertNotIn(LEAK_MARKER, " ".join(args))
                self.assertEqual((root / "headers").read_text(), f"Authorization: Bearer {LEAK_MARKER}\n")
                self.assertEqual(args[args.index("--header") + 1], "@-")
                self.assertEqual(args[args.index("--request") + 1], "POST")
                self.assertEqual(args[-1], "https://api.github.com/repos/scbrown/apt/dispatches")
                self.assertEqual(json.loads(args[args.index("--data") + 1]), {
                    "event_type": "release-published",
                    "client_payload": {"repo": REPO, "tag": TAG},
                })


if __name__ == "__main__":
    unittest.main()
