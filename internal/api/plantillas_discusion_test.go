package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/store"
)

func TestAPIPlantillasDeDiscusion(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	const path, text = ".jighub/DISCUSSION_TEMPLATE/preguntas.md", "## Qué intentas\n"
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op == "cat" && args["path"] == path {
			return map[string]any{"tx": 1, "path": path, "kind": "file", "size": len(text), "hash": "h", "mode": "0644",
				"content": text, "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, ""
		}
		return nil, "NotFound"
	})})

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

	code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/contributing", "", "")
	list, _ := obj["discussion_templates"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("contributing: %d %v", code, obj)
	}
	if one := list[0].(map[string]any); one["category"] != "preguntas" || one["body"] != text || one["path"] != path {
		t.Errorf("la plantilla: %v", one)
	}
}
