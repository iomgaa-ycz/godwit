from __future__ import annotations

import copy
import json
from pathlib import Path
from typing import Any

import httpx
import pytest
from conftest import Factory

import godwit

INSTANT = "2026-01-01T00:00:00.123456789Z"
RULE = {"retry": True, "count": False, "max_failures": "unlimited"}
TABLE: dict[str, Any] = {
    "retry_budget": "3",
    "max_rounds": None,
    "backoff_base": "1s",
    "backoff_max": "1m0s",
    "round_wait_max": "stall",
    "stall": "30s",
    "deadline": "none",
    "fallback": True,
    "on_full": "wait",
    "pushback": RULE,
    "unreached": None,
    "transient": RULE,
    "source_dead": RULE,
    "request_rejected": None,
}
BUDGET = dict.fromkeys(
    (
        "records",
        "fragments",
        "associations",
        "summaries",
        "inflight",
        "detail_items",
        "edges",
        "hits",
        "groups",
        "output_bytes",
    ),
    1,
)
STATUS: dict[str, Any] = {
    "version": "v0",
    "process_start": INSTANT,
    "snapshot_at": INSTANT,
    "in_flight": 1,
    "queued": 0,
    "accounts": {"total": 2, "callable": 1, "needs_person": ["b"]},
    "models_without_callable": ["m"],
    "running_projects": ["p"],
    "last_reload": {
        "results": [{"source": "s", "result": "applied", "reason": None}],
        "watch_errors": [],
        "at": "2026-01-01T00:00:00.123Z",
    },
}
CONFIG: dict[str, Any] = {
    "config_path": "/etc/godwit.yaml",
    "accounts_dir": "/data/accounts/",
    "listen": ":8317",
    "models": [
        {
            "model": "m",
            "strategy": None,
            "fallback": [],
            "policy": "standard",
            "policies": None,
        }
    ],
    "policies": [
        {
            "name": "standard",
            "base": None,
            "builtin": True,
            "plugin": None,
            "table": TABLE,
        }
    ],
    "projects": [
        {
            "name": "eval",
            "origin": "config",
            "policy": None,
            "deadline": "none",
            "models": ["m"],
            "max_concurrency": 4,
            "queue_limit": 0,
            "queue_wait_s": None,
            "accounts": ["a1"],
        }
    ],
    "keys": [
        {
            "id": "k",
            "projects": ["p"],
            "byok": False,
            "no_project": "reject",
            "source": "statickeys",
            "origin": "config",
        }
    ],
    "auth_plugins": ["statickeys"],
    "keys_listed": True,
    "keys_complete": True,
    "keys_error": None,
    "byok": False,
    "proxy_set": False,
    "forward_all_headers": False,
    "expose_account_headers": False,
    "records": {"detail_limit": 2},
    "events": {
        "slow_first_token": {"enabled": True, "threshold": "5s"},
        "merge_gap": "1m0s",
        "running": False,
        "budget": BUDGET,
    },
}
PLUGINS: dict[str, Any] = {
    "slots": [
        {
            "slot": "auth",
            "on_path": True,
            "plugins": [{"id": "statickeys", "builtin": True, "enabled": True}],
        }
    ]
}
CAPABILITIES: dict[str, Any] = {
    "initialized": True,
    "authenticated": True,
    "must_change_password": False,
    "actor": None,
    "features": {
        "ledger": True,
        "events": True,
        "team": False,
        "pricing": False,
        "budgets": False,
    },
    "permissions": [
        "accounts.manage",
        "accounts.read_all",
        "calls.read_all",
        "gateway.read",
        "gateway.reload",
        "projects.read_all",
    ],
}
PRICING_CASE = "api/admin/cases/pricing-success.json"
PRICING: dict[str, Any] = json.loads(
    (Path(__file__).resolve().parents[3] / PRICING_CASE).read_text()
)["expect"]["body"]
BODIES = {
    "status": STATUS,
    "config": CONFIG,
    "plugins": PLUGINS,
    "pricing": PRICING,
    "capabilities": CAPABILITIES,
}


@pytest.mark.parametrize("operation", BODIES)
async def test_gateway_read_returns_the_frozen_body(
    make_client: Factory, operation: str
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=BODIES[operation]))
    result = await h.call(operation)
    assert h.requests[0].method == "GET"
    assert h.requests[0].url.path == f"/admin/v1/{operation}"
    assert h.requests[0].url.query == b""
    assert h.requests[0].headers["authorization"] == f"Bearer {h.admin_token}"
    with pytest.raises(TypeError):
        result["changed"] = True


