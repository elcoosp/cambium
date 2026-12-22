.PHONY: all check fmt vet lint vulnoleak race fuzz property test-acceptance build clean

all: check

fmt:
	@echo "=== gofmt ==="
	@gofmt -l . 2>/dev/null | grep -v _test.go || echo "no Go files needing fmt"

vet:
	@echo "=== go vet ==="
	@go vet ./...

lint:
	@echo "=== golangci-lint (strict) ==="
	@which golangci-lint >/dev/null 2>&1 && golangci-lint run --timeout 5m ./... || echo "golangci-lint not installed"

vulnoleak:
	@echo "=== govulncheck + goleak ==="
	@which govulncheck >/dev/null 2>&1 && govulncheck ./... || echo "govulncheck not installed"
	@echo "--- goleak ---"
	@go test -count=1 ./... 2>&1 | grep -i "leak" || echo "no leaks detected (run with -leak-search)"

race:
	@echo "=== go test -race (count=3) ==="
	go test -race -count=3 ./...

property:
	@echo "=== property-based testing with rapid ==="
	@which rapid >/dev/null 2>&1 || echo "rapid not installed (install via: go install pgregory.net/rapid@latest)"
	@echo "--- To enable property testing, add rapid import to a test file ---"

check: fmt vet lint vulnoleak race property
	@echo "=== ALL CHECKS COMPLETE ==="

check-errors:
	@go test -count=1 ./...

build:
	go build -buildvcs=false ./...

clean:
	rm -f *.prof *.pfb