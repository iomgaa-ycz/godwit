NPM ?= npm
GO ?= go

REPORT ?= $(GODWIT_SDK_REPORT)

NODE_TS = node --experimental-strip-types --disable-warning=ExperimentalWarning
REPORTERS = --test-reporter=dot --test-reporter-destination=stdout \
	$(if $(REPORT),--test-reporter=./test/parity-reporter.ts --test-reporter-destination="$(REPORT)")

.PHONY: check gen build install

install:
	$(NPM) ci --ignore-scripts --no-audit --no-fund

check:
	$(if $(REPORT),rm -f -- "$(REPORT)")
	$(MAKE) --no-print-directory install
	$(NPM) run --silent gen -- --check
	$(NPM) run --silent build
	$(NPM) run --silent typecheck
	$(NPM) run --silent lint
	node ../../tools/commentcheck/check-ts.mjs --sdk-js
	(cd ../.. && COMMENTCHECK_REQUIRE_TS_COMPILER=1 $(GO) test -count=1 -run '^TestTypeScriptCompilerAgrees/sdk/js$$' ./tools/commentcheck)
	GO="$(GO)" $(NODE_TS) --test $(REPORTERS) 'test/*.test.ts'

gen: install
	$(NPM) run --silent gen

build: install
	$(NPM) run --silent build
