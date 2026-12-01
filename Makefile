.PHONY: test lint audit fmt

GOTOOL = go tool -modfile=tools/tools.mod
MIN_GO = $(shell go list -m -f '{{.GoVersion}}')

test:
	go test -v -race ./...

lint:
	go vet ./...
	$(GOTOOL) staticcheck ./...

audit:
	GOTOOLCHAIN=go$(MIN_GO) $(GOTOOL) govulncheck ./...

fmt:
	$(GOTOOL) goimports -l -w .
