# Changelog

This project follows [Semantic Versioning](https://semver.org/).

## Unreleased

- Rewrite the server in Go on the official MCP Go SDK. It ships as a single `jobboss2-mcp` binary
  installed with `go install` instead of a Node.js package. Tools, environment variables, write
  gating, token refresh, and request validation are unchanged.
- Report invalid tool arguments as `invalid_input` tool errors with JSON pointer paths.
- Reject a `body` for undocumented GET operations as `invalid_input` instead of a network error.
- Enforce the documented lowercase filter operators, such as `[eq]` and `[in]`, that the tool
  schemas advertise.
- Move to JobBOSS² API v2, ECI's recommended API for agents, and cover all 236 of its operations.
- Add purchase order creation, single attendance ticket details, and the AP check detail, AP invoice
  misc job cost, and user transaction resources.
- Require `vendorCode` and each detail's `invoiceNumber` for AP checks, and `customerCode` and
  `checkNumber` for cash receipts, as ECI's schemas now do.
- Accept every date format ECI documents in request bodies, including `yyyy-MM-dd`, and reject
  fractional seconds, which the API answers with `400`.
- Include allowed values, defaults, and ranges of query parameters in `jobboss2_describe_resource`.
- Add `jobboss2_get_view` for ECI's agent-helper rollups, snapshots, worklists, capabilities, and
  calendar context.
- Add `jobboss2_delete`, `jobboss2_run_action`, and document list, attach, and detach tools. Writes
  stay behind `JOBBOSS2_ALLOW_WRITES`.
- Add the `cont`, `ncont`, `sw`, and `ew` filter operators and the `includeTotalCount` list option.
- Add the Online resource and routing-step updates by `uniqueID`.
- Remove the OAuth exchange operation, which API v2 does not include.

## 0.1.0

- Add OAuth client credentials and static token authentication.
- Add MCP tools for JobBOSS² resource discovery, reads, writes, issuing materials, and reports.
- Add OpenAPI request validation and a deterministic catalog generator.
- Gate writes and underspecified operations behind separate environment flags.
