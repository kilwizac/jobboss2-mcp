// Package jobboss2 is a client for the JobBOSS² API v2.
package jobboss2

import (
	"encoding/json"
	"fmt"

	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

// InputError reports a request that the server refused to send.
type InputError struct {
	Message string
}

func (e *InputError) Error() string { return e.Message }

// NewInputError returns an InputError with a formatted message.
func NewInputError(format string, args ...any) *InputError {
	return &InputError{Message: fmt.Sprintf(format, args...)}
}

// NetworkError reports a request that did not produce a usable response.
type NetworkError struct {
	Message string
	Err     error
}

func (e *NetworkError) Error() string { return e.Message }

func (e *NetworkError) Unwrap() error { return e.Err }

// APIError reports an HTTP error response from JobBOSS² or its token endpoint.
type APIError struct {
	Message  string
	Status   int
	Method   string
	Path     string
	Response json.RawMessage
}

func (e *APIError) Error() string { return e.Message }

func newAPIError(status int, method, path string, response json.RawMessage) *APIError {
	message := fmt.Sprintf("JobBOSS2 returned HTTP %d", status)
	if detail := findAPIMessage(response); detail != "" {
		message += ": " + detail
	}
	return &APIError{Message: message, Status: status, Method: method, Path: path, Response: response}
}

func findAPIMessage(response json.RawMessage) string {
	value, err := jsonvalue.Parse(response)
	if err != nil {
		return ""
	}
	object, ok := value.(*jsonvalue.Object)
	if !ok {
		return ""
	}
	source := object
	nested, ok := object.Get("Error")
	if !ok || nested == nil {
		nested, _ = object.Get("error")
	}
	if nestedObject, ok := nested.(*jsonvalue.Object); ok {
		source = nestedObject
	}
	for _, key := range []string{"Detail", "detail", "Title", "title", "message"} {
		if candidate, ok := source.Get(key); ok {
			if text, ok := candidate.(string); ok && text != "" {
				return text
			}
		}
	}
	return ""
}
