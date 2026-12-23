package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
)

func TestMisArchivosDeUnaPropuesta(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &ownersJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	// CODEOWNERS de ownersJig: «docs/ @ana @beto».
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, beto, `{"title":"Dos","files":[{"path":"docs/guia.md","content":"x\n"},{"path":"otro.txt","content":"y\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	code, o, _, _ := f.get(base+"/1/my-files", ana)
	files, _ := o["files"].([]any)
	if code != 200 || o["has_codeowners"] != true || o["total"] != float64(2) || len(files) != 1 || files[0] != "docs/guia.md" {
		t.Fatalf("los de ana: %d %v", code, o)
	}
	if code, _, _, _ := f.get(base+"/1/my-files", ""); code == 200 {
		t.Error("sin sesión no hay «los míos»")
	}
}
