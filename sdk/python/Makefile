PYTHON ?= python3

REPORT ?=

.PHONY: check build
check:
	$(if $(REPORT),rm -f -- "$(REPORT)")
	$(PYTHON) -m ruff format --check src tests
	$(PYTHON) -m ruff check src tests
	$(PYTHON) -m mypy src tests
	$(PYTHON) ../../tools/commentcheck/check-py.py
	GODWIT_SDK_REPORT="$(REPORT)" PYTEST_DISABLE_PLUGIN_AUTOLOAD=1 $(PYTHON) -m pytest -p pytest_asyncio.plugin

build:
	$(PYTHON) -m build --no-isolation
