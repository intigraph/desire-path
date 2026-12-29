"""Offline integration check. Pass a dp binary and expose the adapter on PYTHONPATH."""

import json
import os
from pathlib import Path
import shlex
import sqlite3
import subprocess
import sys
import tempfile


def check(root, dp):
    os.environ.clear()
    os.environ.update(HOME=str(root), PATH=os.defpath, DP_HOOK_SPOOL="1")
    from shantytown import agy_hooks, harness, hook_bundles

    db = root / "test.db"
    (root / ".dp").mkdir()
    (root / ".dp/config.toml").write_text('no_store = ["source:agy"]\n')
    subprocess.run([dp, "--db", db, "migrate"], check=True)
    argv = [str(dp), "--db", str(db), "ingest", "--source", "agy"]
    command = shlex.join(argv + ["--agy-receipt"])
    bundle = root / "fixture.json"
    bundle.write_text(json.dumps({
        "schema": hook_bundles.SCHEMA, "name": "fixture", "version": "1",
        "owner": "fixture", "roles": ["*"],
        "hooks": [{"event": "PostToolUse", "harnesses": ["agy"],
                   "payload": "agy-completion-v1", "command": command}],
    }))
    hook_bundles.register(root, bundle)
    program = harness.get("agy")
    settings = root / "settings.json"
    settings.write_text(program.render(program.settings("worker", root)))
    seen = []

    def runner(cmd, payload, timeout, env):
        if cmd != command:
            assert "shantytown.stats capture" in cmd
            return 0, "", ""
        assert env["QUIPU_HARNESS"] == "agy"
        assert not any(k.startswith("CLAUDE") for k in env)
        seen.append(payload["tool_use_id"])
        code, stdout, stderr = agy_hooks.execute(cmd, payload, timeout, env)
        assert "private" not in stdout + stderr
        return code, stdout, stderr

    for call, error in [("first", ""), ("second", " private error ")]:
        native = {"conversationId": "session", "workspacePaths": ["/work"],
                  "toolCall": {"name": "run_command", "id": call,
                               "args": {"CommandLine": "private input"}},
                  "error": error, "lastUserInput": "private prompt",
                  "transcriptPath": "private transcript", "toolResult": "private result"}
        agy_hooks.dispatch("PostToolUse", native, settings, runner=runner)
    assert seen == ["first", "second"]
    with sqlite3.connect(db) as conn:
        assert conn.execute("""
            SELECT source, instance_id, json_extract(metadata,'$.tool_use_id'), is_error
            FROM invocations ORDER BY rowid
        """).fetchall() == [("agy", "session", "first", 0), ("agy", "session", "second", 1)]
        assert conn.execute("""
            SELECT source, session_id, json_extract(metadata,'$.tool_use_id') FROM desires
        """).fetchall() == [("agy", "session", "second")]
        assert all("private" not in line for line in conn.iterdump())
    # A duplicate and an unsupported source both fail without echoing input.
    payload = json.dumps(agy_hooks._completion(agy_hooks.translated("PostToolUse", native)))
    for source in ("agy", "claude-code"):
        result = subprocess.run(argv[:-1] + [source, "--agy-receipt"], input=payload,
                                capture_output=True, text=True)
        assert result.returncode and not result.stdout and "private" not in result.stderr
    ordinary = subprocess.run(argv + ["--json"], input=payload, capture_output=True,
                              text=True, check=True)
    invocation = json.loads(ordinary.stdout)
    assert invocation["source"] == "agy" and invocation["id"] and "recorded" not in invocation
    print("Adapter accepted two AGY receipts, one failure, no private text or fallback.")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        check(Path(directory), Path(sys.argv[1]).resolve())
