.PHONY: all check fmt fmt-fix vet lint test vuln build demo eval calibrate calibrate-smoke simtoreal perf-gate apidocs apidocs-check claims clean

all: check

fmt:
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed:"; gofmt -l .; exit 1; }

fmt-fix:
	gofmt -w .

vet:
	go vet ./...

lint:
	golangci-lint run --timeout 5m ./...

test:
	go test -race -count=2 ./...

vuln:
	govulncheck ./...

build:
	go build ./...

demo:
	go run ./cmd/demo

eval:
	go run ./tools/sweep
	go run ./tools/figures

calibrate:
	go run ./tools/calibrate -mode full -ledger bench/ledger.jsonl

calibrate-smoke:
	@tmp=$$(mktemp -d); go run ./tools/calibrate -mode smoke -out $$tmp/slowdown.json -raw $$tmp/slowdown.txt; rm -rf $$tmp

simtoreal:
	go run ./tools/simtoreal

perf-gate:
	go test -count=1 -run '^(TestPlaceZeroAllocs|TestPlaceLatencyOpenLoop|TestIntegrationPlacementSLO)$$' -v ./pkg/cambium/v1/placement/

check: fmt vet lint test vuln claims apidocs-check

claims:
	go run ./tools/claims

apidocs:
	go run ./tools/apidocs

apidocs-check:
	go run ./tools/apidocs -check

clean:
	rm -f *.prof *.pfb
