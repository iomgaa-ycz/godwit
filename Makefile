GO ?= go

MAKEFLAGS += --no-print-directory

GOLANGCI_LINT_VERSION := v2.15.0
GOLANGCI_LINT := bin/golangci-lint

GOLANGCI_LINT_STAMP := bin/.golangci-lint-$(GOLANGCI_LINT_VERSION)

GO_FILES = $$(git ls-files -co --exclude-standard --deduplicate -- '*.go' | while read -r f; do [ -f "$$f" ] && echo "$$f"; done)

.PHONY: fmt fmt-check vet lint comment-check test perf-check soak vuln check tools install-hooks web-check sdk-check sdk-gen verify-demo

fmt:
	$(GO) tool gofumpt -w $(GO_FILES)
	$(GO) tool goimports -w $(GO_FILES)

fmt-check:
	@out=$$($(GO) tool gofumpt -l $(GO_FILES)) || exit 1; \
	if [ -n "$$out" ]; then echo "gofumpt would reformat (run make fmt):"; echo "$$out"; exit 1; fi
	@out=$$($(GO) tool goimports -l $(GO_FILES)) || exit 1; \
	if [ -n "$$out" ]; then echo "goimports would reformat (run make fmt):"; echo "$$out"; exit 1; fi

vet:
	$(GO) vet ./...

lint: $(GOLANGCI_LINT_STAMP)
	$(GOLANGCI_LINT) run

comment-check:
	$(GO) run ./tools/commentcheck

TEST_MEM_MAX ?= 8G
TEST_SCOPE = systemd-run --user --scope -q -p MemoryMax=$(TEST_MEM_MAX) -p MemorySwapMax=0

test:
	@if $(TEST_SCOPE) true >/dev/null; then \
		$(TEST_SCOPE) $(GO) test -race ./...; \
	else \
		echo "no usable systemd-run on this machine: tests run without a memory limit"; \
		$(GO) test -race ./...; \
	fi

perf-check:
	@if $(TEST_SCOPE) true >/dev/null; then \
		out=$$($(TEST_SCOPE) $(GO) test -count=1 -timeout 3m -failfast -v ./internal/e2e/perf/ 2>&1); rc=$$?; \
	else \
		echo "no usable systemd-run on this machine: tests run without a memory limit"; \
		out=$$($(GO) test -count=1 -timeout 3m -failfast -v ./internal/e2e/perf/ 2>&1); rc=$$?; \
	fi; \
	printf '%s\n' "$$out"; \
	if [ $$rc -ne 0 ]; then \
		echo "perf-check failed; the failing lines again:"; \
		printf '%s\n' "$$out" | grep -E -- '--- FAIL|running tests:|_test\.go:[0-9]+: .*(ceiling|want|not answered|dropped nothing)' | tail -n 15; \
	fi; \
	exit $$rc

soak:
	@if $(TEST_SCOPE) true >/dev/null; then \
		$(TEST_SCOPE) $(GO) test -tags soak -count=1 -timeout 0 -v -run TestSoakStaysFlat ./internal/e2e/perf/; \
	else \
		echo "no usable systemd-run on this machine: tests run without a memory limit"; \
		$(GO) test -tags soak -count=1 -timeout 0 -v -run TestSoakStaysFlat ./internal/e2e/perf/; \
	fi

VERIFY_GATEWAY_CPUS ?=
VERIFY_HARNESS_CPUS ?=
VERIFY_NS = $(if $(VERIFY_HARNESS_CPUS),taskset -c $(VERIFY_HARNESS_CPUS) )unshare -rn sh -c 'ip link set lo up && exec "$$0" "$$@"'
verify-demo:
	@d=$$(mktemp -d "$${TMPDIR:-/tmp}/godwit-verify.XXXXXX") || exit 1; \
	$(GO) build -o "$$d/godwit" ./cmd/godwit && $(GO) build -o "$$d/godwit-verify" ./tools/verify/cmd/godwit-verify || exit 1; \
	rc=0; for s in demo controls stall; do \
		for i in chat messages responses; do \
			$(VERIFY_NS) "$$d/godwit-verify" run -scene $$s -ingress $$i -godwit "$$d/godwit" $(if $(VERIFY_GATEWAY_CPUS),-gateway-cpus $(VERIFY_GATEWAY_CPUS)) -out "$$d/$$s-$$i" || rc=1; \
		done; \
		"$$d/godwit-verify" parity -out "$$d/parity-$$s.md" "$$d/$$s-chat" "$$d/$$s-messages" "$$d/$$s-responses" || rc=1; \
	done; \
	echo "verify-demo output: $$d"; exit $$rc

