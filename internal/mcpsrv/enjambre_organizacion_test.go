package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

func TestSwarmStatusDeUnaOrganizacion(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"projects":[{"project":"a/b","trunk":"red","incident":3,"agents_working":2,"agents_say_stuck":1,"stuck_agents":["bot"],"queue":{"waiting":4,"paused":true},"needs_person":{"total":2}},{"project":"a/c","trunk":"green","queue":{},"needs_person":{}}],"attention":1,"others":5}`, &seen)
	got, err := s.swarmStatus(ctx, swarmStatusInput{Org: "a"})
	if err != nil || seen != "GET /api/v1/orgs/a/swarm" {
		t.Fatalf("%v %q", err, seen)
	}
	for _, want := range []string{"piden atención: 1", "a/b: ROJO, nadie lo lleva (incidente 3)", "agentes trabajando 2", "dicen estar atascados 1 (bot)", "esperando 4", "reparto pausado", "esperan a una persona 2", "a/c: verde", "De 5 proyectos"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
	if _, err := s.swarmStatus(ctx, swarmStatusInput{Org: "a", Project: "a/b"}); err == nil {
		t.Error("org y project a la vez debe fallar")
	}
}
