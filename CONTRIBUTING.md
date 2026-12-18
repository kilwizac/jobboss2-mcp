# Contributing

## Setup

Use Go 1.26 or newer and [golangci-lint](https://golangci-lint.run/) v2.

```sh
go test -race ./...
go vet ./...
golangci-lint run
```

## Changes

- Keep credentials and customer data out of tests, fixtures, issues, and commits.
- Add tests for behavior changes.
- Keep write operations gated by `JOBBOSS2_ALLOW_WRITES`.
- Do not add automatic retries for POST or PATCH requests without a documented idempotency contract.
- Run `go run ./cmd/sync-openapi` only when updating the API catalog, then review the generated diff.

Open a focused pull request and explain any user-visible MCP tool or configuration changes.
