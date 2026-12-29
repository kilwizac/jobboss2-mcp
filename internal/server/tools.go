package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kilwizac/jobboss2-mcp/internal/catalog"
	"github.com/kilwizac/jobboss2-mcp/internal/jobboss2"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

func (t *tools) registerResourceTools(server *mcp.Server) {
	c := t.catalog
	t.add(server, &mcp.Tool{
		Name:         "jobboss2_describe_resource",
		Title:        "Describe JobBOSS2 resource",
		Description:  "List JobBOSS2 resources, views, and actions, or inspect one resource, view, or action's paths, keys, query parameters, and request schema. Call this before writes and before views whose query parameters you do not know.",
		Annotations:  readOnlyAnnotations(false),
		OutputSchema: catalogResultSchema,
	}, inputSchema(object(
		"action", enum(c.Actions.Names()),
		"operation", enum(catalog.ResourceOperationNames),
		"resource", enum(c.ResourceNamesWith("")),
		"view", enum(c.Views.Names()),
	)), func(_ context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		result, err := describeCatalog(c, args)
		if err != nil {
			return nil, err
		}
		return jsonvalue.Marshal(object("result", result))
	})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_list",
		Title:        "List JobBOSS2 records",
		Description:  "List a JobBOSS2 resource with documented fields, filters, sorting, and offset paging. Filter keys use field[operator], where operator is eq, ne, gte, lte, gt, lt, in, notin, null, cont, ncont, sw, or ew. Page while HasMore is true; set includeTotalCount only when TotalCount, the number of matching rows, is needed. For counts, rankings, and totals prefer jobboss2_get_view.",
		Annotations:  readOnlyAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(append(listOptionProperties(), "resource", enum(c.ResourceNamesWith("list")))...), "resource"),
		func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
			query, err := buildListQuery(args)
			if err != nil {
				return nil, err
			}
			operation, err := t.resourceOperation(stringArgument(args, "resource"), "list")
			if err != nil {
				return nil, err
			}
			return t.call(ctx, jobboss2.Request{Operation: operation, Query: query})
		})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_get",
		Title:        "Get a JobBOSS2 record",
		Description:  "Get one JobBOSS2 record. Use jobboss2_describe_resource to find the exact key names required by the resource.",
		Annotations:  readOnlyAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"fields", fieldsSchema(),
		"keys", pathParametersSchema(false),
		"resource", enum(c.ResourceNamesWith("get")),
	), "keys", "resource"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		operation, err := t.resourceOperation(stringArgument(args, "resource"), "get")
		if err != nil {
			return nil, err
		}
		return t.call(ctx, jobboss2.Request{
			Operation:      operation,
			PathParameters: objectArgument(args, "keys"),
			Query:          buildFieldsQuery(args),
		})
	})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_create",
		Title:        "Create a JobBOSS2 record",
		Description:  "Create a JobBOSS2 record. Request data is checked against ECI's OpenAPI schema. Use jobboss2_describe_resource first to inspect required parent keys and fields.",
		Annotations:  writeAnnotations(false),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"data", dataSchema(false),
		"parentKeys", pathParametersSchema(true),
		"resource", enum(c.ResourceNamesWith("create")),
	), "data", "resource"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		if err := t.requireWrites(); err != nil {
			return nil, err
		}
		operation, err := t.resourceOperation(stringArgument(args, "resource"), "create")
		if err != nil {
			return nil, err
		}
		return t.send(ctx, operation, objectArgument(args, "parentKeys"), objectArgument(args, "data"))
	})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_update",
		Title:        "Update a JobBOSS2 record",
		Description:  "Patch a JobBOSS2 record. Request data is checked against ECI's OpenAPI schema. Use jobboss2_describe_resource first to inspect key names and writable fields.",
		Annotations:  writeAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"data", dataSchema(false),
		"keys", pathParametersSchema(false),
		"resource", enum(c.ResourceNamesWith("update")),
	), "data", "keys", "resource"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		if err := t.requireWrites(); err != nil {
			return nil, err
		}
		operation, err := t.resourceOperation(stringArgument(args, "resource"), "update")
		if err != nil {
			return nil, err
		}
		return t.send(ctx, operation, objectArgument(args, "keys"), objectArgument(args, "data"))
	})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_delete",
		Title:        "Delete a JobBOSS2 record",
		Description:  "Delete a JobBOSS2 record such as an order, order line item, quote, quote line item, estimate, estimate routing step or material, or AP/AR invoice or invoice line. Use jobboss2_describe_resource to find the exact key names. Confirm with the user first.",
		Annotations:  writeAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"keys", pathParametersSchema(false),
		"resource", enum(c.ResourceNamesWith("delete")),
	), "keys", "resource"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		if err := t.requireWrites(); err != nil {
			return nil, err
		}
		operation, err := t.resourceOperation(stringArgument(args, "resource"), "delete")
		if err != nil {
			return nil, err
		}
		return t.call(ctx, jobboss2.Request{Operation: operation, PathParameters: objectArgument(args, "keys")})
	})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_run_action",
		Title:        "Run a JobBOSS2 record action",
		Description:  "Run a JobBOSS2 record action: copy a quote or AP/AR invoice, create an unprocessed packing list from an order, process or unprocess a packing list, set the status of every quote line, or apply a discount percent to every quote line. Request data is checked against ECI's OpenAPI schema; use jobboss2_describe_resource with action first. Actions change JobBOSS2 data and are not safe to retry blindly.",
		Annotations:  writeAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"action", enum(c.Actions.Names()),
		"data", dataSchema(true),
		"keys", pathParametersSchema(false),
	), "action", "keys"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		if err := t.requireWrites(); err != nil {
			return nil, err
		}
		action := stringArgument(args, "action")
		operation, ok := c.Actions.Get(action)
		if !ok {
			return nil, jobboss2.NewInputError("Unknown action %s", action)
		}
		return t.send(ctx, operation, objectArgument(args, "keys"), objectArgument(args, "data"))
	})
}

