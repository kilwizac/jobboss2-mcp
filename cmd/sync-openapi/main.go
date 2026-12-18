// Command sync-openapi regenerates internal/catalog/catalog.json from ECI's
// JobBOSS² API v2 OpenAPI document.
//
// Usage:
//
//	go run ./cmd/sync-openapi [-input openapi.json] [-output internal/catalog/catalog.json]
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

func main() {
	input := flag.String("input", "", "read the OpenAPI document from this file instead of downloading it")
	output := flag.String("output", "internal/catalog/catalog.json", "write the catalog to this file")
	flag.Parse()
	if err := run(*input, *output); err != nil {
		fmt.Fprintf(os.Stderr, "sync-openapi: %v\n", err)
		os.Exit(1)
	}
}

func run(input, output string) error {
	var data []byte
	var err error
	if input != "" {
		data, err = os.ReadFile(input)
	} else {
		data, err = download(openAPIURL)
	}
	if err != nil {
		return err
	}
	catalog, counts, err := generate(data)
	if err != nil {
		return err
	}
	encoded, err := jsonvalue.MarshalIndent(catalog, "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(output, append(encoded, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Wrote %d operations: %d resources, %d views, %d actions\n",
		counts.operations, counts.resources, counts.views, counts.actions)
	return nil
}

func download(url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, fmt.Errorf("OpenAPI request failed with HTTP %d", response.StatusCode)
	}
	return io.ReadAll(response.Body)
}
