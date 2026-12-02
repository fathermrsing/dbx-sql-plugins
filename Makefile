# Examples: make test; make build DBX_TARGET=darwin-arm64
GO ?= go
NODE ?= node
DBX_TARGET ?=

.PHONY: test test-agent test-deadlock build build-agent build-deadlock

test: test-agent test-deadlock

test-agent:
	cd dbx-sql-agent/backend && $(GO) test -race ./... && $(GO) vet ./...
	$(NODE) --check dbx-sql-agent/ui/app.js
	$(NODE) dbx-sql-agent/scripts/protocol-smoke.mjs

test-deadlock:
	cd dbx-sql-deadlock/backend && $(GO) test -race ./... && $(GO) vet ./...
	$(NODE) --check dbx-sql-deadlock/ui/app.js
	$(NODE) dbx-sql-deadlock/scripts/protocol-smoke.mjs

build: build-agent build-deadlock

build-agent:
	$(NODE) dbx-sql-agent/scripts/build.mjs $(DBX_TARGET)

build-deadlock:
	$(NODE) dbx-sql-deadlock/scripts/build.mjs $(DBX_TARGET)
