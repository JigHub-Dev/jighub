package api_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// ownersJig es apiJig con un CODEOWNERS en el tronco.
type ownersJig struct{ apiJig }

func (ownersJig) ReadFile(_ context.Context, _ string, _ uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	if path != "CODEOWNERS" {
		return nil, jigd.CatInfo{}, &jigd.Error{Op: "cat", Code: "NotFound", Message: "no existe"}
	}
	body := "docs/ @ana @beto\n"
	return []byte(body), jigd.CatInfo{Size: int64(len(body))}, nil
}

func TestRevisoresSugeridosPorCodeowners(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &ownersJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, beto, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/1/suggested-reviewers", beto)
	list, _ := o["suggested"].([]any)
	if code != 200 || len(list) != 2 || o["has_codeowners"] != true {
		t.Fatalf("sugeridos: %d %v", code, o)
	}
	status := map[string]any{}
	for _, x := range list {
		m := x.(map[string]any)
		status[m["user"].(string)] = m["status"]
	}
	if status["beto"] != proposals.OwnerIsAuthor || status["ana"] != nil {
		t.Errorf("estados: %v", status)
	}
	if code, _, _, _ := f.get(base+"/1/suggested-reviewers", ""); code == 200 {
		t.Error("un anónimo no ve a quién sugerir")
	}
}

func TestAlAbrirSePideALosResponsables(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &ownersJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	if _, err := f.pool.Exec(t.Context(), `INSERT INTO proposal_settings (project_id, review_ask_owners) VALUES ($1, true)`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, beto, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/1/reviewers", beto)
	list, _ := o["reviewers"].([]any)
	if code != 200 || len(list) != 1 || list[0].(map[string]any)["user"] != "ana" {
		t.Fatalf("pedidas: %d %v", code, o)
	}
}

// autoriaJig añade main.go al tronco: las líneas 1 a 3 entraron en @1 y la 4 en @2.
type autoriaJig struct{ ownersJig }

func (j autoriaJig) ReadFile(ctx context.Context, project string, tx uint64, path string, limit int64) ([]byte, jigd.CatInfo, error) {
	if path != "main.go" {
		return j.ownersJig.ReadFile(ctx, project, tx, path, limit)
	}
	body := "a\nb\nc\nd\n"
	return []byte(body), jigd.CatInfo{Size: int64(len(body))}, nil
}

func (autoriaJig) Blame(_ context.Context, _, path string, _ uint64) (jigd.BlameResult, error) {
	one, two := uint64(1), uint64(2)
	return jigd.BlameResult{Path: path, Lines: 4, Ranges: []jigd.BlameRange{{From: 1, To: 3, Tx: &one}, {From: 4, To: 4, Tx: &two}}}, nil
}

func TestRevisoresSugeridosPorAutoria(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &autoriaJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	if err := f.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	for tx, who := range map[uint64]store.User{1: f.ana, 2: f.beto} {
		// La autoría probada se lee por el índice del tronco (change_authors): el @N tiene que estar indexado.
		if _, err := f.pool.Exec(t.Context(), `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
VALUES ($1, $2, $3, 'land', 'sin-vincular', 'm', 't', 'f', 1, false, now())`, f.pub.ID, int64(tx), int64(tx-1)); err != nil {
			t.Fatal(err)
		}
		if err := autoria.Registrar(t.Context(), f.q, f.pub.ID, tx, who.ID, uuid.Nil); err != nil {
			t.Fatal(err)
		}
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, beto, `{"title":"Dos líneas","base_tx":1,"files":[{"path":"main.go","content":"a\nB\nc\nD\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/1/suggested-reviewers", beto)
	list, _ := o["by_authorship"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("por autoría: %d %v", code, o)
	}
	// beto escribió la otra línea, pero es quien propone.
	got := list[0].(map[string]any)
	if got["user"] != "ana" || got["reason"] != "escribió el 50 % de lo que se cambia en main.go" {
		t.Errorf("sugerencia: %v", got)
	}

	// Pedida, ya no se sugiere.
	if code, o, _ := f.send("POST", base+"/1/reviewers", beto, `{"user":"ana"}`); code >= 300 {
		t.Fatalf("pedir: %d %v", code, o)
	}
	_, o, _, _ = f.get(base+"/1/suggested-reviewers", beto)
	if list, _ := o["by_authorship"].([]any); len(list) != 0 {
		t.Errorf("tras pedirla: %v", list)
	}
}