@pytest.mark.parametrize("operation", BODIES)
async def test_gateway_read_requires_the_admin_token(
    make_client: Factory, operation: str
) -> None:
    h = make_client(admin_token=None)
    with pytest.raises(ValueError, match="admin_token"):
        await h.call(operation)


def mutated(body: dict[str, Any], path: list[Any], value: Any) -> dict[str, Any]:
    result = copy.deepcopy(body)
    target: Any = result
    for step in path[:-1]:
        target = target[step]
    target[path[-1]] = value
    return result


MALFORMED = [
    ("status", mutated(STATUS, ["in_flight"], -1)),
    ("status", mutated(STATUS, ["in_flight"], True)),
    ("status", mutated(STATUS, ["process_start"], "2026-01-01T00:00:00.123Z")),
    ("status", mutated(STATUS, ["accounts", "needs_person"], None)),
    ("status", mutated(STATUS, ["last_reload", "at"], INSTANT)),
    (
        "status",
        mutated(STATUS, ["last_reload", "at"], "2026-13-45T25:61:61.000Z"),
    ),
    ("config", mutated(CONFIG, ["records", "detail_limit"], 1)),
    ("config", mutated(CONFIG, ["events", "merge_gap"], "soon")),
    ("config", mutated(CONFIG, ["policies", 0, "table", "pushback", "retry"], 1)),
    ("config", mutated(CONFIG, ["keys", 0, "projects"], None)),
    ("config", mutated(CONFIG, ["projects", 0, "models"], "m")),
    ("config", mutated(CONFIG, ["projects", 0, "accounts"], "a1")),
    (
        "config",
        {
            **CONFIG,
            "projects": [
                {k: v for k, v in CONFIG["projects"][0].items() if k != "models"}
            ],
        },
    ),
    ("config", mutated(CONFIG, ["projects", 0, "origin"], None)),
    ("config", mutated(CONFIG, ["keys", 0, "origin"], None)),
    ("config", mutated(CONFIG, ["keys", 0, "no_project"], 1)),
    *(
        (
            "config",
            {
                **CONFIG,
                name: [{k: v for k, v in CONFIG[name][0].items() if k != "origin"}],
            },
        )
        for name in ("projects", "keys")
    ),
    ("plugins", {"slots": None}),
    ("plugins", mutated(PLUGINS, ["slots", 0, "plugins", 0, "enabled"], "yes")),
    *(("pricing", {k: v for k, v in PRICING.items() if k != name}) for name in PRICING),
    ("pricing", mutated(PRICING, ["currency"], None)),
    ("pricing", mutated(PRICING, ["price_version"], None)),
    ("pricing", mutated(PRICING, ["catalog_fetched_at"], INSTANT)),
    ("pricing", mutated(PRICING, ["cost_log", "write_errors"], -1)),
    ("pricing", mutated(PRICING, ["conversion_rates"], [{"currency": "EUR"}])),
    ("pricing", mutated(PRICING, ["models", 1, "list_price", "input"], 0.5)),
    ("pricing", mutated(PRICING, ["models", 1, "list_price", "tiers"], None)),
    (
        "pricing",
        mutated(PRICING, ["models", 1, "list_price", "tiers", 0, "above"], 0),
    ),
    ("pricing", mutated(PRICING, ["models", 1, "accounts", 0, "price"], {})),
    ("pricing", mutated(PRICING, ["unmatched_accounts"], [1])),
    ("pricing", mutated(PRICING, ["models", 1, "list_price_source"], 1)),
    ("pricing", mutated(PRICING, ["models", 1, "list_price_origin"], 1)),
    ("pricing", mutated(PRICING, ["models", 1, "accounts", 0, "price_origin"], 1)),
    ("pricing", mutated(PRICING, ["overrides", 0, "revision"], 0)),
    ("pricing", mutated(PRICING, ["overrides", 0, "updated_at"], INSTANT)),
    ("pricing", mutated(PRICING, ["overrides", 0, "price", "currency"], None)),
    ("pricing", mutated(PRICING, ["overrides", 2, "price_rate"], 0.8)),
    ("pricing", mutated(PRICING, ["account_rates"], None)),
    ("pricing", mutated(PRICING, ["account_rates", 0, "price_rate"], 0.5)),
    ("capabilities", mutated(CAPABILITIES, ["permissions"], None)),
    ("capabilities", mutated(CAPABILITIES, ["features", "ledger"], "yes")),
    (
        "capabilities",
        {
            **CAPABILITIES,
            "features": {
                k: v for k, v in CAPABILITIES["features"].items() if k != "budgets"
            },
        },
    ),
    ("capabilities", {"initialized": True}),
    ("capabilities", mutated(CAPABILITIES, ["initialized"], 1)),
    ("capabilities", mutated(CAPABILITIES, ["authenticated"], False)),
    ("capabilities", mutated(CAPABILITIES, ["must_change_password"], None)),
    ("capabilities", mutated(CAPABILITIES, ["actor"], {"id": "u1", "role": "admin"})),
]