func (t *tools) registerViewTools(server *mcp.Server) {
	c := t.catalog
	t.add(server, &mcp.Tool{
		Name:         "jobboss2_get_view",
		Title:        "Get a JobBOSS2 view",
		Description:  "Get a JobBOSS2 rollup, snapshot, worklist, or session view from ECI's agent-helper endpoints, such as orders/backlog-summary, jobs/{jobNumber}/snapshot, labor/hours-summary, or me/capabilities. Prefer views to paging list tools for counts, rankings, and totals. Put path keys in keys and the view's documented query parameters in query; jobboss2_describe_resource with view lists them. Many views need a JobBOSS2 report privilege, so do not retry a 403.",
		Annotations:  readOnlyAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"keys", pathParametersSchema(true),
		"query", queryParametersSchema(),
		"view", enum(c.Views.Names()),
	), "view"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		view := stringArgument(args, "view")
		operation, ok := c.Views.Get(view)
		if !ok {
			return nil, jobboss2.NewInputError("Unknown view %s", view)
		}
		query := objectArgument(args, "query")
		if err := assertKnownQueryParameters(operation, query); err != nil {
			return nil, err
		}
		return t.call(ctx, jobboss2.Request{
			Operation:      operation,
			PathParameters: objectArgument(args, "keys"),
			Query:          queryParameters(query),
		})
	})
}

