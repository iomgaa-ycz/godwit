NPM ?= npm
GO ?= go

REPORT ?= $(GODWIT_SDK_REPORT)

NODE_TS = node --experimental-strip-types --disable-warning=ExperimentalWarning
REPORTERS = --test-reporter=dot --test-reporter-destination=stdout \
	$(if $(REPORT),--test-reporter=./test/parity-reporter.ts --test-reporter-destination="$(REPORT)")

.PHONY: check gen build install

# Install scripts of dependencies never run.
install:
	$(NPM) ci --ignore-scripts --no-audit --no-fund

# An old report must not survive a run that fails before the tests.
check:
	$(if $(REPORT),rm -f -- "$(REPORT)")
	$(MAKE) --no-print-directory install
	$(NPM) run --silent gen -- --check
	$(NPM) run --silent build
	$(NPM) run --silent typecheck
	$(NPM) run --silent lint
	GO="$(GO)" $(NODE_TS) --test $(REPORTERS) 'test/*.test.ts'

gen: install
	$(NPM) run --silent gen

build: install
	$(NPM) run --silent build