vuln:
	$(GO) tool govulncheck ./...

WEB_NODE ?= node
WEB_NPM ?= npm

web-check: $(GOLANGCI_LINT_STAMP)
	$(WEB_NPM) --prefix web ci
	$(WEB_NPM) --prefix web run gen:types
	$(WEB_NPM) --prefix web run typecheck
	$(WEB_NPM) --prefix web run lint
	$(WEB_NODE) tools/commentcheck/check-ts.mjs --web
	COMMENTCHECK_REQUIRE_TS_COMPILER=1 $(GO) test -count=1 -run '^TestTypeScriptCompilerAgrees/web$$' ./tools/commentcheck
	$(WEB_NPM) --prefix web run test
	$(WEB_NPM) --prefix web run build
	$(GOLANGCI_LINT) run --build-tags console ./web/...

SDK_LANGUAGES := python go js

sdk-gen:
	$(MAKE) -C sdk/go gen GO="$(GO)"
	$(MAKE) -C sdk/js gen

sdk-check:
	@d=$$(mktemp -d "$${TMPDIR:-/tmp}/godwit-sdk.XXXXXX") || exit 1; \
	for l in $(SDK_LANGUAGES); do \
		$(MAKE) -C "sdk/$$l" check GO="$(GO)" REPORT="$$d/$$l.json" || exit 1; \
	done; \
	echo "sdk-check reports: $$d"; \
	$(GO) run ./tools/sdkparity api $(foreach l,$(SDK_LANGUAGES),"$$d/$(l).json")

check:
	$(MAKE) fmt-check
	$(MAKE) vet
	$(MAKE) lint
	$(MAKE) comment-check
	$(MAKE) test
	$(MAKE) perf-check
	$(MAKE) vuln
	@v=$$($(WEB_NODE) --version 2>/dev/null); n=$$($(WEB_NPM) --version 2>/dev/null); \
	if printf '%s\n%s\n' "$$v" "$$n" | awk 'NR == 1 { if ($$0 !~ /^v?[0-9]+\.[0-9]+\.[0-9]+$$/) { bad = 1; next } gsub(/^v/, ""); split($$0, a, "."); if (length(a[1]) > 4 || length(a[2]) > 4 || length(a[3]) > 4) { bad = 1; next } if (a[1] + 0 < 22 || (a[1] + 0 == 22 && a[2] + 0 < 12)) bad = 1; next } NR == 2 { if ($$0 !~ /^[0-9]+\.[0-9]+\.[0-9]+$$/) { bad = 1; next } split($$0, a, "."); if (length(a[1]) > 4 || length(a[2]) > 4 || length(a[3]) > 4) { bad = 1; next } if (a[1] + 0 < 10 || (a[1] + 0 == 10 && a[2] + 0 < 9)) bad = 1; next } { bad = 1 } END { exit (NR != 2 || bad) ? 1 : 0 }'; then \
		$(MAKE) web-check; \
	else \
		echo "no node 22.12 or newer with npm 10.9 or newer on this machine: the console frontend check is skipped"; \
	fi

tools: $(GOLANGCI_LINT_STAMP)

GOLANGCI_LINT_INSTALLER := bin/golangci-lint-install.sh

$(GOLANGCI_LINT_STAMP):
	@mkdir -p bin
	rm -f bin/.golangci-lint-* $(GOLANGCI_LINT_INSTALLER)
	curl -sSfL -o $(GOLANGCI_LINT_INSTALLER) https://raw.githubusercontent.com/golangci/golangci-lint/$(GOLANGCI_LINT_VERSION)/install.sh
	sh $(GOLANGCI_LINT_INSTALLER) -b bin $(GOLANGCI_LINT_VERSION)
	rm -f $(GOLANGCI_LINT_INSTALLER)
	@out=$$($(GOLANGCI_LINT) version) || exit 1; \
	case "$$out" in *" version $(GOLANGCI_LINT_VERSION:v%=%) "*) ;; \
	*) echo "$(GOLANGCI_LINT) reports \"$$out\", not $(GOLANGCI_LINT_VERSION)"; exit 1 ;; esac
	@touch $@

install-hooks:
	git config core.hooksPath .githooks
	@echo "Git hooks installed (core.hooksPath=.githooks)."
