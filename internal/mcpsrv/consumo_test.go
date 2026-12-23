package mcpsrv

import (
	"slices"
	"strings"
	"testing"
)

// my_consumption en la tabla de permisos_test.go: no escribe nada.
func init() {
	h := herramientas["list_collections"]
	h.args = []map[string]any{{}, {"project": "a/b"}, {"org": "a"}}
	herramientas["my_consumption"] = h
}

func TestConsumoPorMCP(t *testing.T) {
	var seen []string
	answer := `{"counts_against":"you","data":[{"label":"Issues nuevos en 24 horas","limit":10,"used":3,"remaining":7,"frees_at":"2026-12-23T10:00:00Z"}]}`
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/user/consumption":         answer,
		"GET /api/v1/projects/a/b/consumption": answer,
		"GET /api/v1/orgs/a/consumption":       answer,
	}, &seen)
	for in, want := range map[myConsumptionIn]string{
		{}:               "GET /api/v1/user/consumption",
		{Project: "a/b"}: "GET /api/v1/projects/a/b/consumption",
		{Org: "a"}:       "GET /api/v1/orgs/a/consumption",
	} {
		out, err := s.myConsumption(ctx, in)
		if err != nil || !strings.Contains(out, "3 de 10, quedan 7") || !slices.Contains(seen, want) {
			t.Errorf("%+v: %v %v\n%s", in, err, seen, out)
		}
	}
	if _, err := s.myConsumption(ctx, myConsumptionIn{Project: "a/b", Org: "a"}); err == nil {
		t.Error("project y org a la vez")
	}
}
