GO ?= go
REPORT ?=
CONTRACT := ../../api/admin/openapi.yaml
LIMIT := $(shell systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 true 2>/dev/null && echo systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0)

.PHONY: check gen

check:
	$(if $(REPORT),rm -f -- "$(REPORT)")
	$(GO) vet ./...
	cd internal/tools && $(GO) vet ./...
	(cd ../.. && $(GO) run ./tools/commentcheck sdk/go)
	$(if $(LIMIT),,@echo "sdk/go: systemd-run is not available; the tests run without the 8 GiB memory limit")
	GO="$(GO)" GODWIT_SDK_REPORT="$(abspath $(REPORT))" $(LIMIT) $(GO) test -race -count=1 ./...

gen:
	cd internal/tools && $(GO) run . generate ../../$(CONTRACT) ../../types.gen.go