func (t *tools) registerDocumentTools(server *mcp.Server) {
	resources := t.catalog.Documents.Names()

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_list_documents",
		Title:        "List JobBOSS2 record documents",
		Description:  "List the documents attached to an estimate, order line item, quote line item, AR invoice line, or AP invoice. Use jobboss2_describe_resource to find the record's key names.",
		Annotations:  readOnlyAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"keys", pathParametersSchema(false),
		"resource", enum(resources),
	), "keys", "resource"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		operation, err := t.documentOperation(stringArgument(args, "resource"), "list")
		if err != nil {
			return nil, err
		}
		return t.call(ctx, jobboss2.Request{Operation: operation, PathParameters: objectArgument(args, "keys")})
	})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_attach_document",
		Title:        "Attach a JobBOSS2 document",
		Description:  "Attach a document to an estimate, order line item, quote line item, AR invoice line, or AP invoice. Send repositoryId to link a file already in the JobBOSS2 document repository, or file with base64 content to upload a new one, optionally into folderId from the repository-folders view.",
		Annotations:  writeAnnotations(false),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"file", documentFileSchema(),
		"folderId", positiveIntegerSchema(),
		"keys", pathParametersSchema(false),
		"repositoryId", positiveIntegerSchema(),
		"resource", enum(resources),
	), "keys", "resource"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		if err := t.requireWrites(); err != nil {
			return nil, err
		}
		body, err := documentForm(args)
		if err != nil {
			return nil, err
		}
		operation, err := t.documentOperation(stringArgument(args, "resource"), "attach")
		if err != nil {
			return nil, err
		}
		return t.call(ctx, jobboss2.Request{
			Operation:      operation,
			PathParameters: objectArgument(args, "keys"),
			Body:           body,
		})
	})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_detach_document",
		Title:        "Detach a JobBOSS2 document",
		Description:  "Remove a document link from an estimate, order line item, quote line item, AR invoice line, or AP invoice. keys must include the record keys and the document's repositoryId from jobboss2_list_documents.",
		Annotations:  writeAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"keys", pathParametersSchema(false),
		"resource", enum(resources),
	), "keys", "resource"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		if err := t.requireWrites(); err != nil {
			return nil, err
		}
		operation, err := t.documentOperation(stringArgument(args, "resource"), "detach")
		if err != nil {
			return nil, err
		}
		return t.call(ctx, jobboss2.Request{Operation: operation, PathParameters: objectArgument(args, "keys")})
	})
}

func (t *tools) registerIssuingMaterialTools(server *mcp.Server) {
	c := t.catalog
	t.add(server, &mcp.Tool{
		Name:         "jobboss2_issuing_materials_lookup",
		Title:        "Look up issuing materials",
		Description:  "List issuing-material bin locations, job numbers, or routing steps with standard JobBOSS2 filters and paging.",
		Annotations:  readOnlyAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(append(listOptionProperties(), "lookup", enum(c.IssuingMaterialLookupNames()))...), "lookup"),
		func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
			lookup := stringArgument(args, "lookup")
			operation, ok := c.IssuingMaterials.Get(lookup)
			if !ok {
				return nil, jobboss2.NewInputError("Unknown issuing-material lookup %s", lookup)
			}
			query, err := buildListQuery(args)
			if err != nil {
				return nil, err
			}
			return t.call(ctx, jobboss2.Request{Operation: operation, Query: query})
		})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_transfer_stock_to_job",
		Title:        "Transfer stock to a job",
		Description:  "Transfer stock material to a job. This changes bin quantities and can create job materials, inventory transactions, and job requirements. It is not safe to retry blindly.",
		Annotations:  writeAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object("data", dataSchema(false)), "data"),
		func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
			if err := t.requireWrites(); err != nil {
				return nil, err
			}
			operation, ok := c.IssuingMaterials.Get("transfer_stock_to_job")
			if !ok {
				return nil, fmt.Errorf("stock transfer operation is missing from the catalog")
			}
			return t.send(ctx, operation, nil, objectArgument(args, "data"))
		})
}

