package api

import (
	"encoding/json"
	"testing"
)

func TestWithSetConservaLosDetalles(t *testing.T) {
	for _, x := range []struct {
		details any
		want    string
	}{
		{nil, `{"set":{"source.confirm_private":true}}`},
		{struct {
			Values int `json:"values"`
		}{3}, `{"set":{"source.confirm_private":true},"values":3}`},
	} {
		b, err := json.Marshal(withSet(x.details, "source.confirm_private", true))
		if err != nil || string(b) != x.want {
			t.Errorf("%s (%v), se esperaba %s", b, err, x.want)
		}
	}
}
