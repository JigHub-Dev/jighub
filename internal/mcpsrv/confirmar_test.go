package mcpsrv

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSetHintNombraElArgumento(t *testing.T) {
	got := setHint(json.RawMessage(`{"values":3,"set":{"confirm_values":3}}`))
	if !strings.Contains(got, "«confirm_values»=3") {
		t.Errorf("%q", got)
	}
	for _, d := range []string{"", `{}`, `{"set":{}}`, `[1]`} {
		if got := setHint(json.RawMessage(d)); got != "" {
			t.Errorf("%q: %q", d, got)
		}
	}
}
