import ast
import io
import json
import re
import subprocess
import sys
import tokenize
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
BASELINE = "tools/commentcheck/external_baseline.json"
SKIPPED = "reference/"
TYPE_CHECKED = ("sdk/python/src/", "sdk/python/tests/")
OVERLOOKED = re.compile(r"(?:^|/)(?:\.|(?:node_modules|site-packages|__pycache__)/)")
LANGUAGES = {"css", "dockerfile", "go", "html", "makefile", "py", "shell", "ts"}

SHEBANG = re.compile(r"#! ?(/[A-Za-z0-9_./-]+)((?: [A-Za-z0-9_.=/-]+){0,3})")
TYPE_IGNORE = re.compile(r"# type: ignore\[([^\]]+)\]")
MYPY_ERROR_CODES = """
abstract annotation-unchecked arg-type assert-type assignment attr-defined await-not-async call-arg
call-overload comparison-overlap deprecated dict-item empty-body exhaustive-match exit-return explicit-any
explicit-override func-returns-value has-type ignore-without-code import import-not-found import-untyped index
list-item literal-required maybe-unrecognized-str-typeform metaclass method-assign misc mutable-override
name-defined name-match narrowed-type-not-subtype no-any-return no-any-unimported no-overload-impl no-redef
no-untyped-call no-untyped-def operator overload-cannot-match overload-overlap override possibly-undefined
prop-decorator redundant-cast redundant-expr redundant-self return return-value safe-super str-bytes-safe
str-format syntax top-level-await truthy-bool truthy-function truthy-iterable type-abstract type-arg type-var
typeddict-item typeddict-readonly-mutated typeddict-unknown-key unimported-reveal union-attr unreachable
untyped-decorator unused-awaitable unused-coroutine used-before-def valid-newtype valid-type
var-annotated
"""
EXTERNAL = re.compile(r"# EXTERNAL: (.*)")
PRIVATE_REFERENCE = re.compile(r"(?:^|[^a-z])(?:adr|task)s?[^a-z0-9]*\d", re.IGNORECASE)
PENDING_WORK = re.compile(
    r"(?:^|[^a-z])(?:todo|fixme|(?:to[^a-z0-9\s]do|hack|xxx)s?(?:$|[^a-z]))",
    re.IGNORECASE,
)
INVISIBLE = {
    *(0x034F, 0x115F, 0x1160, 0x17B4, 0x17B5, 0x180F, 0x2800, 0x3164, 0xFFA0),
    *range(0x180B, 0x180E),
    *range(0xFE00, 0xFE10),
    *range(0xE0100, 0xE01F0),
}

Finding = tuple[str, int, str, str]


class BaselineError(Exception):
    pass


def load_limit() -> int:
    text = (ROOT / BASELINE).read_text(encoding="utf-8")
    document = json.loads(text)
    if json.dumps(document, separators=(",", ":")) != "".join(text.split()):
        raise BaselineError(f"{BASELINE}: a key appears twice or a value is not written plainly")
    if not isinstance(document, dict) or set(document) != {"max_by_language"}:
        raise BaselineError(f"{BASELINE}: expected one object named max_by_language")
    limits = document["max_by_language"]
    if not isinstance(limits, dict):
        raise BaselineError(f"{BASELINE}: max_by_language is not an object")
    for language, limit in limits.items():
        if language not in LANGUAGES:
            raise BaselineError(f"{BASELINE}: unknown language {language!r}")
        if type(limit) is not int or limit < 0:
            raise BaselineError(f"{BASELINE}: invalid limit for {language!r}")
    return limits.get("py", 0)


def is_python(name: str) -> bool:
    path = ROOT / name
    if path.is_symlink() or not path.is_file() or name.startswith(SKIPPED):
        return False
    if "." in path.name or name.startswith(".githooks/"):
        return name.endswith(".py")
    with path.open("rb") as file:
        first = SHEBANG.fullmatch(file.readline().rstrip(b"\n").decode("utf-8", "replace"))
    if first is None:
        return False
    words = [first[1], *first[2].split()]
    if Path(words[0]).name == "env":
        words = [word for word in words[1:] if not word.startswith("-") and "=" not in word]
    return bool(words) and Path(words[0]).name.startswith("python")


