GO ?= go
# Same compiler as in the workflows, which set this to local.
export GOTOOLCHAIN ?= go$(shell cat .go-version)
DIST := .build/dist

.PHONY: ci-local check fmt-check vet test race fuzz dist server source-exec clean

check: fmt-check vet race

# Everything GitHub CI used to run, for local machines / the lab VM.
ci-local: fmt-check
	python3 -m unittest discover -s tools -p test_ci_targeted.py
	python3 -m unittest discover -s tools -p test_ci_space.py
	python3 -m unittest discover -s scripts -p test_rustfs_qualification.py
	python3 -m unittest discover -s scripts -p test_rocky_bundle_fetch.py
	python3 -m unittest discover -s scripts -p test_appliance_payload.py
	$(GO) test -count=1 ./...
	$(GO) vet ./...
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build ./...
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 $(GO) build ./...
	$(GO) test -race -count=1 ./...

fmt-check:
	@test -z "$$(gofmt -l cmd internal)" || { echo 'Run gofmt on the Go sources.'; exit 1; }

vet:
	$(GO) vet ./...

test:
	$(GO) test -count=1 ./...

race:
	$(GO) test -race -count=1 -coverprofile=coverage.out ./...

fuzz:
	$(GO) test ./internal/cli -run='^$$' -fuzz=FuzzValidateFields -fuzztime=10s -parallel=2
	$(GO) test ./internal/restic -run='^$$' -fuzz=FuzzRestoreDirectory -fuzztime=10s -parallel=2
	$(GO) test ./internal/restic -run='^$$' -fuzz=FuzzCatalogDisplay -fuzztime=10s -parallel=2
	$(GO) test ./internal/restic -run='^$$' -fuzz=FuzzCatalogJournalRecords -fuzztime=10s -parallel=2
	$(GO) test ./internal/restic -run='^$$' -fuzz=FuzzCatalogRetirement -fuzztime=10s -parallel=2
	$(GO) test ./internal/restic -run='^$$' -fuzz=FuzzRestoreCompletionTiming -fuzztime=10s -parallel=2
	$(GO) test ./internal/restic -run='^$$' -fuzz=FuzzRestoreTimingFields -fuzztime=10s -parallel=2

dist:
	@mkdir -p $(DIST)
	@set -eu; for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64; do \
		os=$${target%/*}; arch=$${target#*/}; ext=; \
		if [ "$$os" = windows ]; then ext=.exe; fi; \
		for component in urbackupos-check urbackupos-update; do \
			CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -buildvcs=true -o "$(DIST)/$$component-$$os-$$arch$$ext" ./cmd/$$component; \
		done; \
	done
	@$(GO) version > $(DIST)/BUILDINFO.txt
	@printf '%s\n' 'Development model checker only; no backup appliance or client qualification.' >> $(DIST)/BUILDINFO.txt
	@cd $(DIST) && shasum -a 256 urbackupos-check-* urbackupos-update-* BUILDINFO.txt > SHA256SUMS

clean:
	rm -rf .build

# Kept outside the signed development set until its component contract is expanded.
server:
	@mkdir -p .build
	$(GO) build -trimpath -buildvcs=true -o .build/urbackupos-server ./cmd/urbackupos-server

# Local Linux/amd64 launcher; not part of the signed checker/update set yet.
source-exec:
	@mkdir -p .build
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -buildvcs=true -o .build/urbackupos-source-exec ./cmd/urbackupos-source-exec
