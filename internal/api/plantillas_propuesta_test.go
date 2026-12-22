package api_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func TestAPIPlantillasDePropuesta(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	const path, text = ".jighub/PROPUESTA_TEMPLATE/fallo.md", "---\nname: Arreglo\n---\n## Qué pasaba\n"
	jd := fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op == "cat" && args["path"] == path {
			return map[string]any{"tx": 1, "path": path, "kind": "file", "size": len(text), "hash": "h", "mode": "0644",
				"content": text, "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, ""
		}
		return nil, "NotFound"
	})
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, JD: jd})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	ctx := context.Background()
	org, err := f.q.GetOrgBySlug(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "abierto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO path_touch (project_id, path, tx, op, size) VALUES ($1, $2, 1, 'add', 10)`, p.ID, path); err != nil {
		t.Fatal(err)
	}

	base := "/api/v1/projects/acme/abierto"
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	code, obj, _ := f.send("GET", base+"/contributing", tok, "")
	list, _ := obj["templates"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("contributing: %d %v", code, obj)
	}
	if one := list[0].(map[string]any); one["template"] != "fallo" || one["name"] != "Arreglo" || one["body"] != "## Qué pasaba\n" {
		t.Errorf("la plantilla: %v", one)
	}

	if code, obj, _ = f.send("POST", base+"/proposals", tok, `{"title":"x","template":"nada","files":[{"path":"a.txt","content":"a"}]}`); code != 422 || errCode(obj) != "unknown_template" {
		t.Errorf("una que no hay: %d %v", code, obj)
	}
	for want, body := range map[string]string{
		"## Qué pasaba": `{"title":"sin texto","template":"fallo","files":[{"path":"a.txt","content":"a"}]}`,
		"lo mío":        `{"title":"con texto","template":"fallo","body":"lo mío","files":[{"path":"b.txt","content":"b"}]}`,
	} {
		code, obj, _ = f.send("POST", base+"/proposals", tok, body)
		n, _ := obj["number"].(float64)
		if code != 201 || n == 0 {
			t.Fatalf("proponer: %d %v", code, obj)
		}
		_, obj, _ = f.send("GET", base+"/proposals/"+strconv.Itoa(int(n)), tok, "")
		if got, _ := obj["body"].(string); strings.TrimSpace(got) != want {
			t.Errorf("descripción: %q, quería %q", got, want)
		}
	}
}
