package server

import (
	"errors"
	"strings"
	"testing"

	"github.com/kilwizac/jobboss2-mcp/internal/jobboss2"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

func listQuery(t *testing.T, arguments string) (string, error) {
	t.Helper()
	parsed, err := jsonvalue.Parse([]byte(arguments))
	if err != nil {
		t.Fatal(err)
	}
	parameters, err := buildListQuery(parsed.(*jsonvalue.Object))
	var pairs []string
	for _, parameter := range parameters {
		pairs = append(pairs, parameter.Name+"="+parameter.Value)
	}
	return strings.Join(pairs, "&"), err
}

func TestBuildListQuerySerializesOptionsAndFilters(t *testing.T) {
	got, err := listQuery(t, `{
		"fields": ["customerCode", "lastModDate"],
		"filters": {"customerCode[in]": ["ACME", "ECI", 5, true], "lastModDate[gte]": "2026-01-01", "qty[gt]": 1.5, "active[null]": false},
		"skip": 20,
		"sort": ["+customerCode", "-lastModDate"],
		"take": 10
	}`)
	if err != nil {
		t.Fatal(err)
	}
	want := "fields=customerCode,lastModDate&sort=+customerCode,-lastModDate&skip=20&take=10&customerCode[in]=ACME|ECI|5|true&lastModDate[gte]=2026-01-01&qty[gt]=1.5&active[null]=false"
	if got != want {
		t.Errorf("query = %s\nwant %s", got, want)
	}
}

func TestBuildListQuerySerializesTextOperatorsAndTotalCount(t *testing.T) {
	got, err := listQuery(t, `{"filters":{"partNumber[sw]":"AB-","vendorName[ncont]":"Steel"},"includeTotalCount":true}`)
	if err != nil || got != "includeTotalCount=true&partNumber[sw]=AB-&vendorName[ncont]=Steel" {
		t.Errorf("query = %s, %v", got, err)
	}
	if got, err := listQuery(t, `{"includeTotalCount":false}`); err != nil || got != "" {
		t.Errorf("query = %q, %v", got, err)
	}
}

func TestBuildListQueryBlocksFiltersECIDocumentsAsInvalid(t *testing.T) {
	cases := map[string]string{
		`{"filters":{"revisedDate[null]":true}}`:       "JobBOSS2 does not support the null operator for revisedDate",
		`{"filters":{"customerCode[eq]":["ACME"]}}`:    "Filter customerCode[eq] accepts an array only with in or notin",
		`{"filters":{"lastModDate[null]":"true"}}`:     "Filter lastModDate[null] requires a boolean value",
		`{"filters":{"customerCode[in]":["A|B","C"]}}`: "Filter customerCode[in] array values cannot contain a pipe character",
	}
	for arguments, message := range cases {
		_, err := listQuery(t, arguments)
		var inputErr *jobboss2.InputError
		if !errors.As(err, &inputErr) || inputErr.Message != message {
			t.Errorf("%s: error = %v, want %q", arguments, err, message)
		}
	}
}

func TestBuildListQueryRejectsFiltersThatOverrideListOptions(t *testing.T) {
	for _, key := range []string{"fields", "includeTotalCount", "skip", "sort", "take", "Take"} {
		_, err := listQuery(t, `{"filters":{"`+key+`":"1"}}`)
		if err == nil || !strings.Contains(err.Error(), "would override the") {
			t.Errorf("%s: error = %v", key, err)
		}
	}
	if got, err := listQuery(t, `{"filters":{"take[eq]":5}}`); err != nil || got != "take[eq]=5" {
		t.Errorf("query = %s, %v", got, err)
	}
}
