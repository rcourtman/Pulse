package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDescribeJSONBodyErrorNamesTheField(t *testing.T) {
	for body, want := range map[string]string{
		`{"resource":"vm-1"}`: `bad body: unknown field "resource"`,
		`{"resourceId":7}`:    `bad body: resourceId cannot be a JSON number`,
		`{`:                   `bad body`,
	} {
		decoder := json.NewDecoder(strings.NewReader(body))
		decoder.DisallowUnknownFields()
		var request publicActionPlanRequest
		if got := describeJSONBodyError("bad body", decoder.Decode(&request)); got != want {
			t.Errorf("%s: %q; want %q", body, got, want)
		}
	}
}