func (t *tools) registerReportTools(server *mcp.Server) {
	c := t.catalog
	t.add(server, &mcp.Tool{
		Name:         "jobboss2_create_report",
		Title:        "Create a JobBOSS2 report",
		Description:  "Submit a JobBOSS2 report request. ECI's current OpenAPI document does not define this request body's fields or response schema.",
		Annotations:  writeAnnotations(false),
		OutputSchema: apiResultSchema,
	}, inputSchema(object("data", dataSchema(true))), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		if err := t.requireWrites(); err != nil {
			return nil, err
		}
		operation, ok := c.Reports.Get("create")
		if !ok {
			return nil, fmt.Errorf("report create operation is missing from the catalog")
		}
		body, err := t.jsonBody(operation, objectArgument(args, "data"))
		if err != nil {
			return nil, err
		}
		return t.call(ctx, jobboss2.Request{Operation: operation, Body: body})
	})

	t.add(server, &mcp.Tool{
		Name:         "jobboss2_get_report",
		Title:        "Get a JobBOSS2 report",
		Description:  "Get a previously submitted JobBOSS2 report by request ID. ECI's current OpenAPI document does not define the response schema.",
		Annotations:  readOnlyAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object("requestId", object("type", "string", "minLength", 1.0)), "requestId"),
		func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
			operation, ok := c.Reports.Get("get")
			if !ok {
				return nil, fmt.Errorf("report get operation is missing from the catalog")
			}
			return t.call(ctx, jobboss2.Request{
				Operation:      operation,
				PathParameters: object("requestId", stringArgument(args, "requestId")),
			})
		})
}

func (t *tools) registerUndocumentedTool(server *mcp.Server) {
	c := t.catalog
	t.add(server, &mcp.Tool{
		Name:         "jobboss2_undocumented_request",
		Title:        "Call an undocumented JobBOSS2 operation",
		Description:  "Call an ECI APS or ShopView operation. These serve ECI's own scheduling and shop-floor screens and are only partly documented, so prefer the jobs and job-exceptions views from jobboss2_get_view for job lists and counts.",
		Annotations:  writeAnnotations(true),
		OutputSchema: apiResultSchema,
	}, inputSchema(object(
		"body", jsonvalue.NewObject(),
		"operation", enum(c.Undocumented.Names()),
		"pathParameters", pathParametersSchema(true),
		"query", queryParametersSchema(),
	), "operation"), func(ctx context.Context, args *jsonvalue.Object) (json.RawMessage, error) {
		name := stringArgument(args, "operation")
		operation, ok := c.Undocumented.Get(name)
		if !ok {
			return nil, jobboss2.NewInputError("Unknown operation %s", name)
		}
		if operation.Method != http.MethodGet {
			if err := t.requireWrites(); err != nil {
				return nil, err
			}
		}
		query := objectArgument(args, "query")
		if err := assertKnownQueryParameters(operation, query); err != nil {
			return nil, err
		}
		request := jobboss2.Request{
			Operation:      operation,
			PathParameters: objectArgument(args, "pathParameters"),
			Query:          queryParameters(query),
		}
		if body, ok := args.Get("body"); ok {
			if operation.Method == http.MethodGet {
				return nil, jobboss2.NewInputError("body applies only to POST operations")
			}
			if err := t.validator.Validate(operation, body); err != nil {
				return nil, err
			}
			encoded, err := t.jsonBody(operation, body)
			if err != nil {
				return nil, err
			}
			request.Body = encoded
		}
		return t.call(ctx, request)
	})
}

// send validates data against the operation's request schema and sends it as
// the JSON body.
func (t *tools) send(ctx context.Context, operation *catalog.Operation, pathParameters *jsonvalue.Object, data *jsonvalue.Object) (json.RawMessage, error) {
	if err := t.validator.Validate(operation, data); err != nil {
		return nil, err
	}
	body, err := t.jsonBody(operation, data)
	if err != nil {
		return nil, err
	}
	return t.call(ctx, jobboss2.Request{Operation: operation, PathParameters: pathParameters, Body: body})
}

func (t *tools) resourceOperation(resource, kind string) (*catalog.Operation, error) {
	operation := t.catalog.ResourceOperation(resource, kind)
	if operation == nil {
		return nil, fmt.Errorf("catalog operation %s.%s does not exist", resource, kind)
	}
	return operation, nil
}

func (t *tools) documentOperation(resource, kind string) (*catalog.Operation, error) {
	operation := t.catalog.DocumentOperation(resource, kind)
	if operation == nil {
		return nil, fmt.Errorf("catalog document operation %s.%s does not exist", resource, kind)
	}
	return operation, nil
}
