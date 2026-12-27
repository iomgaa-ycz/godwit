from __future__ import annotations

import math
import re
from dataclasses import dataclass

_GO_SPACE = (
    "\t\n\v\f\r \u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004"
    "\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000"
)


@dataclass(frozen=True)
class Controls:
    project: str | None = None
    policy: str | None = None
    deadline_s: float | None = None

    @classmethod
    def validate(
        cls, project: str | None, policy: str | None, deadline_s: float | None
    ) -> Controls:
        values: list[str | None] = []
        for name, value in (("project", project), ("policy", policy)):
            if value is not None:
                if not isinstance(value, str):
                    raise ValueError(f"{name} must be a nonempty HTTP header value")
                value = value.strip(_GO_SPACE)
                if not value or any(
                    (ord(c) < 32 and c != "\t") or ord(c) == 127 for c in value
                ):
                    raise ValueError(f"{name} must be a nonempty HTTP header value")
                try:
                    value.encode("utf-8")
                except UnicodeError:
                    raise ValueError(
                        f"{name} must be a valid UTF-8 header value"
                    ) from None
            values.append(value)
        if deadline_s is not None:
            if (
                isinstance(deadline_s, bool)
                or not isinstance(deadline_s, int | float)
                or re.fullmatch(r"[0-9.eE+\-]+", str(deadline_s)) is None
            ):
                raise ValueError("deadline_s must be positive finite seconds")
            try:
                seconds = float(deadline_s)
            except (OverflowError, ValueError):
                raise ValueError("deadline_s must be positive finite seconds") from None
            ns = seconds * 1_000_000_000
            if not math.isfinite(ns) or ns < 1 or ns >= float(2**63):
                raise ValueError("deadline_s is outside the nanosecond duration range")
            deadline_s = seconds
        return cls(values[0], values[1], deadline_s)

    def override(
        self, project: str | None, policy: str | None, deadline_s: float | None
    ) -> Controls:
        return self.validate(
            self.project if project is None else project,
            self.policy if policy is None else policy,
            self.deadline_s if deadline_s is None else deadline_s,
        )

    def headers(self) -> dict[bytes, bytes]:
        headers: dict[bytes, bytes] = {}
        for name, value in (
            ("X-Godwit-Project", self.project),
            ("X-Godwit-Policy", self.policy),
            ("X-Godwit-Deadline", self.deadline_s),
        ):
            if value is not None:
                headers[name.encode("ascii")] = str(value).encode("utf-8")
        return headers
