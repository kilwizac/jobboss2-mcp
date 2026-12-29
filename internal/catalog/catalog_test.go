package catalog

import (
	"slices"
	"strings"
	"testing"
)

func TestCatalogContainsEveryOperationOnce(t *testing.T) {
	operations := Default.Operations()
	if len(operations) != 236 {
		t.Errorf("operations = %d, want 236", len(operations))
	}
	seen := map[string]bool{}
	for _, operation := range operations {
		if seen[operation.Key()] {
			t.Errorf("duplicate operation %s", operation.Key())
		}
		seen[operation.Key()] = true
		if !strings.HasPrefix(operation.Path, "/api/v2/") {
			t.Errorf("%s is outside /api/v2/", operation.Key())
		}
	}
}

func TestCatalogGroups(t *testing.T) {
	counts := map[string]int{
		"actions":      Default.Actions.Len(),
		"documents":    Default.Documents.Len(),
		"resources":    Default.Resources.Len(),
		"undocumented": Default.Undocumented.Len(),
		"views":        Default.Views.Len(),
	}
	want := map[string]int{"actions": 8, "documents": 5, "resources": 65, "undocumented": 13, "views": 35}
	for name, count := range want {
		if counts[name] != count {
			t.Errorf("%s = %d, want %d", name, counts[name], count)
		}
	}
	for _, name := range Default.Documents.Names() {
		if _, ok := Default.Resources.Get(name); !ok {
			t.Errorf("documents belong to unknown resource %s", name)
		}
	}
	if got := Default.IssuingMaterialLookupNames(); !slices.Equal(got, []string{"list_bin_locations", "list_job_numbers", "list_routing_steps"}) {
		t.Errorf("issuing-material lookups = %v", got)
	}
}

func TestCatalogKeepsFileOrder(t *testing.T) {
	views := Default.Views.Names()
	first := slices.Index(views, "customers/{customerCode}/snapshot")
	second := slices.Index(views, "customers/sales-summary")
	if first < 0 || second < 0 || first > second {
		t.Errorf("views are not in catalog order: %v", views[:5])
	}
}

func TestResourceLookups(t *testing.T) {
	get := Default.ResourceOperation("customers", "get")
	if get == nil || get.Path != "/api/v2/customers/{customerCode}" || !slices.Equal(get.PathParameters, []string{"customerCode"}) {
		t.Errorf("customers.get = %+v", get)
	}
	for name, path := range map[string]string{
		"ap_check_details": "/api/v2/ap-check-details",
		"ap_checks":        "/api/v2/ap-checks",
	} {
		if list := Default.ResourceOperation(name, "list"); list == nil || list.Path != path {
			t.Errorf("%s.list = %+v, want %s", name, list, path)
		}
	}
	if Default.ResourceOperation("customers", "nope") != nil || Default.ResourceOperation("nope", "get") != nil {
		t.Error("lookups of unknown operations returned an operation")
	}
	if attach := Default.DocumentOperation("estimates", "attach"); attach == nil || attach.Method != "POST" {
		t.Errorf("estimates attach = %+v", attach)
	}
	if !slices.Contains(Default.ResourceNamesWith("delete"), "orders") || slices.Contains(Default.ResourceNamesWith("delete"), "customers") {
		t.Errorf("delete resources = %v", Default.ResourceNamesWith("delete"))
	}
}
