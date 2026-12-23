package api_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// jigConBorradores es un jigd falso: una carpeta con cambios en src/pagos y otra cuyo borrador no viene entero.
func jigConBorradores(op string, args map[string]any) (any, string) {
	project, _ := args["project"].(string)
	switch op {
	case "ping":
		return map[string]any{"capabilities": []string{}}, ""
	case "verify_status": // jh enjambre pregunta también por la verificación
		return map[string]any{"enabled": false, "tip": 2}, ""
	case "folders":
		return map[string]any{"project": project, "tip": 2, "trunk": map[string]any{"tip": 2}, "folders": []any{
			map[string]any{"folder": project + "-1", "agent": "otro", "state": "busy", "task": "arreglar el cobro", "base_tx": 1,
				"draft_total": 1, "paths": []string{"src/pagos/a.go"}},
			map[string]any{"folder": project + "-2", "agent": "grande", "state": "busy", "task": "renombrar todo", "base_tx": 1,
				"draft_total": 400, "paths": []string{"docs/x.md"}},
		}}, ""
	}
	return nil, "InvalidArgument"
}

// Quién está en una ruta y el aviso de que se va a tocar: lo que ve un miembro, lo que no ve quien no lo es, quién puede
// avisar, los topes, la caducidad y retirar el aviso.
func TestWhoIsOnAPathAndIntents(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, treeJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{JD: fakeJigd(t, jigConBorradores), SearchDB: f.pool, Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	f.projectRole(t, f.pub, f.bot, "contributor")

	for _, p := range []store.Project{f.priv, f.pub} {
		for tx, path := range []string{"src/pagos/a.go", "README.md"} {
			n := int64(tx + 1)
			if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: n, Parent: n - 1, Kind: "land", Agent: "claude-ana",
				Motive: "cambia " + path, Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
				t.Fatal(err)
			}
			if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: n}); err != nil {
				t.Fatal(err)
			}
			if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: n, Touches: []byte(`[{"path":"` + path + `","op":"add","size":1}]`)}); err != nil {
				t.Fatal(err)
			}
			if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: p.ID, TouchTip: n}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := f.pool.Exec(ctx, `WITH p AS (INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_name)
			VALUES ($1, 7, 'Cambia los pagos', 1, 'user', 'beto') RETURNING id),
		r AS (INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, 1, 1, 'beto' FROM p RETURNING id)
		INSERT INTO proposal_changes (revision_id, position, path, op) SELECT id, 0, 'src/pagos/a.go', 'modify' FROM r`, f.priv.ID); err != nil {
		t.Fatal(err)
	}

	fuera, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	soloLee := f.token(t, f.bot, f.ana, authz.ProjectRead)
	ajeno := f.token(t, fuera, fuera, authz.ProjectRead, authz.ProjectLand)

	// Quién puede avisar.
	for _, c := range []struct {
		base, token string
		want        int
	}{{priv, "", 401}, {priv, soloLee, 403}, {pub, ajeno, 403}, {priv, ajeno, 404}} {
		if code, obj, _ := f.send("POST", c.base+"/path-intents", c.token, `{"path":"src"}`); code != c.want {
			t.Errorf("avisar en %s: %d %v, quería %d", c.base, code, obj, c.want)
		}
	}
	for _, body := range []string{`{"path":""}`, `{"path":"../x"}`, `{"path":"src/*"}`, `{"path":"src","minutes":1}`, `{"path":"src","minutes":999}`,
		`{"path":"src","note":"` + strings.Repeat("no ", 70) + `"}`, `{"path":"src","agent":"beto"}`} {
		if code, obj, _ := f.send("POST", priv+"/path-intents", ana, body); code != 422 {
			t.Errorf("%s: %d %v", body, code, obj)
		}
	}

	code, obj, _ := f.send("POST", priv+"/path-intents", bot, `{"path":"/src/pagos/","note":"cambio el cobro"}`)
	if code != 200 || obj["intent"].(map[string]any)["agent"] != "claude-ana" || obj["intent"].(map[string]any)["path"] != "src/pagos" || len(obj["others"].([]any)) != 0 {
		t.Fatalf("avisar: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", priv+"/path-intents", ana, `{"path":"src","agent":"codex-2","minutes":5}`)
	if code != 200 || len(obj["others"].([]any)) != 1 || obj["others"].([]any)[0].(map[string]any)["agent"] != "claude-ana" {
		t.Fatalf("avisar encima de otro: %d %v", code, obj)
	}

	list := func(o map[string]any, key, field string) []string {
		var out []string
		all, _ := o[key].([]any)
		for _, x := range all {
			out = append(out, fmt.Sprint(x.(map[string]any)[field]))
		}
		return out
	}
	code, obj, _ = f.send("GET", priv+"/path-authors?path=src/pagos/a.go", bot, "")
	if code != 200 || obj["limited"] != nil || obj["incomplete"] != nil {
		t.Fatalf("miembro: %d %v", code, obj)
	}
	if got := list(obj, "intents", "agent"); !slices.Equal(got, []string{"claude-ana", "codex-2"}) {
		t.Errorf("avisos: %v", got)
	}
	if got := list(obj, "in_progress", "agent"); !slices.Equal(got, []string{"otro"}) {
		t.Errorf("en curso: %v", got)
	}
	if got, _ := obj["in_progress_unlisted"].([]any); len(got) != 1 || got[0] != "grande" {
		t.Errorf("borradores sin listar: %v", got)
	}
	if got := list(obj, "recent", "tx"); !slices.Equal(got, []string{"1"}) {
		t.Errorf("lo que entró: %v", got)
	}
	if got := list(obj, "proposals", "number"); !slices.Equal(got, []string{"7"}) || obj["proposals_total"] != float64(1) {
		t.Errorf("propuestas: %v %v", got, obj["proposals_total"])
	}

	// Quien no es miembro ve lo público y nada de lo que está sin entrar ni los avisos.
	if code, _, _ := f.send("POST", pub+"/path-intents", bot, `{"path":"src"}`); code != 200 {
		t.Fatalf("avisar en el público: %d", code)
	}
	code, obj, _ = f.send("GET", pub+"/path-authors?path=src", ajeno, "")
	if code != 200 || obj["limited"] != true || obj["intents"] != nil || obj["in_progress"] != nil || obj["in_progress_unlisted"] != nil || len(obj["recent"].([]any)) != 1 {
		t.Errorf("ajeno: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", priv+"/path-authors?path=src", ajeno, ""); code != 404 {
		t.Errorf("privado ajeno: %d", code)
	}

	// Tope por cuenta: el aviso que ya existe se renueva; uno más no cabe.
	for i := range 19 {
		if code, obj, _ := f.send("POST", priv+"/path-intents", bot, fmt.Sprintf(`{"path":"tope/%d"}`, i)); code != 200 {
			t.Fatalf("aviso %d: %d %v", i, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", priv+"/path-intents", bot, `{"path":"tope/uno-mas"}`); code != 429 || errCode(obj) != "intent_limit" {
		t.Errorf("tope: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/path-intents", bot, `{"path":"src/pagos","minutes":240}`); code != 200 {
		t.Errorf("renovar con el tope lleno: %d %v", code, obj)
	}

	// Retirar solo quita lo propio; lo vencido deja de verse.
	if code, _, _ := f.send("DELETE", priv+"/path-intents?path=src&agent=codex-2", bot, ""); code != 422 {
		t.Errorf("un token de agente no retira a nombre de otro: %d", code)
	}
	if code, _, _ := f.send("DELETE", priv+"/path-intents?path=src/pagos", bot, ""); code != 204 {
		t.Fatalf("retirar: %d", code)
	}
	code, obj, _ = f.send("GET", priv+"/path-authors?path=src/pagos", bot, "")
	if got := list(obj, "intents", "agent"); code != 200 || !slices.Equal(got, []string{"codex-2"}) {
		t.Errorf("tras retirar: %d %v", code, got)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE path_intents SET expires_at = now() - interval '1 minute' WHERE project_id = $1`, f.priv.ID); err != nil {
		t.Fatal(err)
	}
	code, obj, _ = f.send("GET", priv+"/path-authors?path=src/pagos", bot, "")
	if code != 200 || obj["intents"] != nil {
		t.Errorf("vencidos: %d %v", code, obj["intents"])
	}

	// Las notas de esa ruta llegan a quien la mira o avisa, si es miembro; las de otra carpeta, no.
	escribe := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	for _, base := range []string{priv, pub} {
		for _, body := range []string{`{"text":"el cobro pide la base","path":"src/pagos"}`, `{"text":"de otra carpeta","path":"docs"}`} {
			if code, obj, _ := f.send("POST", base+"/agent-notes", escribe, body); code != 201 {
				t.Fatalf("nota: %d %v", code, obj)
			}
		}
	}
	code, obj, _ = f.send("GET", priv+"/path-authors?path=src/pagos/a.go", bot, "")
	if got := list(obj, "notes", "path"); code != 200 || !slices.Equal(got, []string{"src/pagos"}) {
		t.Errorf("notas al mirar: %d %v", code, got)
	}
	code, obj, _ = f.send("POST", priv+"/path-intents", bot, `{"path":"src/pagos/a.go"}`)
	if got := list(obj, "notes", "path"); code != 200 || !slices.Equal(got, []string{"src/pagos"}) {
		t.Errorf("notas al avisar: %d %v", code, got)
	}
	code, obj, _ = f.send("GET", pub+"/path-authors?path=src/pagos", ajeno, "")
	if code != 200 || obj["notes"] != nil {
		t.Errorf("notas a quien no es miembro: %d %v", code, obj["notes"])
	}
}
