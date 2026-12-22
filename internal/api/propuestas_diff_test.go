package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// El diff entero: en un proyecto público lo lee cualquiera; en uno privado, solo quien puede leer la propuesta.
func TestDiffDeUnaPropuesta(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	fuera, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "ajena", DisplayName: "Ajena"})
	if err != nil {
		t.Fatal(err)
	}
	ajena := f.token(t, fuera, fuera, authz.ProjectRead)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	for _, proj := range []string{"abierto", "cerrado"} {
		base := "/api/v1/projects/acme/" + proj + "/proposals"
		if code, o, _ := f.send("POST", base, tok, `{"title":"Guía","files":[{"path":"docs/guia.md","content":"# Guía\n"},{"path":"logo.bin","content_base64":"AAEC"}]}`); code != 201 {
			t.Fatalf("%s: crear: %d %v", proj, code, o)
		}
		code, o, _, _ := f.get(base+"/1/diff", tok)
		diff, _ := o["diff"].(string)
		if code != 200 || o["version"] != float64(1) || !strings.Contains(diff, "diff --git a/docs/guia.md b/docs/guia.md") || !strings.Contains(diff, "+# Guía") {
			t.Fatalf("%s: diff: %d %v", proj, code, o)
		}
		if left, _ := o["omitted"].([]any); len(left) != 1 || left[0] != "logo.bin" {
			t.Fatalf("%s: lo que no va en el diff: %v", proj, o["omitted"])
		}
		if code, _, _, _ := f.get(base+"/9/diff", tok); code != 404 {
			t.Fatalf("%s: no existe: %d", proj, code)
		}
	}
	abierto, cerrado := "/api/v1/projects/acme/abierto/proposals/1/diff", "/api/v1/projects/acme/cerrado/proposals/1/diff"
	if code, o, _, _ := f.get(abierto, ""); code != 200 {
		t.Fatalf("público sin cuenta: %d %v", code, o)
	}
	for _, quien := range []string{"", ajena} {
		code, o, _, _ := f.get(cerrado, quien)
		if code == 200 || o["diff"] != nil {
			t.Fatalf("privado, sin permiso (%q): %d %v", quien, code, o)
		}
	}
}
