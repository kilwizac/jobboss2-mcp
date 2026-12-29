# JobBOSS2 MCP server

An unofficial [Model Context Protocol](https://modelcontextprotocol.io/) server for the
[JobBOSS² Public API](https://integrations.ecimanufacturing.com/api.html?family=jb2).

The server targets JobBOSS² API v2, which ECI recommends for agents. It covers all 236 operations in
ECI's v2 OpenAPI document, groups 223 of them into focused tools, and keeps 13 partly documented APS
and ShopView operations behind an explicit opt-in.

## Requirements

- Go 1.26 or newer to build from source
- A JobBOSS² Integration Engine API user

## Install

Install the `jobboss2-mcp` binary into `$(go env GOPATH)/bin`:

```sh
go install github.com/kilwizac/jobboss2-mcp/cmd/jobboss2-mcp@latest
```

Or build it from a checkout:

```sh
go build -o jobboss2-mcp ./cmd/jobboss2-mcp
```

The binary has no runtime dependencies. Cross-compile for another platform by setting `GOOS` and
`GOARCH`, for example `GOOS=windows GOARCH=amd64 go build ./cmd/jobboss2-mcp`.

## Authentication

Client credentials are the preferred setup. The server obtains tokens from ECI's documented OAuth
2.0 client credentials endpoint, caches them, refreshes before expiration, and retries one read
request after a `401` response. Writes are never replayed automatically.

```env
JOBBOSS2_CLIENT_ID=your-client-id
JOBBOSS2_CLIENT_SECRET=your-client-secret
```

A pre-issued access token also works, but the server cannot refresh it:

```env
JOBBOSS2_ACCESS_TOKEN=your-access-token
```

Do not set both authentication methods.

## MCP client configuration

Point an MCP client at the binary. Use an absolute path.

```json
{
  "mcpServers": {
    "jobboss2": {
      "command": "C:\\absolute\\path\\to\\jobboss2-mcp.exe",
      "env": {
        "JOBBOSS2_CLIENT_ID": "your-client-id",
        "JOBBOSS2_CLIENT_SECRET": "your-client-secret"
      }
    }
  }
}
```

The server speaks MCP over stdio and exits when the client closes its input or sends `SIGINT` or
`SIGTERM`.

## Tools

| Tool                                | Purpose                                                           | Access          |
| ----------------------------------- | ----------------------------------------------------------------- | --------------- |
| `jobboss2_describe_resource`        | List resources, views, and actions, or inspect keys and schemas   | Read-only       |
| `jobboss2_list`                     | List records with fields, filters, sorting, and paging            | Read-only       |
| `jobboss2_get`                      | Get one record using its documented path keys                     | Read-only       |
| `jobboss2_create`                   | Create a record after OpenAPI request validation                  | Write opt-in    |
| `jobboss2_update`                   | Patch a record after OpenAPI request validation                   | Write opt-in    |
| `jobboss2_delete`                   | Delete an order, quote, estimate, invoice, line, step, or BOM row | Write opt-in    |
| `jobboss2_run_action`               | Copy, process, unprocess, ship, or bulk-update quote lines        | Write opt-in    |
| `jobboss2_get_view`                 | Get rollups, snapshots, worklists, capabilities, and calendar     | Read-only       |
| `jobboss2_list_documents`           | List documents attached to a record                               | Read-only       |
| `jobboss2_attach_document`          | Link a repository document or upload a new file to a record       | Write opt-in    |
| `jobboss2_detach_document`          | Remove a document link from a record                              | Write opt-in    |
| `jobboss2_issuing_materials_lookup` | List bins, jobs, or routing steps                                 | Read-only       |
| `jobboss2_transfer_stock_to_job`    | Transfer stock and update related job records                     | Write opt-in    |
| `jobboss2_create_report`            | Submit a report request                                           | Write opt-in    |
| `jobboss2_get_report`               | Retrieve a report by request ID                                   | Read-only       |
| `jobboss2_undocumented_request`     | Call underspecified APS or ShopView paths                         | Separate opt-in |

Call `jobboss2_describe_resource` before writes. This server assigns stable snake-case resource names
from the API tags and names views and actions by their path below `/api/v2/`, such as
`orders/backlog-summary` or `quotes/{quoteNumber}/copy`. When a tag has two operations of the same
kind, the second resource takes a key suffix, such as `routings_by_unique_id` for routing steps
addressed by `uniqueID`.

## Views

Views are ECI's agent-helper endpoints. They answer common questions in one call, so prefer them to
paging list tools for counts, rankings, and totals:

```json
{
  "view": "orders/backlog-summary",
  "query": { "groupBy": "customer", "take": 25 }
}
```

Pass path keys in `keys`, for example `{ "jobNumber": "1234" }` for `jobs/{jobNumber}/snapshot`, and
only the query parameters the view documents in `query`; `jobboss2_describe_resource` lists each
parameter's allowed values, default, and range. Call `me/capabilities` once per session to
see which areas the API user can read and write, and `me/calendar-context` before building a
relative date window: JobBOSS² year-to-date is fiscal, and the shop's today can differ from the UTC
date. Many views need a specific JobBOSS² report privilege. A `403` error's `Reason` says why the call
was denied, and `RequiredPrivilege` names a missing privilege.

## Filters and paging

List tools use ECI's documented filter syntax. Supply a filter map instead of building a query
string:

```json
{
  "resource": "customers",
  "fields": ["customerCode", "customerDescription", "lastModDate"],
  "filters": {
    "customerCode[in]": ["ACME", "ECI"],
    "lastModDate[gte]": "2026-01-01"
  },
  "sort": ["+customerCode"],
  "skip": 0,
  "take": 50
}
```

Supported operators are `eq`, `ne`, `gte`, `lte`, `gt`, `lt`, `in`, `notin`, `null`, `cont`
(contains), `ncont` (does not contain), `sw` (starts with), and `ew` (ends with). Arrays are
serialized as pipe-separated values for `in` and `notin`. List calls are capped at 200 records; page
with `skip` and `take` while the response's `HasMore` is `true`. Set `includeTotalCount` to also get
`TotalCount`, which costs JobBOSS² an extra count query.

The server rejects `revisedDate[null]` because ECI documents that expression as causing a server
error.

## Write access

Create, update, delete, record actions, document attach and detach, report creation, stock transfer,
and undocumented POST calls are disabled by default. Enable them only for MCP clients you trust:

```env
JOBBOSS2_ALLOW_WRITES=true
```

`jobboss2_transfer_stock_to_job` changes bin quantities and can create job materials, inventory
transactions, and job requirements. Processing a packing list runs JobBOSS² inventory and order
processing; ECI documents that the public API never syncs it to QuickBooks or Xero. The API does not
document idempotency for these calls, so the server never retries a write automatically.

`jobboss2_attach_document` takes either a `repositoryId` for a file already in the JobBOSS² document
repository or a `file` object with `fileName`, base64-encoded `base64`, and an optional
`contentType`. Uploads may set `folderId` from the `repository-folders` view.

## Undocumented operations

The OpenAPI document includes 13 APS and ShopView operations that serve ECI's own scheduling and
shop-floor screens and are only partly documented. They are omitted from the default tool list; ECI
recommends the `jobs` and `job-exceptions` views for job lists and counts. To expose
`jobboss2_undocumented_request`:

```env
JOBBOSS2_ENABLE_UNDOCUMENTED=true
```

POST calls through this tool also require `JOBBOSS2_ALLOW_WRITES=true`.

## Configuration

| Variable                       | Default                       | Description                                |
| ------------------------------ | ----------------------------- | ------------------------------------------ |
| `JOBBOSS2_CLIENT_ID`           |                               | Integration Engine API user client ID      |
| `JOBBOSS2_CLIENT_SECRET`       |                               | Integration Engine API user client secret  |
| `JOBBOSS2_ACCESS_TOKEN`        |                               | Static bearer token alternative            |
| `JOBBOSS2_BASE_URL`            | ECI production API            | JobBOSS² API origin                        |
| `JOBBOSS2_TOKEN_URL`           | ECI production token endpoint | OAuth token URL                            |
| `JOBBOSS2_REQUEST_TIMEOUT_MS`  | `30000`                       | Per-request timeout from 100 to 300000 ms  |
| `JOBBOSS2_ALLOW_WRITES`        | `false`                       | Enable POST, PATCH, and DELETE tools       |
| `JOBBOSS2_ENABLE_UNDOCUMENTED` | `false`                       | Register the underspecified operation tool |

Custom URLs must use HTTPS. Plain HTTP is accepted only for localhost development.

## API behavior

- JobBOSS² API v2 accepts and returns dates in UTC. Request bodies accept `yyyy-MM-ddTHH:mm:ss` with
  an optional `Z` or an offset such as `+02:00`, `yyyy-MM-dd HH:mm:ss` with an optional `Z`, and
  `yyyy-MM-dd`. ECI rejects fractional seconds, so the server does too. View `fromDate`, `toDate`,
  and `asOf` parameters are shop calendar dates.
- Most list endpoints return a default field set. Pass `fields` to choose exact fields.
- Quote and quote-line-item currency pairs accept either the company-currency field or the foreign
  field on POST/PATCH, not both. ECI calculates the other value.
- Report request and response shapes are absent from the current OpenAPI document.
- The server retries only one read after a `401` when it owns refreshable client credentials. It
  never retries writes, other API errors, or network failures.

## Development

```sh
go run ./cmd/jobboss2-mcp
go vet ./...
go test -race ./...
golangci-lint run
```

| Path                    | Purpose                                                      |
| ----------------------- | ------------------------------------------------------------ |
| `cmd/jobboss2-mcp`      | stdio entry point                                            |
| `cmd/sync-openapi`      | catalog generator                                            |
| `internal/server`       | MCP tools, argument schemas, and list query serialization    |
| `internal/jobboss2`     | API client, token providers, and request body validation     |
| `internal/schema`       | JSON Schema validator that follows Ajv's rules and messages  |
| `internal/catalog`      | embedded `catalog.json` and lookups                          |
| `internal/config`       | environment configuration                                    |
| `internal/jsonvalue`    | order-preserving JSON values with JavaScript serialization   |

The server is built on the official [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk).
Request bodies are checked against ECI's OpenAPI schemas by `internal/schema`, which reports the same
errors in the same order as Ajv did in the earlier TypeScript implementation, except that
`date-time` follows ECI's documented formats. `internal/jobboss2/testdata/ajv-request-bodies.json`
holds the recorded Ajv results that the tests compare against.

### Update the API catalog

```sh
go run ./cmd/sync-openapi
go test ./...
```

`sync-openapi` fetches ECI's live API v2 OpenAPI document and writes `internal/catalog/catalog.json`,
which is embedded in the binary. Pass `-input file.json` to read a saved document instead. The
generator keeps route metadata and JSON request schemas, but drops changing examples and the rest of
the full specification. It fails when a new operation does not fit the resource, view, action, or
document groups; when ECI puts two lists under one tag, name the second in `tagOverrides`. The tests
fail when a request schema uses a JSON Schema keyword the validator does not enforce. Review API
changes before committing the generated file.

## Security

Keep JobBOSS² credentials in the MCP client's environment configuration. Do not put them in this
repository or pass them as tool arguments. See [SECURITY.md](SECURITY.md) for vulnerability reports.

## Disclaimer

This project is not affiliated with or endorsed by ECI Software Solutions. JobBOSS and JobBOSS² are
marks of their respective owner. The API documentation remains the authority for JobBOSS² behavior.

## License

[MIT](LICENSE)
