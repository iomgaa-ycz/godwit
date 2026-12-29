from __future__ import annotations

import json
import os
from collections.abc import Iterator, Sequence
from pathlib import Path
from typing import Any, NamedTuple

import pytest

import godwit
from godwit._client import ADMIN_ROUTES
from godwit._filters import ADMIN_FILTERS

REPORT_VARIABLE = "GODWIT_SDK_REPORT"


class Entry(NamedTuple):
    kind: str
    id: str


def shared(kind: str, item: dict[str, Any]) -> Any:
    return pytest.param(item, id=item["id"], marks=pytest.mark.parity(kind, item["id"]))


class Recorder:
    def __init__(self) -> None:
        self.nodes: dict[str, Entry] = {}
        self.phases: dict[str, set[str]] = {}
        self.not_run: dict[str, str] = {}

    @pytest.hookimpl(tryfirst=True)
    def pytest_collection_modifyitems(self, items: list[pytest.Item]) -> None:
        for item in items:
            marker = item.get_closest_marker("parity")
            if marker is not None:
                self.nodes[item.nodeid] = Entry(*marker.args)

    def pytest_deselected(self, items: Sequence[pytest.Item]) -> None:
        for item in items:
            self.not_run[item.nodeid] = "deselected"

    def pytest_runtest_logreport(self, report: pytest.TestReport) -> None:
        if report.skipped or hasattr(report, "wasxfail"):
            self.not_run[report.nodeid] = str(report.longreprtext or "skipped")
        elif report.passed:
            self.phases.setdefault(report.nodeid, set()).add(report.when or "")
        else:
            self.not_run.setdefault(report.nodeid, "")

    def result(self) -> dict[str, Any]:
        passed: dict[str, list[str]] = {"case": [], "scenario": []}
        skipped: dict[str, str] = {}
        for entry in dict.fromkeys(self.nodes.values()):
            nodes = [node for node, found in self.nodes.items() if found == entry]
            reasons = [self.reason(node) for node in nodes]
            if all(reason is None for reason in reasons):
                passed[entry.kind].append(entry.id)
            elif why := "; ".join(sorted({reason for reason in reasons if reason})):
                skipped[entry.id] = why
        return {
            "language": "python",
            "operations": {
                name: {
                    "method": method,
                    "path": path,
                    "query": sorted(ADMIN_FILTERS.get(name, ("", ()))[1]),
                }
                for name, (method, path) in ADMIN_ROUTES.items()
            },
            "reason_codes": list(godwit.ADMIN_REASON_CODES),
            "passed": passed["case"],
            "scenarios": passed["scenario"],
            "skipped": skipped,
        }

    def reason(self, node: str) -> str | None:
        if node in self.not_run:
            return self.not_run[node]
        if self.phases.get(node) != {"setup", "call", "teardown"}:
            return "not run"
        return None

    @pytest.hookimpl(wrapper=True)
    def pytest_sessionfinish(self) -> Iterator[None]:
        yield
        path = os.environ.get(REPORT_VARIABLE)
        if path:
            text = json.dumps(self.result(), ensure_ascii=False, indent=2)
            Path(path).write_text(text + "\n")
