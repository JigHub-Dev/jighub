package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// El lote y su resumen no enseñan a quien solo lee lo que no llegó a proponerse, «ninguno» no se lee como «todos» y la clave de
// repetición no contesta por otro reemplazo.
func TestReplacePermisos(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var sent []map[string]any
	jd := replaceJig(t, &sent)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, batchJig{jd}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, JD: jd, SearchDB: f.pool})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q)})
	f.a.SetBatchDispatch(f.a)

	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)
	outsider, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	reader := f.token(t, outsider, outsider, authz.ProjectRead)

	const one, many = "/api/v1/projects/acme/cerrado/replace", "/api/v1/orgs/acme/replace"
	for _, c := range []struct {
		name, url, body string
		code            string
	}{
		{"files vacío no es todos", one, `{"base_tx":5,"find":"mundo","with":"x","files":[]}`, "invalid"},
		{"base fuera de rango en un lote", many, `{"find":"mundo","with":"x","projects":[{"project":"abierto","base_tx":18446744073709551615}]}`, "base_required"},
	} {
		if code, o, _ := f.send("POST", c.url, tok, c.body); code != 422 || errCode(o) != c.code {
			t.Errorf("%s: %d %v", c.name, code, o)
		}
	}

	lot := func(find string) (string, []any) {
		t.Helper()
		body := `{"find":"` + find + `","with":"planeta","key":"uno","projects":[{"project":"cerrado","base_tx":5},{"project":"abierto","base_tx":5}]}`
		code, o, _ := f.send("POST", many, tok, body)
		if code != 201 {
			t.Fatalf("lote de %q: %d %v", find, code, o)
		}
		return o["batch"].(string), o["results"].([]any)
	}
	empty, _ := lot("no-está")
	if code, o, _, _ := f.get("/api/v1/orgs/acme/replacements/"+empty, tok); code != 200 || len(o["results"].([]any)) != 2 {
		t.Fatalf("quien escribe ve las dos filas: %d %v", code, o)
	}
	if code, o, _, _ := f.get("/api/v1/orgs/acme/replacements/"+empty, reader); code != 404 {
		t.Fatalf("sin propuesta, quien solo lee no ve el lote: %d %v", code, o)
	}
	if code, o, _, _ := f.get("/api/v1/orgs/acme/replacements", reader); code != 200 || len(o["batches"].([]any)) != 0 {
		t.Fatalf("ni en la lista: %d %v", code, o)
	}

	other, results := lot("mundo") // la misma clave con otro texto
	if other == empty || results[0].(map[string]any)["proposal"] == nil {
		t.Fatalf("otro reemplazo es otro lote: %s %v", other, results)
	}
	for _, land := range sent {
		if land["dry_run"] != true { // jighub ensaya en seco si puede declarar autores (act_as)
			t.Fatalf("nada entra al tronco: %v", land)
		}
	}
}
