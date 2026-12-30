"""Reproduce lost stdout and test whether stored rows distinguish changed events."""

import argparse
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import tempfile


def snapshot(db):
    with sqlite3.connect(db) as conn:
        conn.row_factory = sqlite3.Row
        return {
            table: [dict(row) for row in conn.execute(f"SELECT * FROM {table} ORDER BY id")]
            for table in ("invocations", "desires")
        }


def first_write(root, dp, payload, policy):
    root.mkdir()
    config = root / ".dp/config.toml"
    config.parent.mkdir()
    config.write_text(policy)
    env = {"HOME": str(root), "PATH": os.defpath}
    db = root / "local.db"
    argv = [dp, "--db", db]
    subprocess.run(argv + ["migrate"], env=env, check=True, capture_output=True)
    argv += ["ingest", "--source", "agy", "--agy-receipt"]
    subprocess.run(argv, input=payload, env=env, check=True, stdout=subprocess.DEVNULL)
    rows = snapshot(db)
    assert [len(group) for group in rows.values()] == [1, 1]
    assert rows["invocations"][0]["is_error"] == 1
    assert rows["invocations"][0]["timestamp"] == rows["desires"][0]["timestamp"]
    if policy:
        with sqlite3.connect(db) as conn:
            assert all(token not in line for line in conn.iterdump()
                       for token in ("alfa", "beta", "oops"))
    return rows, argv, env, config, db


def check(root, dp, name, policy, changed):
    original = json.dumps({
        "session_id": "session", "tool_use_id": "call", "tool_name": "Bash",
        "hook_event_name": "PostToolUseFailure", "tool_input": {"command": "alfa"},
        "tool_response": {"error": "oops"},
    }).encode()
    control = original.replace(*changed)
    assert control != original
    rows, argv, env, config, db = first_write(root / name, dp, original, policy)
    print(f"{name}: first exit=0 stdout discarded, invocation=1 desire=1")
    for label, data in (("retry1", original), ("retry2", original),
                        ("changed", control), ("filtered", original)):
        if label == "filtered":
            config.write_text(policy + 'track_tools = ["Read"]\n')
        result = subprocess.run(argv, input=data, env=env, capture_output=True)
        assert result.returncode > 0 and not result.stdout
        assert snapshot(db) == rows
        print(f"{label}: exit={result.returncode} stdout=0 bytes, rows unchanged")

    # Give the changed event its own first write to isolate projection loss
    # from the unique constraint that rejects all repeats.
    other, *_ = first_write(root / (name + "-control"), dp, control, policy)
    for group in (rows, other):
        for records in group.values():
            records[0].pop("timestamp")
    if rows == other:
        print(f"{name}: distinct events match after excluding writer time")
    return rows != other


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("dp", type=Path)
    parser.add_argument("--require-identity", action="store_true",
                        help="fail when exact recovery cannot be justified")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as directory:
        root, dp = Path(directory), args.dp.resolve()
        distinguishable = [
            check(root, dp, "withheld", 'no_store = ["source:agy"]\n', (b"alfa", b"beta")),
            check(root, dp, "trimmed", "", (b"oops", b" oops ")),
        ]
    if args.require_identity and not all(distinguishable):
        raise SystemExit("Cannot prove original event identity from these rows")
    if not args.require_identity and any(distinguishable):
        raise SystemExit("Stored evidence changed, reassess recovery")
