package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
)

func TestPropuestasEntreProyectosAPI(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	if code, o, _ := f.send("POST", "/api/v1/projects/acme/abierto/proposals", beto, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	cuantas := func(query, token string) int {
		t.Helper()
		code, o, _, _ := f.get("/api/v1/proposals"+query, token)
		if code != 200 {
			t.Fatalf("%s: %d %v", query, code, o)
		}
		return len(o["data"].([]any))
	}
	if cuantas("", "") != 1 || cuantas("?ver=mias", beto) != 1 || cuantas("?ver=mias&state=merged", beto) != 0 {
		t.Error("la lista no trae lo que hay")
	}
	if cuantas("?ver=revisar", beto) != 0 || cuantas("?ver=pedidas", beto) != 0 {
		t.Error("lo propio no se revisa")
	}
	for _, q := range []string{"?ver=mias", "?ver=otra", "?state=all"} {
		if code, o, _, _ := f.get("/api/v1/proposals"+q, ""); code != 422 {
			t.Errorf("%s sin token: %d %v", q, code, o)
		}
	}
	// Pedida y sin contestar: sale en `pedidas` de esa persona y de nadie más.
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO proposal_review_requests (project_id, number, user_id) VALUES ($1, 1, $2)`, f.pub.ID, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	if cuantas("?ver=pedidas", ana) != 1 || cuantas("?ver=pedidas", beto) != 0 {
		t.Error("pedidas no es de quien se pidió")
	}
	// Un token sin project.land no tiene nada «por revisar».
	if cuantas("?ver=revisar", ana) != 0 {
		t.Error("un token de lectura no une")
	}
	// Quien no puede leer el proyecto no la ve.
	if _, err := f.pool.Exec(context.Background(), `UPDATE projects SET visibility = 'private' WHERE id = $1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if cuantas("", "") != 0 {
		t.Error("un anónimo ve lo privado")
	}
}
