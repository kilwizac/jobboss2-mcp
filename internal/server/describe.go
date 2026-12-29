package server

import (
	"github.com/kilwizac/jobboss2-mcp/internal/catalog"
	"github.com/kilwizac/jobboss2-mcp/internal/jobboss2"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

func operationDescription(operation *catalog.Operation) (*jsonvalue.Object, error) {
	pathParameters := make([]any, len(operation.PathParameters))
	for i, name := range operation.PathParameters {
		pathParameters[i] = name
	}
	queryParameters := make([]any, len(operation.QueryParameters))
	for i, parameter := range operation.QueryParameters {
		described := object(
			"description", parameter.Description,
			"name", parameter.Name,
			"required", parameter.Required,
			"type", parameter.Type,
		)
		if parameter.Default != nil {
			described.Set("default", parameter.Default)
		}
		if parameter.Enum != nil {
			described.Set("enum", parameter.Enum)
		}
		if parameter.Maximum != nil {
			described.Set("maximum", *parameter.Maximum)
		}
		if parameter.Minimum != nil {
			described.Set("minimum", *parameter.Minimum)
		}
		queryParameters[i] = described
	}
	var requestContentType any
	if operation.RequestContentType != nil {
		requestContentType = *operation.RequestContentType
	}
	var requestSchema any
	if operation.HasRequestSchema() {
		var err error
		if requestSchema, err = jsonvalue.Parse(operation.RequestSchema); err != nil {
			return nil, err
		}
	}
	responseStatuses := make([]any, len(operation.ResponseStatuses))
	for i, status := range operation.ResponseStatuses {
		responseStatuses[i] = float64(status)
	}
	return object(
		"bodyRequired", operation.BodyRequired,
		"description", operation.Description,
		"method", operation.Method,
		"path", operation.Path,
		"pathParameters", pathParameters,
		"queryParameters", queryParameters,
		"requestContentType", requestContentType,
		"requestSchema", requestSchema,
		"responseStatuses", responseStatuses,
		"summary", operation.Summary,
	), nil
}

func describeCatalog(c *catalog.Catalog, args *jsonvalue.Object) (*jsonvalue.Object, error) {
	action := stringArgument(args, "action")
	operationName := stringArgument(args, "operation")
	resourceName := stringArgument(args, "resource")
	view := stringArgument(args, "view")

	selected := 0
	for _, name := range []string{"action", "resource", "view"} {
		if args.Has(name) {
			selected++
		}
	}
	if selected > 1 {
		return nil, jobboss2.NewInputError("Provide only one of resource, action, or view")
	}
	if operationName != "" && resourceName == "" {
		return nil, jobboss2.NewInputError("resource is required when operation is provided")
	}

	if action != "" {
		operation, ok := c.Actions.Get(action)
		if !ok {
			return nil, jobboss2.NewInputError("Unknown action %s", action)
		}
		specification, err := operationDescription(operation)
		if err != nil {
			return nil, err
		}
		return object("action", action, "specification", specification), nil
	}

	if view != "" {
		operation, ok := c.Views.Get(view)
		if !ok {
			return nil, jobboss2.NewInputError("Unknown view %s", view)
		}
		specification, err := operationDescription(operation)
		if err != nil {
			return nil, err
		}
		return object("specification", specification, "view", view), nil
	}

	if resourceName == "" {
		return describeAll(c), nil
	}

	resource, ok := c.Resources.Get(resourceName)
	if !ok {
		return nil, jobboss2.NewInputError("Unknown resource %s", resourceName)
	}

	if operationName != "" {
		operation := resource.Operations.Lookup(operationName)
		if operation == nil {
			return nil, jobboss2.NewInputError("%s does not support %s", resourceName, operationName)
		}
		specification, err := operationDescription(operation)
		if err != nil {
			return nil, err
		}
		return object(
			"name", resourceName,
			"operation", operationName,
			"specification", specification,
			"title", resource.Title,
		), nil
	}

	result := jsonvalue.NewObject()
	if documents, ok := c.Documents.Get(resourceName); ok {
		described := jsonvalue.NewObject()
		for _, name := range catalog.DocumentOperationNames {
			specification, err := operationDescription(documents.Lookup(name))
			if err != nil {
				return nil, err
			}
			described.Set(name, specification)
		}
		result.Set("documents", described)
	}
	operations := jsonvalue.NewObject()
	for _, name := range catalog.ResourceOperationNames {
		if operation := resource.Operations.Lookup(name); operation != nil {
			specification, err := operationDescription(operation)
			if err != nil {
				return nil, err
			}
			operations.Set(name, specification)
		}
	}
	result.Set("name", resourceName)
	result.Set("operations", operations)
	result.Set("title", resource.Title)
	return result, nil
}

func describeAll(c *catalog.Catalog) *jsonvalue.Object {
	summaries := func(operations *catalog.Map[*catalog.Operation]) []any {
		entries := make([]any, 0, operations.Len())
		for _, name := range operations.Names() {
			operation, _ := operations.Get(name)
			entries = append(entries, object("name", name, "summary", operation.Summary))
		}
		return entries
	}
	names := func(values []string) []any {
		entries := make([]any, len(values))
		for i, value := range values {
			entries[i] = value
		}
		return entries
	}

	resources := make([]any, 0, c.Resources.Len())
	for _, name := range c.Resources.Names() {
		resource, _ := c.Resources.Get(name)
		var operations []string
		for _, kind := range catalog.ResourceOperationNames {
			if resource.Operations.Lookup(kind) != nil {
				operations = append(operations, kind)
			}
		}
		entry := object("name", name, "operations", names(operations))
		if _, ok := c.Documents.Get(name); ok {
			entry.Set("documents", true)
		}
		entry.Set("title", resource.Title)
		resources = append(resources, entry)
	}

	return object(
		"actions", summaries(&c.Actions),
		"api", object(
			"openapiVersion", c.API.OpenAPIVersion,
			"serverUrl", c.API.ServerURL,
			"title", c.API.Title,
			"version", c.API.Version,
		),
		"documentationUrl", c.DocumentationURL,
		"issuingMaterialOperations", names(c.IssuingMaterials.Names()),
		"reportOperations", names(c.Reports.Names()),
		"resources", resources,
		"sourceUrl", c.SourceURL,
		"views", summaries(&c.Views),
	)
}
