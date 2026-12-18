package jobboss2

import (
	"fmt"
	"strings"
	"sync"

	"github.com/kilwizac/jobboss2-mcp/internal/catalog"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
	"github.com/kilwizac/jobboss2-mcp/internal/schema"
)

// RequestBodyValidator checks request bodies against the OpenAPI request schema
// of their operation. It is safe for concurrent use.
type RequestBodyValidator struct {
	mu      sync.Mutex
	schemas map[string]*schema.Schema
}

// NewRequestBodyValidator returns a validator with an empty schema cache.
func NewRequestBodyValidator() *RequestBodyValidator {
	return &RequestBodyValidator{schemas: map[string]*schema.Schema{}}
}

// Validate returns an InputError listing every schema violation in body, or nil
// when the body is valid or the operation documents no request schema.
func (v *RequestBodyValidator) Validate(operation *catalog.Operation, body any) error {
	if !operation.HasRequestSchema() {
		return nil
	}
	compiled, err := v.compile(operation)
	if err != nil {
		return err
	}
	violations := compiled.Validate(body)
	if len(violations) == 0 {
		return nil
	}
	messages := make([]string, len(violations))
	for i, violation := range violations {
		messages[i] = violation.String()
	}
	return &InputError{Message: strings.Join(messages, "; ")}
}

func (v *RequestBodyValidator) compile(operation *catalog.Operation) (*schema.Schema, error) {
	key := operation.Key()
	v.mu.Lock()
	defer v.mu.Unlock()
	if compiled, ok := v.schemas[key]; ok {
		return compiled, nil
	}
	parsed, err := jsonvalue.Parse(operation.RequestSchema)
	if err != nil {
		return nil, fmt.Errorf("request schema for %s: %w", key, err)
	}
	compiled, err := schema.Compile(parsed)
	if err != nil {
		return nil, fmt.Errorf("request schema for %s: %w", key, err)
	}
	v.schemas[key] = compiled
	return compiled, nil
}
