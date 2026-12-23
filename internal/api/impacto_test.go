package api_test

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tokens"
)

// GET /api/v1/search/impact: quién usa fuera lo que un @N cambia. Un proyecto privado ajeno que lo usa no sale ni cuenta, y el
// token acotado no alcanza más que lo suyo.
func TestAfectadosFueraAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	uno := map[string]string{
		"lib/go.mod":     "module example.com/lib\n",
		"lib/util/u.go":  "package util\n\nfunc Agujero() {}\n",
		"app/go.mod":     "module example.com/app\n\nrequire example.com/lib v1.0.0\n",
		"app/main.go":    "package main\n\nimport \"example.com/lib/util\"\n\nfunc main() { util.Agujero() }\n",
		"suelto/otro.go": "package otro\n\nfunc Nada() {}\n",
	}
	dos := maps.Clone(uno)
	dos["lib/util/u.go"] = "package util\n\nfunc Agujero(n int) {}\n"
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: uno}, {Agent: "ana", Motive: "pide n", Task: "t2", Files: dos}}})
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, treeJig{files: uno}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool, Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	vecino, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: "vecino", Name: "Vecino", JigdProject: "vecino", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	touch := func(p store.Project, tx int64, op string, files map[string]string, paths ...string) {
		t.Helper()
		var touches []map[string]any
		for _, path := range paths {
			touches = append(touches, map[string]any{"path": path, "op": op, "size": len(files[path])})
		}
		raw, _ := json.Marshal(touches)
		if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: tx}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: tx, Touches: raw}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: p.ID, TouchTip: tx}); err != nil {
			t.Fatal(err)
		}
		svc := &symbols.Service{Q: f.q}
		for _, path := range paths {
			if symbols.LangOf(path) != "" {
				if err := svc.IndexContent(ctx, p, path, uint64(tx), []byte(files[path])); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	// La biblioteca es pública y quien la usa, privado.
	touch(f.pub, 1, "add", uno, "lib/go.mod", "lib/util/u.go")
	touch(f.pub, 2, "modify", dos, "lib/util/u.go")
	touch(f.priv, 1, "add", uno, "app/go.mod", "app/main.go")
	touch(vecino, 1, "add", uno, "suelto/otro.go")

	impact := func(token, query string) (int, string, map[string]any) {
		code, obj, _ := f.send("GET", "/api/v1/search/impact?project=acme/abierto&"+query, token, "")
		raw, _ := json.Marshal(obj)
		return code, string(raw), obj
	}

	if code, _, _ := impact("", "change=2"); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, raw, _ := impact(ana, "change=@2")
	if code != 200 || !strings.Contains(raw, `"what":"signature"`) || !strings.Contains(raw, `"path":"app/main.go"`) || !strings.Contains(raw, `"certainty":"sure"`) {
		t.Fatalf("con acceso a todo: %d %s", code, raw)
	}
	if code, raw, _ = impact(ana, ""); code != 400 {
		t.Fatalf("sin change ni proposal: %d %s", code, raw)
	}
	if code, raw, _ = impact(ana, "change=9"); code != 404 {
		t.Fatalf("un @N que no está: %d %s", code, raw)
	}
	blind := func(who, token string) {
		t.Helper()
		code, raw, obj := impact(token, "change=2")
		if code != 200 || obj["searched"].(float64) != 1 || strings.Contains(raw, "cerrado") || strings.Contains(raw, "app/main.go") ||
			obj["next"] != nil || len(obj["unsearched"].([]any)) != 0 {
			t.Fatalf("%s: %d %s", who, code, raw)
		}
	}
	blind("sin acceso al privado", f.token(t, f.beto, f.beto, authz.ProjectRead))
	only, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: []authz.Action{authz.ProjectRead},
		ProjectIDs: []uuid.UUID{f.pub.ID, vecino.ID}})
	if err != nil {
		t.Fatal(err)
	}
	blind("token acotado", only)
	other, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "otro", Permissions: []authz.Action{authz.ProjectRead},
		ProjectIDs: []uuid.UUID{vecino.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, raw, _ = impact(other, "change=2"); code != 404 {
		t.Fatalf("token sin el proyecto del cambio: %d %s", code, raw)
	}

	// La variante por propuesta: la misma firma, sin entrar al tronco. Mismas reglas de quién se ve.
	author := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	body, _ := json.Marshal(map[string]any{"title": "Pide n", "base_tx": 1, "files": []map[string]any{{"path": "lib/util/u.go", "content": dos["lib/util/u.go"]}}})
	if code, o, _ := f.send("POST", "/api/v1/projects/acme/abierto/proposals", author, string(body)); code != 201 {
		t.Fatalf("proponer: %d %v", code, o)
	}
	code, raw, _ = impact(ana, "proposal=1")
	if code != 200 || !strings.Contains(raw, `"proposal":1`) || !strings.Contains(raw, `"what":"signature"`) || !strings.Contains(raw, `"path":"app/main.go"`) {
		t.Fatalf("propuesta, con acceso a todo: %d %s", code, raw)
	}
	code, raw, obj := impact(f.token(t, f.beto, f.beto, authz.ProjectRead), "proposal=1")
	if code != 200 || obj["searched"].(float64) != 1 || strings.Contains(raw, "cerrado") || strings.Contains(raw, "app/main.go") {
		t.Fatalf("propuesta, sin acceso al privado: %d %s", code, raw)
	}
	if code, raw, _ = impact(ana, "proposal=9"); code != 404 {
		t.Fatalf("una propuesta que no existe: %d %s", code, raw)
	}
	if code, raw, _ = impact(ana, "proposal=1&change=2"); code != 400 {
		t.Fatalf("change y proposal a la vez: %d %s", code, raw)
	}
}

// treeJig es apiJig con los archivos de @1.
type treeJig struct {
	apiJig
	files map[string]string
}

func (j treeJig) ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error) {
	if c, ok := j.files[path]; ok {
		return []byte(c), jigd.CatInfo{}, nil
	}
	return j.apiJig.ReadFile(ctx, project, tx, path, maxBytes)
}
