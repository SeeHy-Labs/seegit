set shell := ["bash", "-euo", "pipefail", "-c"]

bin := "seegit"
cmd_pkg := "./cmd/seegit"

# Run the CLI with optional arguments (e.g., `just run -- ls owner/repo`)
run *ARGS:
    go run {{cmd_pkg}} {{ARGS}}

# Build the local binary into ./bin/
build:
    mkdir -p bin
    go build -trimpath -o bin/{{bin}} {{cmd_pkg}}

# Run all unit and integration tests
test:
    go test ./...

# Run all tests with the Go race detector enabled
test-race:
    go test -race ./...

# Run static analysis via go vet
vet:
    go vet ./...

# Format all Go source files
fmt:
    gofmt -s -w .

# Run golangci-lint (requires golangci-lint on PATH)
lint:
    golangci-lint run ./...

# Run Go vulnerability scanner (requires govulncheck on PATH)
vuln:
    govulncheck ./...

# Dry-run GoReleaser packaging without publishing (requires goreleaser on PATH)
release-dry-run:
    goreleaser release --snapshot --clean
