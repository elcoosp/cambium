.PHONY: all check fmt fmt-fix vet lint test vuln build clean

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

check: fmt vet lint test vuln

clean:
	rm -f *.prof *.pfb
