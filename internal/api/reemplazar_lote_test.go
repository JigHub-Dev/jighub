package api_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// batchJig es replaceJig para las propuestas: sin cupo de troncos cortos.
type batchJig struct{ *jigd.Client }

func (batchJig) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{}, nil
}

func (batchJig) TrunkCreate(context.Context, string, jigd.TrunkCreateInput) error {
	return &jigd.Error{Op: "trunk_create", Code: "TrunkLimit", Message: "no caben más troncos"}
}

func TestReplaceBatchAPI(t *testing.T) {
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

	const url = "/api/v1/orgs/acme/replace"
	const body = `{"find":"mundo","with":"planeta","key":"uno","projects":[{"project":"cerrado","base_tx":5},{"project":"abierto","base_tx":5},{"project":"no-existe","base_tx":5}]}`
	if code, _, _ := f.send("POST", url, "", body); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _ := f.send("POST", url, reader, body); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("token de solo lectura: %d %v", code, o)
	}
	outsider, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	foreign := f.token(t, outsider, outsider, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)
	if code, o, _ := f.send("POST", url, foreign, body); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("sin escritura en ninguno: %d %v", code, o)
	}

	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)
	code, o, _, _ := f.get(url+"?find=mundo&with=planeta&project=cerrado&project=abierto&project=no-existe", tok)
	if code != 200 || len(o["results"].([]any)) != 3 {
		t.Fatalf("vista previa: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", url, tok, `{"find":"mundo","with":"x","projects":[{"project":"cerrado"}]}`); code != 422 || errCode(o) != "base_required" {
		t.Fatalf("sin base: %d %v", code, o)
	}

	states := func(o map[string]any) (proposed int, numbers []any) {
		for _, x := range o["results"].([]any) {
			item := x.(map[string]any)
			if item["proposal"] != nil {
				proposed++
				numbers = append(numbers, item["proposal"])
			}
		}
		return proposed, numbers
	}
	code, o, _ = f.send("POST", url, tok, body)
	if code != 201 || o["pending"] != float64(0) {
		t.Fatalf("aplicar: %d %v", code, o)
	}
	if n, _ := states(o); n != 2 {
		t.Fatalf("una propuesta por proyecto: %v", o)
	}
	// La comprobación de si jighub puede declarar autores es un ensayo (dry_run): no escribe.
	if slices.ContainsFunc(sent, func(args map[string]any) bool { return args["dry_run"] != true }) {
		t.Fatalf("nunca entra directo al tronco: %v", sent)
	}
	batch := o["batch"].(string)
	first := o["results"].([]any)

	// Repetir con la misma clave no abre propuestas nuevas.
	code, o, _ = f.send("POST", url, tok, body)
	if code != 201 || o["batch"] != batch {
		t.Fatalf("repetir: %d %v", code, o)
	}
	if again := o["results"].([]any); again[0].(map[string]any)["proposal"] != first[0].(map[string]any)["proposal"] {
		t.Fatalf("repetir abrió otra: %v", again)
	}

	code, o, _, _ = f.get("/api/v1/orgs/acme/replacements", tok)
	list, _ := o["batches"].([]any)
	if code != 200 || len(list) != 1 || list[0].(map[string]any)["open"] != float64(2) {
		t.Fatalf("lista: %d %v", code, o)
	}
	code, o, _, _ = f.get("/api/v1/orgs/acme/replacements/"+batch, tok)
	if code != 200 || len(o["results"].([]any)) != 2 {
		t.Fatalf("lote: %d %v", code, o)
	}
	// Quien no llega al privado solo ve el público.
	code, o, _, _ = f.get("/api/v1/orgs/acme/replacements/"+batch, foreign)
	if code != 200 || len(o["results"].([]any)) != 1 {
		t.Fatalf("lote visto desde fuera: %d %v", code, o)
	}
}
