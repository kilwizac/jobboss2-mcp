package jsonvalue

import (
	"math"
	"testing"
)

func TestParsePreservesJavaScriptKeyOrder(t *testing.T) {
	value, err := Parse([]byte(`{"b":1,"2":2,"a":{"x":[],"y":{}},"1":3,"b":4,"4294967295":5,"4294967294":6,"01":7}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"1":3,"2":2,"4294967294":6,"b":4,"a":{"x":[],"y":{}},"4294967295":5,"01":7}`
	if string(got) != want {
		t.Fatalf("Marshal() = %s, want %s", got, want)
	}
}

func TestMarshalIndentMatchesJSONStringify(t *testing.T) {
	value, err := Parse([]byte(`{"a":[1,{"b":null}],"c":"\u0001\b\u2028<&>\"\\"}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := MarshalIndent(value, "  ")
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": [\n    1,\n    {\n      \"b\": null\n    }\n  ],\n  \"c\": \"\\u0001\\b\u2028<&>\\\"\\\\\"\n}"
	if string(got) != want {
		t.Fatalf("MarshalIndent() =\n%s\nwant\n%s", got, want)
	}
}

func TestFormatNumberMatchesJavaScript(t *testing.T) {
	cases := map[float64]string{
		0:                      "0",
		math.Copysign(0, -1):   "0",
		1:                      "1",
		-1.5:                   "-1.5",
		1e21:                   "1e+21",
		1e-7:                   "1e-7",
		123456789012345680000:  "123456789012345680000",
		0.000001:               "0.000001",
		-1e-7:                  "-1e-7",
		5e-324:                 "5e-324",
		1.7976931348623157e308: "1.7976931348623157e+308",
		100:                    "100",
		1e20:                   "100000000000000000000",
		0.1:                    "0.1",
		9007199254740992:       "9007199254740992",
		1.5e300:                "1.5e+300",
	}
	for value, want := range cases {
		if got := FormatNumber(value); got != want {
			t.Errorf("FormatNumber(%v) = %q, want %q", value, got, want)
		}
	}
}

func TestParseRejectsTrailingData(t *testing.T) {
	for _, input := range []string{`{} {}`, `[1,]`, ``, `{"a":}`} {
		if _, err := Parse([]byte(input)); err == nil {
			t.Errorf("Parse(%q) succeeded, want an error", input)
		}
	}
}

func TestParseNormalizesNumbers(t *testing.T) {
	value, err := Parse([]byte(`[1.0, 1e2, -0.50, 1e400]`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `[1,100,-0.5,null]` {
		t.Fatalf("Marshal() = %s", got)
	}
}

func TestEqualIgnoresKeyOrder(t *testing.T) {
	left, _ := Parse([]byte(`{"a":1,"b":[true,null,"x"]}`))
	right, _ := Parse([]byte(`{"b":[true,null,"x"],"a":1}`))
	other, _ := Parse([]byte(`{"b":[true,null,"y"],"a":1}`))
	if !Equal(left, right) {
		t.Error("Equal() = false for reordered objects")
	}
	if Equal(left, other) {
		t.Error("Equal() = true for different objects")
	}
}