@pytest.mark.parametrize(("operation", "body"), MALFORMED)
async def test_gateway_read_rejects_malformed_answers(
    make_client: Factory, operation: str, body: dict[str, Any]
) -> None:
    h = make_client(lambda _: httpx.Response(200, json=body))
    with pytest.raises(godwit.ResponseFormatError):
        await h.call(operation)


@pytest.mark.parametrize(
    ("written", "accepted"),
    [
        ("64.0", True),
        ("1e2", True),
        ("2.0", True),
        ("1.0", False),
        ("1e0", False),
        ("0.5e1", True),
    ],
)
async def test_integer_minimum_reads_decimal_spellings(
    make_client: Factory, written: str, accepted: bool
) -> None:
    raw = json.dumps(CONFIG).replace('"detail_limit": 2', f'"detail_limit": {written}')
    assert written in raw
    h = make_client(
        lambda _: httpx.Response(
            200, content=raw.encode(), headers={"content-type": "application/json"}
        )
    )
    if accepted:
        await h.call("config")
        return
    with pytest.raises(godwit.ResponseFormatError):
        await h.call("config")


async def test_config_accepts_stored_projects_and_keys(make_client: Factory) -> None:
    body = mutated(CONFIG, ["projects", 0, "origin"], "store")
    body = mutated(body, ["keys", 0, "origin"], "store")
    body = mutated(body, ["keys", 0, "source"], "storekeys")
    body = mutated(body, ["keys", 0, "no_project"], "personal")
    h = make_client(lambda _: httpx.Response(200, json=body))
    result = await h.call("config")
    assert result["projects"][0]["origin"] == "store"
    assert result["keys"][0]["origin"] == "store"
    assert result["keys"][0]["no_project"] == "personal"


@pytest.mark.parametrize("team", [True, False])
async def test_capabilities_reports_the_team_feature(
    make_client: Factory, team: bool
) -> None:
    body = mutated(CAPABILITIES, ["features", "team"], team)
    h = make_client(lambda _: httpx.Response(200, json=body))
    assert (await h.call("capabilities"))["features"]["team"] is team


async def test_status_accepts_a_null_last_reload(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json={**STATUS, "last_reload": None}))
    result = await h.call("status")
    assert result["last_reload"] is None


@pytest.mark.parametrize("role", ["admin", "member"])
async def test_capabilities_accepts_an_actor_object(
    make_client: Factory, role: str
) -> None:
    actor = {"id": "u1", "username": "root", "role": role}
    h = make_client(
        lambda _: httpx.Response(200, json={**CAPABILITIES, "actor": actor})
    )
    result = await h.call("capabilities")
    assert result["initialized"] is result["authenticated"] is True
    assert result["must_change_password"] is False
    assert result["actor"] == actor
    assert result["features"] == CAPABILITIES["features"]
    assert result["permissions"] == tuple(CAPABILITIES["permissions"])
    with pytest.raises(TypeError):
        result["actor"]["role"] = "changed"


async def test_capabilities_accepts_a_null_actor(make_client: Factory) -> None:
    h = make_client(lambda _: httpx.Response(200, json=CAPABILITIES))
    assert (await h.call("capabilities"))["actor"] is None


async def test_capabilities_accepts_the_other_contract_shapes(
    make_client: Factory,
) -> None:
    restricted = {
        **CAPABILITIES,
        "must_change_password": True,
        "features": {},
        "permissions": ["auth.change_own_password"],
    }
    answers = iter([{"initialized": False}, restricted])
    h = make_client(lambda _: httpx.Response(200, json=next(answers)))
    assert dict(await h.call("capabilities")) == {"initialized": False}
    result = await h.call("capabilities")
    assert result["must_change_password"] is True
    assert result["features"] == {}
