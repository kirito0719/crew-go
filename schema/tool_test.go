package schema_test

import (
	"crew-go/schema"
	"encoding/json"
	"testing"
)

func TestParseArguments_OneObjectAndExactNumbers(t *testing.T) {
	var nilCall *schema.FunctionCall
	if _, err := nilCall.ParseArguments(); err == nil {
		t.Fatal("nil call accepted")
	}
	for _, invalid := range []string{"", "null", `["x"]`, "1", `{} {}`, `{"id":1}junk`, `{"id":1}` + "\u00a0"} {
		if _, err := (&schema.FunctionCall{Arguments: invalid}).ParseArguments(); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	raw := `{"id":9007199254740993,"lines":[{"amount":10.0500,"rate":1.01e-9}]}`
	got, err := (&schema.FunctionCall{Arguments: raw + " \r\n\t"}).ParseArguments()
	if err != nil {
		t.Fatal(err)
	}
	line := got["lines"].([]any)[0].(map[string]any)
	if got["id"] != json.Number("9007199254740993") || line["amount"] != json.Number("10.0500") || line["rate"] != json.Number("1.01e-9") {
		t.Fatalf("rounded: %#v", got)
	}
}
