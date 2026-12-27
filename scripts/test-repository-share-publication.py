#!/usr/bin/env python3
"""Packaging/readback refusal controls; synthetic data is not native acceptance.

# arming: ci; release asset publication contract invokes this script.
"""

import importlib.util
import json
from pathlib import Path
import re
import tempfile
import unittest
import sys
import os
import subprocess
from unittest.mock import patch

import yaml

# Release source must stay clean when modules load.
sys.dont_write_bytecode = True

ROOT = Path(__file__).resolve().parent


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


publisher = load("publisher_test", ROOT / "publish_repository_share.py")
verifier = load("verifier_test", ROOT / "verify-repository-share.py")


class Publication(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.stage = self.root / "stage"
        self.stage.mkdir()
        recipe = {"model": "model.onnx", "model_sha256": "a" * 64, "tokenizer_sha256": "b" * 64, "dimension": 384}
        (self.stage / "manifest.json").write_text(json.dumps({"embedding": recipe}))
        for name in ("export.nt", "manifest.ttl", "shapes.ttl", "queries.ttl"):
            (self.stage / name).write_text("# synthetic fixture only\n")
        self.archive = self.root / "desire-path-v1.2.3-repository.pendant.tar.gz"
        self.revision = "1" * 40

    def prepare(self):
        publisher.package(self.stage, self.archive)
        sha = publisher.digest(self.archive)
        self.archive.with_name(self.archive.name + ".sha256").write_text(sha + "  " + self.archive.name + "\n")
        self.proof = {
            "schema": "quipu.repository-share-producer/v1",
            "source_repository": "intigraph/desire-path",
            "source_revision": self.revision,
            "release_tag": "v1.2.3",
            "archive_sha256": sha,
            "destination": "outward",
            "quipu_sha256": "2" * 64,
            "quipu_server_sha256": "5" * 64,
            "bobbin_sha256": "3" * 64,
            "engine_source_revision": "4" * 40,
        }
        self.proof_path = self.archive.with_name(self.archive.name + ".provenance.json")
        self.proof_path.write_text(json.dumps(self.proof))

    def test_deterministic_archive_and_exact_readback(self):
        self.prepare()
        other = self.root / "second.tar.gz"
        publisher.package(self.stage, other)
        self.assertEqual(self.archive.read_bytes(), other.read_bytes())
        self.assertEqual(verifier.verify(self.root, "v1.2.3", self.revision)["source_revision"], self.revision)

    def test_required_members_and_recipe(self):
        (self.stage / "queries.ttl").unlink()
        with self.assertRaisesRegex(ValueError, "required nonempty"):
            publisher.check_share(self.stage)
        (self.stage / "queries.ttl").write_text("# query")
        (self.stage / "manifest.json").write_text("{}")
        with self.assertRaisesRegex(ValueError, "provider-byte"):
            publisher.check_share(self.stage)

    def test_text_line_span_and_private_members_refuse(self):
        for predicate in ("content", "startLine", "endLine"):
            (self.stage / "export.nt").write_text(
                "<https://example.org/s> <http://aegis.gastown.local/ontology/" + predicate + '> "body" .\n'
            )
            with self.subTest(predicate=predicate), self.assertRaisesRegex(ValueError, "duplicates source"):
                publisher.check_share(self.stage)
        (self.stage / "export.nt").write_text("# empty synthetic")
        (self.stage / "policy-token").write_text("not a real token")
        with self.assertRaisesRegex(ValueError, "unexpected"):
            publisher.check_share(self.stage)

    def test_foreign_repository_and_wrong_source_refuse(self):
        self.prepare()
        for field, value in [
            ("source_repository", "scbrown/desire-path"),
            ("source_repository", "intigraph/quipu"),
            ("source_revision", "f" * 40),
            ("release_tag", "v9.9.9"),
            ("archive_sha256", "f" * 64),
        ]:
            self.proof_path.write_text(json.dumps({**self.proof, field: value}))
            with self.subTest(field=field), self.assertRaisesRegex(ValueError, "provenance mismatch"):
                verifier.verify(self.root, "v1.2.3", self.revision)

    def test_checksum_refuses(self):
        self.prepare()
        self.archive.with_name(self.archive.name + ".sha256").write_text("wrong")
        with self.assertRaisesRegex(ValueError, "checksum"):
            verifier.verify(self.root, "v1.2.3", self.revision)

    def test_verifier_argument_refusal_leaves_checkout_clean(self):
        import shutil
        import subprocess

        source = self.root / "clean-source"
        source.mkdir()
        for name in ("verify-repository-share.py", "publish_repository_share.py", "release_forge.py"):
            shutil.copyfile(ROOT / name, source / name)
        # Isolated startup ignores inherited Python environment workarounds.
        result = subprocess.run(
            [sys.executable, "-I", str(source / "verify-repository-share.py")],
            capture_output=True, text=True, cwd=source,
        )
        self.assertEqual(result.returncode, 1)
        self.assertIn("usage:", result.stderr)
        self.assertEqual(list(source.rglob("*.pyc")), [])

    def test_hold_absent_and_dangling_symlink_before_any_build(self):
        hold = self.root / "hold"
        with patch.dict(publisher.os.environ, {"QUIPU_SHARE_HOLD_FILE": str(hold)}):
            self.assertFalse(publisher.held())
            hold.symlink_to(self.root / "missing-target")
            for kind in ("dangling symlink", "regular file"):
                with self.subTest(kind=kind), patch.object(publisher, "command", side_effect=AssertionError("lookup reached")) as command:
                    self.assertTrue(publisher.held())
                    with self.assertRaisesRegex(ValueError, "held before"):
                        publisher.publish("v1.2.3", self.revision, self.root / "output")
                    command.assert_not_called()
                    self.assertFalse((self.root / "output").exists())
                hold.unlink()
                hold.write_text("synthetic hold")

    def test_unreadable_hold_fails_closed(self):
        with patch.object(Path, "lstat", side_effect=PermissionError("synthetic denied")):
            with self.assertRaisesRegex(ValueError, "cannot inspect publication hold"):
                publisher.held()

    def host_environment(self):
        host = self.root / "synthetic-host"
        host.mkdir()
        (host / "config-marker").write_text("fixture only")
        return {
            "HOME": str(host), "XDG_CONFIG_HOME": str(host),
            "XDG_DATA_HOME": str(host), "XDG_CACHE_HOME": str(host),
            **{key: "synthetic-fixture" for key in (
                "BOBBIN_SERVER", "BOBBIN_QUIPU_REMOTE", "BOBBIN_QUIPU_TOKEN",
                "QUIPU_SERVER", "QUIPU_DB", "QUIPU_AUTH_TOKEN",
                "QUIPU_AUTH_TOKEN_FILE", "GH_TOKEN", "GITHUB_TOKEN",
            )},
        }

    def test_command_isolates_host_configuration_and_policy_exception(self):
        builder = load("builder_environment_test", ROOT / "build-repository-share.py")
        private = self.root / "private"
        private.mkdir()
        probe = (
            "import json,os;from pathlib import Path;"
            "print(json.dumps({'host_config':(Path.home()/'config-marker').exists(),"
            "'inherited':[k for k in os.environ if k in "
            "['BOBBIN_SERVER','QUIPU_SERVER','QUIPU_DB','QUIPU_AUTH_TOKEN',"
            "'QUIPU_AUTH_TOKEN_FILE','GH_TOKEN','GITHUB_TOKEN'] or k.startswith('BOBBIN_QUIPU_')],"
            "'homes':[os.environ[k] for k in ['HOME','XDG_CONFIG_HOME','XDG_DATA_HOME','XDG_CACHE_HOME']]}))"
        )
        with patch.dict(os.environ, self.host_environment()):
            # The explicit policy-helper exception still sees synthetic host config.
            control = json.loads(builder.command([sys.executable, "-I", "-c", probe], env=dict(os.environ), cwd=private))
            self.assertTrue(control["host_config"])
            self.assertTrue(control["inherited"])
            result = json.loads(builder.command([sys.executable, "-I", "-c", probe], cwd=private))
        self.assertFalse(result["host_config"])
        self.assertEqual(result["inherited"], [])
        self.assertEqual(len(set(result["homes"])), 4)
        for directory in result["homes"]:
            self.assertTrue(Path(directory).is_relative_to(private))
            self.assertTrue(Path(directory).is_dir())

    def test_mcp_child_isolates_host_configuration(self):
        builder = load("builder_mcp_environment_test", ROOT / "build-repository-share.py")
        child = self.root / "fixture-mcp"
        child.write_text(
            "#!" + sys.executable + "\n"
            "import json,os,sys\nfrom pathlib import Path\n"
            "for line in sys.stdin:\n"
            " r=json.loads(line)\n"
            " if 'id' not in r:continue\n"
            " isolated=not (Path.home()/'config-marker').exists() and not any(k in os.environ for k in ['QUIPU_SERVER','GH_TOKEN','BOBBIN_QUIPU_TOKEN'])\n"
            " result={} if r['id']==0 else {'content':[{'type':'text','text':json.dumps({'isolated':isolated})}]}\n"
            " print(json.dumps({'jsonrpc':'2.0','id':r['id'],'result':result}),flush=True)\n"
        )
        child.chmod(0o700)
        with patch.dict(os.environ, self.host_environment()):
            (result,) = builder.local_mcp(child, self.root / "fixture.db", [("fixture", {})])
        self.assertEqual(result, {"isolated": True})

    def test_wait_is_bounded(self):
        calls, pauses = [], []

        class Result:
            returncode = 1

        def run(args, **kwargs):
            calls.append(args)
            return Result()

        with self.assertRaisesRegex(ValueError, "bounded"):
            verifier.wait("v1.2.3", self.revision, attempts=2, pause=pauses.append, run=run)
        self.assertEqual(len(calls), 2)
        for args in calls:
            self.assertEqual(args[args.index("--repo") + 1], "intigraph/desire-path")
        self.assertEqual(pauses, [30])


class ReleaseForge(unittest.TestCase):
    """Supported forges keep their exact commands; others refuse before any call."""

    def test_github_commands(self):
        calls = []
        releases = publisher.release_forge.releases("github", "o/r", lambda args: calls.append(args) or "ran")
        self.assertEqual(releases.view_assets("v1.2.3"), "ran")
        self.assertEqual(releases.upload("v1.2.3", ["a", "b"]), "ran")
        self.assertEqual(releases.download("v1.2.3", "dir", ["a", "b"]), "ran")
        prefix = ["gh", "release"]
        self.assertEqual(calls, [
            [*prefix, "view", "v1.2.3", "--repo", "o/r", "--json", "assets"],
            [*prefix, "upload", "v1.2.3", "--repo", "o/r", "a", "b"],
            [*prefix, "download", "v1.2.3", "--repo", "o/r", "--dir", "dir", "--pattern", "a", "--pattern", "b"],
        ])

    def test_unsupported_forges_refuse_before_any_command(self):
        def reached(*args, **kwargs):
            raise AssertionError("command reached")

        with tempfile.TemporaryDirectory() as temp:
            hold, output = Path(temp) / "hold", Path(temp) / "output"
            for forge in ("forgejo", "gitlab", "GitHub", ""):
                with (
                    self.subTest(forge=forge),
                    patch.dict(os.environ, {"QUIPU_SHARE_HOLD_FILE": str(hold)}),
                    patch.object(publisher, "FORGE", forge),
                    patch.object(publisher, "command", reached),
                    patch.object(verifier.publisher, "FORGE", forge),
                ):
                    with self.assertRaisesRegex(ValueError, "not supported on forge"):
                        publisher.publish("v1.2.3", "1" * 40, output)
                    with self.assertRaisesRegex(ValueError, "not supported on forge"):
                        verifier.wait("v1.2.3", "1" * 40, attempts=1, run=reached)
                    self.assertFalse(output.exists())

    def test_verifier_downloads_exact_assets_with_a_bounded_read(self):
        calls = []

        class Result:
            returncode = 1

        def run(args, **kwargs):
            calls.append((args, kwargs))
            return Result()

        with self.assertRaisesRegex(ValueError, "exit=1"):
            verifier.wait("v1.2.3", "1" * 40, attempts=1, run=run)
        ((args, kwargs),) = calls
        stem = "desire-path-v1.2.3-repository.pendant.tar.gz"
        folder = args[args.index("--dir") + 1]
        self.assertEqual(args, [
            "gh", "release", "download", "v1.2.3", "--repo", "intigraph/desire-path", "--dir", folder,
            "--pattern", stem, "--pattern", stem + ".sha256", "--pattern", stem + ".provenance.json",
        ])
        self.assertEqual(kwargs, {"capture_output": True, "text": True, "timeout": 45})


class PendantAdmission(unittest.TestCase):
    """Option B: admission state is visible, never a verification pass."""

    def jobs(self):
        return yaml.safe_load((ROOT.parent / ".github/workflows/release.yml").read_text())["jobs"]

    def test_verifier_requires_admission_and_successful_release(self):
        job = self.jobs()["repository-pendant"]
        self.assertEqual(job["if"], "always() && needs.goreleaser.result == 'success' && vars.DP_PENDANT_PUBLICATION == 'enabled'"
                                    " && needs.repository-pendant-admission.outputs.admitted != 'false'")
        self.assertEqual(job["needs"], ["goreleaser", "repository-pendant-admission"])
        self.assertEqual(job["timeout-minutes"], 45)
        self.assertEqual(job["permissions"], {"contents": "read"})
        self.assertTrue(any('verify-repository-share.py "$RELEASE_TAG"' in step.get("run", "") for step in job["steps"]))

    def test_recorded_state_has_no_implicit_admission_or_verification(self):
        job = self.jobs()["repository-pendant-admission"]
        self.assertEqual(job["if"], "always() && needs.goreleaser.result == 'success'")
        self.assertEqual(job["needs"], "goreleaser")
        self.assertEqual(job["permissions"], {})
        self.assertEqual(job["env"], {"ADMISSION": "${{ vars.DP_PENDANT_PUBLICATION }}"})
        for value, expected in (("", "NOT ADMITTED"), ("disabled", "NOT ADMITTED"),
                                ("ENABLED", "NOT ADMITTED"), ("enabled\ninjected", "NOT ADMITTED"),
                                ("enabled", "admitted:")):
            with self.subTest(value=value):
                stdout, summary, _ = self.record(value)
                self.assertIn(expected, stdout)
                self.assertIn(expected, summary)
                self.assertNotIn("verified", stdout.lower())
                self.assertNotIn("injected", stdout)

    def record(self, value):
        """Run the real recording step; return its stdout, summary and job outputs."""
        job = self.jobs()["repository-pendant-admission"]
        step = job["steps"][0]
        with tempfile.TemporaryDirectory() as directory:
            summary, output = Path(directory) / "summary", Path(directory) / "output"
            output.touch()
            env = {"PATH": "/usr/bin:/bin", "GITHUB_STEP_SUMMARY": str(summary), "GITHUB_OUTPUT": str(output)}
            if value is not None:
                env["ADMISSION"] = value
            result = subprocess.run(["bash", "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", step["run"]],
                                    capture_output=True, text=True, check=True, env=env)
            steps = dict(line.split("=", 1) for line in output.read_text().splitlines())
            outputs = {name: steps.get(expression.removeprefix(f"${{{{ steps.{step.get('id')}.outputs.").removesuffix(" }}"), "")
                       for name, expression in job.get("outputs", {}).items()}
            return result.stdout, summary.read_text(), outputs

    def verifier_runs(self, value, outputs, release="success"):
        """Evaluate the verifier's real condition; Actions ignores case in == and !=."""
        context = {"needs.goreleaser.result": release, "vars.DP_PENDANT_PUBLICATION": value or ""}
        context.update({f"needs.repository-pendant-admission.outputs.{k}": v for k, v in outputs.items()})
        verdict = True
        job = self.jobs()["repository-pendant"]
        for term in job["if"].split(" && "):
            if term == "always()":
                continue
            match = re.fullmatch(r"([\w.-]+) (==|!=) '([^']*)'", term)
            self.assertIsNotNone(match, term)
            name, operator, literal = match.groups()
            equal = context.get(name, "").lower() == literal.lower()
            verdict = verdict and equal == (operator == "==")
        if not verdict:
            return False

        # Exercise the real shell guard without fetching assets or reading a checkout.
        step = job["steps"][-1]
        self.assertEqual(step["env"]["ADMISSION"], "${{ vars.DP_PENDANT_PUBLICATION }}")
        self.assertEqual(step["shell"], "bash")
        stubs = 'git() { echo revision; }\npython3() { echo "called $*"; }\n'
        env = {"PATH": "/usr/bin:/bin", "RELEASE_TAG": "v1.2.3", "ADMISSION": value or "",
               "GITHUB_STEP_SUMMARY": os.devnull}
        result = subprocess.run(["bash", "-eo", "pipefail", "-c", stubs + step["run"]],
                                capture_output=True, text=True, check=True, env=env)
        return "called scripts/verify-repository-share.py v1.2.3 revision" in result.stdout.splitlines()

    def test_summary_and_verifier_agree_for_every_value(self):
        for value, admitted in ((None, False), ("", False), ("enabled", True), ("Enabled", False),
                                ("eNaBlEd", False), ("ENABLED", False), ("disabled", False), ("DISABLED", False),
                                ("true", False), ("1", False), (" enabled", False), ("enabled ", False),
                                ("enabled\ninjected", False), ("enabled\nadmitted=true", False)):
            with self.subTest(value=value):
                _, summary, outputs = self.record(value)
                self.assertEqual("NOT ADMITTED" not in summary, admitted)
                self.assertEqual(self.verifier_runs(value, outputs), admitted)
                self.assertFalse(self.verifier_runs(value, outputs, release="failure"))

    def test_lost_admission_record_does_not_skip_an_enabled_verifier(self):
        self.assertTrue(self.verifier_runs("enabled", {}))
        for value in ("", "disabled", "ENABLED", "Enabled", "eNaBlEd"):
            with self.subTest(value=value):
                self.assertFalse(self.verifier_runs(value, {}))


class ReleaseTagContract(unittest.TestCase):
    def setUp(self):
        self.jobs = yaml.safe_load((ROOT.parent / ".github/workflows/release.yml").read_text())["jobs"]

    def propagate(self, tag):
        release = self.jobs["goreleaser"]
        # Preserve the existing, production release lane's three-arm selector.
        selector = release["env"]["VERSION"]
        for source in ("inputs.version", "github.ref_name", "needs.release-please.outputs.tag_name"):
            self.assertIn(source, selector)
        step = next(s for s in release["steps"] if s.get("id") == "release_tag")
        self.assertEqual(release["outputs"]["release_tag"], "${{ steps.release_tag.outputs.tag }}")
        pendant = self.jobs["repository-pendant"]
        self.assertIn("goreleaser", pendant["needs"])
        self.assertIn("needs.goreleaser.result == 'success'", pendant["if"])
        self.assertEqual(pendant["env"]["RELEASE_TAG"], "${{ needs.goreleaser.outputs.release_tag }}")
        checkout = next(s for s in pendant["steps"] if s.get("uses", "").startswith("actions/checkout@"))
        self.assertEqual(checkout["with"]["ref"], "${{ env.RELEASE_TAG }}")
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "output"
            result = subprocess.run(
                ["bash", "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", step["run"]],
                env={"PATH": "/usr/bin:/bin", "VERSION": tag, "GITHUB_OUTPUT": str(output)},
                capture_output=True, text=True,
            )
            return result, output.read_text() if output.exists() else ""

    def test_release_created_on_main_uses_created_tag(self):
        # On this arm github.ref_name is main. The unchanged GoReleaser selector
        # resolves release-please's tag; execute its actual output step.
        result, output = self.propagate("v0.9.0")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(output, "tag=v0.9.0\n")

    def test_tag_push_and_manual_dispatch_keep_their_selected_tag(self):
        for arm, tag in (("tag push", "v0.8.0"), ("manual dispatch from main", "v0.7.0")):
            with self.subTest(arm=arm):
                result, output = self.propagate(tag)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(output, f"tag={tag}\n")

    def test_branch_empty_and_output_injection_are_refused(self):
        for tag in ("main", "", "v0.9.0\ninjected=value"):
            with self.subTest(tag=tag):
                result, output = self.propagate(tag)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(output, "")


def load_tests(loader, tests, pattern):
    provider_tests = load("repository_embedding_controls", ROOT / "test-repository-share-embedding.py")
    tests.addTests(loader.loadTestsFromModule(provider_tests))
    return tests


class CommandStderr(unittest.TestCase):
    """A failed tool's own stderr must reach this process's stderr."""

    def run_command(self, code):
        import contextlib
        import io
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            try:
                return publisher.command([sys.executable, "-c", code]), err.getvalue(), None
            except subprocess.CalledProcessError as error:
                return None, err.getvalue(), error

    def test_failed_command_surfaces_its_stderr_and_still_raises(self):
        out, err, error = self.run_command(
            "import sys; sys.stderr.write('HTTP 422: asset name already exists'); sys.exit(3)")
        self.assertIsNotNone(error)
        self.assertEqual(error.returncode, 3)
        self.assertIn("HTTP 422: asset name already exists", err)
        self.assertIn("exited 3", err)

    def test_failed_command_stderr_is_bounded(self):
        _, err, error = self.run_command("import sys; sys.stderr.write('x' * 20000 + 'TAIL'); sys.exit(1)")
        self.assertIsNotNone(error)
        self.assertIn("TAIL", err)
        self.assertLess(len(err), 8500)

    def test_success_returns_stdout_and_stays_quiet(self):
        out, err, error = self.run_command("print('ok')")
        self.assertIsNone(error)
        self.assertEqual(out, "ok\n")
        self.assertEqual(err, "")


if __name__ == "__main__":
    unittest.main()
