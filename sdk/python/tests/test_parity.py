from __future__ import annotations

import json
import os
import subprocess
import sys
from pathlib import Path
from typing import Any

import parity

SAMPLE = """
import pytest

from parity import shared

ITEMS = [{"id": name} for name in ("good", "flaky", "bad", "half")]


@pytest.mark.parametrize("item", [shared("case", item) for item in ITEMS])
@pytest.mark.parametrize("mode", ["sync", "async"])
def test_case(item, mode):
    if item["id"] == "flaky":
        pytest.skip("too slow")
    if item["id"] == "half" and mode == "async":
        pytest.xfail("known bug")
    assert item["id"] != "bad"


@pytest.mark.parametrize("item", [shared("scenario", item) for item in ITEMS[:1]])
def test_scenario(item):
    pass


@pytest.fixture
def broken_teardown():
    yield
    raise RuntimeError


@pytest.mark.parametrize("item", [shared("scenario", {"id": "leaky"})])
def test_leaky(item, broken_teardown):
    pass


def test_unrelated():
    pass
"""


def report_of(tmp_path: Path, *arguments: str) -> dict[str, Any]:
    (tmp_path / "conftest.py").write_text(
        "from parity import Recorder\n\n\n"
        "def pytest_configure(config):\n"
        "    config.addinivalue_line('markers', 'parity(kind, id)')\n"
        "    config.pluginmanager.register(Recorder())\n"
    )
    (tmp_path / "test_sample.py").write_text(SAMPLE)
    target = tmp_path / "report.json"
    tests = Path(__file__).parent
    subprocess.run(
        [sys.executable, "-m", "pytest", "-q", "--rootdir", str(tmp_path), *arguments],
        cwd=tmp_path,
        env={
            **os.environ,
            parity.REPORT_VARIABLE: str(target),
            "PYTEST_DISABLE_PLUGIN_AUTOLOAD": "1",
            "PYTHONPATH": os.pathsep.join([str(tests), str(tests.parent / "src")]),
        },
        capture_output=True,
        check=False,
    )
    report: dict[str, Any] = json.loads(target.read_text())
    return report


def test_only_fully_passed_ids_are_reported(tmp_path: Path) -> None:
    report = report_of(tmp_path)
    assert report["passed"] == ["good"]
    assert report["scenarios"] == ["good"]
    assert set(report["skipped"]) == {"flaky", "half"}
    assert "too slow" in report["skipped"]["flaky"]
    assert len(report["operations"]) == 58 and len(report["reason_codes"]) == 44


def test_deselected_and_unreached_ids_are_skipped(tmp_path: Path) -> None:
    report = report_of(tmp_path, "-k", "good and sync and not async")
    assert report["passed"] == []
    assert set(report["skipped"]) == {"good", "flaky", "bad", "half", "leaky"}
    report = report_of(tmp_path, "-x")
    assert "not run" in report["skipped"]["leaky"]
