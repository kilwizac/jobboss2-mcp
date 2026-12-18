package server

import (
	"regexp"
	"strings"

	"github.com/kilwizac/jobboss2-mcp/internal/jobboss2"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

var (
	reservedListParameters = map[string]bool{"fields": true, "includetotalcount": true, "skip": true, "sort": true, "take": true}
	listOperatorPattern    = regexp.MustCompile(`(?i)\[(?:in|notin)\]$`)
	nullOperatorPattern    = regexp.MustCompile(`(?i)\[null\]$`)
)

// buildListQuery turns validated list options into JobBOSS2 query parameters.
func buildListQuery(args *jsonvalue.Object) ([]jobboss2.QueryParameter, error) {
	query := jsonvalue.NewObject()
	if fields := stringsArgument(args, "fields"); fields != nil {
		query.Set("fields", strings.Join(fields, ","))
	}
	if sort := stringsArgument(args, "sort"); sort != nil {
		query.Set("sort", strings.Join(sort, ","))
	}
	if skip, ok := args.Get("skip"); ok {
		query.Set("skip", skip)
	}
	if take, ok := args.Get("take"); ok {
		query.Set("take", take)
	}
	if includeTotalCount, _ := args.Get("includeTotalCount"); includeTotalCount == true {
		query.Set("includeTotalCount", true)
	}

	filters := objectArgument(args, "filters")
	for _, key := range filters.Keys() {
		value, _ := filters.Get(key)
		normalizedKey := strings.ToLower(key)
		if reservedListParameters[normalizedKey] {
			return nil, jobboss2.NewInputError(
				"Filter %s would override the %s list option; use %s[eq] to filter a field with that name",
				key, normalizedKey, key,
			)
		}
		if normalizedKey == "reviseddate[null]" {
			return nil, jobboss2.NewInputError("JobBOSS2 does not support the null operator for revisedDate")
		}
		items, isArray := value.([]any)
		if isArray && !listOperatorPattern.MatchString(key) {
			return nil, jobboss2.NewInputError("Filter %s accepts an array only with in or notin", key)
		}
		if isArray {
			for _, item := range items {
				if text, ok := item.(string); ok && strings.Contains(text, "|") {
					return nil, jobboss2.NewInputError("Filter %s array values cannot contain a pipe character", key)
				}
			}
		}
		if _, isBool := value.(bool); nullOperatorPattern.MatchString(key) && !isBool {
			return nil, jobboss2.NewInputError("Filter %s requires a boolean value", key)
		}
		if isArray {
			parts := make([]string, len(items))
			for i, item := range items {
				parts[i] = jsonvalue.String(item)
			}
			query.Set(key, strings.Join(parts, "|"))
		} else {
			query.Set(key, value)
		}
	}
	return queryParameters(query), nil
}

func buildFieldsQuery(args *jsonvalue.Object) []jobboss2.QueryParameter {
	if fields := stringsArgument(args, "fields"); fields != nil {
		return []jobboss2.QueryParameter{{Name: "fields", Value: strings.Join(fields, ",")}}
	}
	return nil
}

func queryParameters(query *jsonvalue.Object) []jobboss2.QueryParameter {
	parameters := make([]jobboss2.QueryParameter, 0, query.Len())
	for _, name := range query.Keys() {
		value, _ := query.Get(name)
		parameters = append(parameters, jobboss2.QueryParameter{Name: name, Value: jsonvalue.String(value)})
	}
	return parameters
}
