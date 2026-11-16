.PHONY: test lint fmt

GOTOOL = go tool -modfile=tools/tools.mod

test:
	go test -v -race ./...

lint:
	go vet ./...
	$(GOTOOL) staticcheck ./...
	$(GOTOOL) gosec -quiet ./...

fmt:
	$(GOTOOL) goimports -l -w .
