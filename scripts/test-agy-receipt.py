"""Check the AGY receipt contract offline with a local dp binary."""

import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile


def check(root, dp):
    os.environ.clear()
    os.environ.update(HOME=str(root), PATH=os.defpath, DP_HOOK_SPOOL="1")

    db = root / "test.db"
    (root / ".dp").mkdir()
    (root / ".dp/config.toml").write_text('no_store = ["source:agy"]\n')
    subprocess.run([dp, "--db", db, "migrate"], check=True)
    argv = [str(dp), "--db", str(db), "ingest", "--source", "agy"]
    receipts = argv + ["--agy-receipt"]
    for call, error in [("first", ""), ("second", " private error ")]:
        payload = json.dumps({
            "session_id": "session", "tool_use_id": call, "tool_name": "Bash",
            "hook_event_name": "PostToolUseFailure" if error else "PostToolUse",
            "tool_input": {"command": "private input"}, "tool_response": {"error": error},
        })
        result = subprocess.run(receipts, input=payload, capture_output=True, text=True, check=True)
        assert "private" not in result.stdout + result.stderr
        assert json.loads(result.stdout) == {
            "payload": "agy-completion-v1", "source": "agy", "session_id": "session",
            "tool_use_id": call, "outcome": "failure" if error else "success", "recorded": True,
        }
        if not error:
            success = payload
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
    for source in ("agy", "claude-code"):
        result = subprocess.run(argv[:-1] + [source, "--agy-receipt"], input=payload,
                                capture_output=True, text=True)
        assert result.returncode and not result.stdout and "private" not in result.stderr
    # An ignored replay must not certify the earlier success.
    with sqlite3.connect(db) as conn:
        conn.execute("CREATE TRIGGER skip BEFORE INSERT ON invocations BEGIN SELECT RAISE(IGNORE); END")
    replay = subprocess.run(receipts, input=success, capture_output=True, text=True)
    assert replay.returncode > 0 and replay.stdout == "" and "private" not in replay.stderr
    with sqlite3.connect(db) as conn:
        conn.execute("DROP TRIGGER skip")
    ordinary = subprocess.run(argv + ["--json"], input=payload, capture_output=True,
                              text=True, check=True)
    invocation = json.loads(ordinary.stdout)
    assert invocation["source"] == "agy" and invocation["id"] and "recorded" not in invocation
    print("Verified two AGY receipts, one failure, withheld text and replay rejection.")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        check(Path(directory), Path(sys.argv[1]).resolve())