def list_files() -> list[str]:
    command = ["git", "ls-files", "-co", "--exclude-standard", "--deduplicate", "-z"]
    listed = subprocess.run(command, cwd=ROOT, check=True, capture_output=True).stdout.decode()
    return [name for name in listed.split("\0") if name and is_python(name)]


def valid_reason(reason: str) -> bool:
    return (
        reason.strip() == reason
        and reason.isprintable()
        and INVISIBLE.isdisjoint(map(ord, reason))
        and any(character.isalpha() for character in reason)
        and PRIVATE_REFERENCE.search(reason) is None
        and PENDING_WORK.search(reason) is None
    )


def is_text(node: ast.AST) -> bool:
    if isinstance(node, ast.Constant):
        return isinstance(node.value, str | bytes)
    return isinstance(node, ast.JoinedStr)


def type_ignore(text: str) -> bool:
    match = TYPE_IGNORE.fullmatch(text)
    return match is not None and set(match[1].split(",")) <= set(MYPY_ERROR_CODES.split())


def type_checked(name: str) -> bool:
    if not name.endswith(".py") or (ROOT / name.removesuffix(".py")).is_dir():
        return False
    return name.startswith(TYPE_CHECKED) and OVERLOOKED.search(name) is None


def check(name: str) -> tuple[list[Finding], list[int]]:
    content = (ROOT / name).read_bytes()
    source_lines = content.split(b"\n")
    findings: list[Finding] = []
    externals: list[int] = []
    for node in ast.walk(ast.parse(content, filename=name)):
        if isinstance(node, ast.Expr) and is_text(node.value):
            message = "remove docstrings and bare string statements"
            findings.append((name, node.value.lineno, "prohibited-docstring", message))
    for token in tokenize.tokenize(io.BytesIO(content).readline):
        if token.type != tokenize.COMMENT:
            continue
        line, column = token.start
        clean = not source_lines[line - 1].endswith(b"\r")
        if clean and line == 1 and column == 0 and SHEBANG.fullmatch(token.string):
            continue
        trailing = type_checked(name) and token.line[:column].strip() != ""
        if clean and trailing and type_ignore(token.string):
            continue
        external = EXTERNAL.fullmatch(token.string)
        if clean and external is not None and valid_reason(external[1]):
            externals.append(line)
        elif "EXTERNAL:" in token.string:
            message = "write one visible line `EXTERNAL: <fact or link>` without ADR/TASK numbers or TODO/FIXME/HACK/XXX"
            findings.append((name, line, "invalid-external", message))
        else:
            findings.append((name, line, "prohibited-comment", "remove all prose comments from code files"))
    return findings, externals


def main() -> int:
    limit = load_limit()
    findings: list[Finding] = []
    externals: list[tuple[str, int]] = []
    for name in list_files():
        found, lines = check(name)
        findings += found
        externals += [(name, line) for line in lines]
    if len(externals) > limit:
        name, line = externals[limit]
        message = (
            f"py has {len(externals)} EXTERNAL comment(s), cap {limit}; "
            "prove the fact with code or a test instead of raising the cap"
        )
        findings.append((name, line, "external-ratchet-exceeded", message))
    if len(externals) < limit:
        message = f"py has {len(externals)} EXTERNAL comment(s), cap {limit}; lower the cap to {len(externals)}"
        findings.append((BASELINE, 1, "external-ratchet-slack", message))
    for name, line, rule, message in sorted(findings):
        print(f"{name}:{line}: {rule}: {message}")
    if findings:
        print(f"check-py: {len(findings)} finding(s)")
    return 1 if findings else 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (BaselineError, OSError, SyntaxError, ValueError, subprocess.CalledProcessError, tokenize.TokenError) as error:
        print(f"check-py: {error}", file=sys.stderr)
        sys.exit(2)
