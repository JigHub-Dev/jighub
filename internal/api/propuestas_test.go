package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// apiJig es un jigd mínimo: un tronco vacío en @1 donde ninguna ruta existe.
type apiJig struct {
	landErr error
}

// conReglas es un `[scan]` que jig no pudo leer: hay reglas y jighub frena todo (reglaclaves).
var conReglas = map[string]any{"error": "jig.toml: [scan] no se entiende"}

func (apiJig) ProjectInfo(context.Context, string) (jigd.Info, error) {
	raw, err := json.Marshal(conReglas)
	return jigd.Info{Scan: raw}, err
}

func (apiJig) ReadFile(context.Context, string, uint64, string, int64) ([]byte, jigd.CatInfo, error) {
	return nil, jigd.CatInfo{}, &jigd.Error{Op: "cat", Code: "NotFound", Message: "no existe"}
}
func (apiJig) Tree(context.Context, string, uint64, string) (jigd.Tree, error) {
	return jigd.Tree{}, nil
}
func (apiJig) Log(context.Context, string, uint64, uint64, int) (jigd.LogResult, error) {
	return jigd.LogResult{Tip: 1}, nil
}
func (apiJig) DiffAll(context.Context, string, any) (jigd.Diff, error) { return jigd.Diff{}, nil }
func (apiJig) DiffRange(context.Context, string, uint64, uint64, string, bool) (jigd.Diff, error) {
	return jigd.Diff{}, nil
}
func (j apiJig) Land(context.Context, jigd.LandInput) (jigd.Landed, error) {
	return jigd.Landed{}, j.landErr
}
func (apiJig) ActAsAllowed(context.Context, string) (bool, error) { return true, nil }
func (apiJig) VerifyStatus(context.Context, string) (jigd.VerifyStatus, error) {
	return jigd.VerifyStatus{Enabled: true, Mode: "idle"}, nil
}
func (apiJig) GraftRehearsal(context.Context, jigd.GraftInput) (jigd.Rehearsal, error) {
	return jigd.Rehearsal{}, nil
}
func (apiJig) Approval(context.Context, string, string) (jigd.Approval, error) {
	return jigd.Approval{}, &jigd.Error{Op: "approval", Code: "NotFound", Message: "no existe"}
}

// Sin cupo de troncos: las propuestas de esta prueba se quedan sin tronco corto.
func (apiJig) Trunks(context.Context, string) (jigd.TrunksResult, error) {
	return jigd.TrunksResult{}, nil
}
func (apiJig) TrunkCreate(context.Context, string, jigd.TrunkCreateInput) error {
	return &jigd.Error{Op: "trunk_create", Code: "TrunkLimit", Message: "no caben más troncos"}
}
func (apiJig) TrunkClose(context.Context, string, jigd.TrunkCloseInput) error { return nil }
func (apiJig) CloseRetiredTrunk(context.Context, string, jigd.TrunkCloseInput) error {
	return nil
}
func (apiJig) Graft(context.Context, jigd.GraftInput) (jigd.Grafted, error) {
	return jigd.Grafted{}, nil
}

func TestProposalsAPI(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	jd := &apiJig{}
	svc := proposals.New(f.pool, f.q, jd, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	base := "/api/v1/projects/acme/abierto/proposals"

	// Sin token no se propone; un token de solo lectura tampoco.
	if code, _, _ := f.send("POST", base, "", `{"title":"x"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, o, _ := f.send("POST", base, reader, `{"title":"x","files":[{"path":"a.txt","content":"a"}]}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("token de solo lectura: %d %v", code, o)
	}
	// Un token de propuesta (project.read y project.propose, nada más) sube un cambio.
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	code, o, _ := f.send("POST", base, tok, `{"title":"Una guía","body":"Cuenta cómo.","files":[{"path":"docs/guia.md","content":"# Guía\n"},{"path":"bin/x","content_base64":"IyEvYmluL3No"}]}`)
	if code != 201 || o["number"] != float64(1) || o["state"] != "open" || o["files"] != float64(2) || o["author"] != "beto" {
		t.Fatalf("crear: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base, tok, `{"title":"Mala","files":[{"path":"../fuera","content":"x"}]}`); code != 422 || errCode(o) != "invalid" {
		t.Fatalf("ruta mala: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base, tok, `{"title":"Parche roto","patch":"esto no es un parche"}`); code != 422 {
		t.Fatalf("parche roto: %d %v", code, o)
	}
	// Se lee sin cuenta (proyecto público), con cambios y comprobaciones.
	code, o, _, _ = f.get(base+"/1", "")
	if code != 200 || o["title"] != "Una guía" || len(o["changes"].([]any)) != 2 || len(o["checks"].([]any)) == 0 {
		t.Fatalf("leer: %d %v", code, o)
	}
	code, o, _, _ = f.get(base, "")
	if code != 200 || len(o["data"].([]any)) != 1 {
		t.Fatalf("lista: %d %v", code, o)
	}
	// «autor:yo» es quien llama, como en la web.
	if code, o, _, _ = f.get(base+"?q=autor:yo", tok); code != 200 || len(o["data"].([]any)) != 1 {
		t.Fatalf("autor:yo: %d %v", code, o)
	}
	// La conversación: se lee sin cuenta y para escribir hace falta project.comment.
	if code, o, _ := f.send("POST", base+"/1/comments", tok, `{"body":"sin permiso"}`); code != 403 {
		t.Fatalf("comentar sin project.comment: %d %v", code, o)
	}
	talk := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, o, _ := f.send("POST", base+"/1/comments", talk, `{"body":"¿Y el índice?","path":"docs/guia.md","side":"new","line":1}`); code != 201 {
		t.Fatalf("comentar una línea: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/comments", talk, `{"body":"x","path":"no/esta.md","line":1,"side":"new"}`); code != 422 {
		t.Fatalf("línea que no existe: %d %v", code, o)
	}
	if code, o, arr, _ := f.get(base+"/1/comments", ""); code != 200 || len(arr) != 1 {
		t.Fatalf("leer la conversación: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/1", ""); code != 200 || o["body"] != "Cuenta cómo." {
		t.Fatalf("el detalle trae la descripción: %d %v", code, o)
	}
	if code, o, _, _ := f.get(base+"/1?diff=docs/guia.md", ""); code != 200 || !strings.Contains(fmt.Sprint(o["changes"]), "+# Guía") {
		t.Fatalf("el detalle trae el diff pedido: %d %v", code, o)
	}
	// Quien no puede hacer land no une; quien sí puede, con project.land.
	if code, _, _ := f.send("POST", base+"/1/merge", tok, `{}`); code != 403 {
		t.Fatalf("unir sin land: %d", code)
	}
	// Una versión nueva y cerrar: la autora puede; otra persona sin land no.
	if code, o, _ := f.send("POST", base+"/1/versions", tok, `{"version":1,"files":[{"path":"docs/guia.md","content":"# Guía v2\n"}],"note":"v2"}`); code != 200 || o["version"] != float64(2) || fmt.Sprint(o["dropped"]) != "[bin/x]" {
		t.Fatalf("versión nueva: %d %v", code, o)
	}
	// Sin decir de qué versión parte no entra; partiendo de una vieja, 409 que dice cuál es la de ahora.
	if code, o, _ := f.send("POST", base+"/1/versions", tok, `{"files":[{"path":"docs/guia.md","content":"# Guía v3\n"}]}`); code != 422 || errCode(o) != "version_required" {
		t.Fatalf("versión sin base: %d %v", code, o)
	}
	code, o, _ = f.send("POST", base+"/1/versions", tok, `{"version":1,"files":[{"path":"docs/guia.md","content":"# Guía v3\n"}]}`)
	if code != 409 || errCode(o) != "version_changed" {
		t.Fatalf("versión sobre una vieja: %d %v", code, o)
	}
	if d, _ := o["error"].(map[string]any)["details"].(map[string]any); d["version"] != float64(2) || d["seen"] != float64(1) || fmt.Sprint(d["changed"]) != "[bin/x docs/guia.md]" { // la v2 no trae bin/x: lo quita
		t.Fatalf("detalles del 409: %v", o)
	}
	if code, o, _ := f.send("POST", base+"/1/close", tok, `{}`); code != 200 || o["state"] != "closed" {
		t.Fatalf("cerrar: %d %v", code, o)
	}
	// Reabrir: un token de solo lectura no; la autora que la cerró, sí; ya abierta, no.
	if code, o, _ := f.send("POST", base+"/1/reopen", reader, `{}`); code != 403 {
		t.Fatalf("reabrir con solo lectura: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/reopen", tok, `{}`); code != 200 || o["state"] != "open" {
		t.Fatalf("la autora reabre la que cerró: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/reopen", tok, `{}`); code != 422 || errCode(o) != "invalid" {
		t.Fatalf("reabrir una abierta: %d %v", code, o)
	}
	// La que cierra quien puede unir no la reabre la autora, y se le dice por qué; quien une, sí.
	owner := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	if code, o, _ := f.send("POST", base+"/1/close", owner, `{}`); code != 200 || o["state"] != "closed" {
		t.Fatalf("cerrar como quien une: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/reopen", tok, `{}`); code != 403 || !strings.Contains(fmt.Sprint(o), "quien puede unir") {
		t.Fatalf("la autora no reabre la que cerró quien une: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/reopen", owner, `{}`); code != 200 || o["state"] != "open" {
		t.Fatalf("quien une la reabre: %d %v", code, o)
	}
	// A quien ya puede proponer no se le dice que le falta ese permiso: la propuesta no es suya.
	ajena, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "ajena", DisplayName: "Ajena"})
	if err != nil {
		t.Fatal(err)
	}
	other := f.token(t, ajena, ajena, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	if code, o, _ := f.send("POST", base+"/1/draft", other, `{}`); code != 403 || !strings.Contains(fmt.Sprint(o), "no es tuya") || strings.Contains(fmt.Sprint(o), "(project.propose)") {
		t.Fatalf("la propuesta de otra: %d %v", code, o)
	}
	// Un choque al unir llega como 409 con los archivos, el porqué y qué hacer.
	jd.landErr = &jigd.Error{Op: "land", Code: "Conflict", Message: "choca", Details: json.RawMessage(`{"reason":"merge","tip":5,"conflicts":[{"path":"docs/guia.md","base_hash":"","mine_hash":"a","theirs_hash":"b","txs":[4]}]}`)}
	// Sin decir qué versión se revisó, o diciendo una que ya no es, no se une.
	if code, o, _ := f.send("POST", base+"/1/merge", owner, `{}`); code != 422 || errCode(o) != "version_required" {
		t.Fatalf("unir sin versión: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/merge", owner, `{"version":99}`); code != 409 || errCode(o) != "version_changed" {
		t.Fatalf("unir una versión que no es: %d %v", code, o)
	}
	_, cur, _, _ := f.get(base+"/1", "")
	seen := `{"version":` + fmt.Sprint(cur["version"]) + `}`
	code, o, _ = f.send("POST", base+"/1/merge", owner, seen)
	if code != 409 || errCode(o) != "needs_update" {
		t.Fatalf("unir con choque: %d %v", code, o)
	}
	details, _ := json.Marshal(o["error"].(map[string]any)["details"])
	want := `{"conflicts":[{"path":"docs/guia.md","txs":[4],"why":"la propuesta y principal crearon este archivo con contenido distinto"}],"next":` + strconv.Quote(proposals.NextStep) + `,"tip":5}`
	if string(details) != want {
		t.Fatalf("detalles:\n%s\nse esperaba\n%s", details, want)
	}
	if code, o, _ := f.send("POST", base+"/1/close", tok, `{}`); code != 200 || o["state"] != "closed" {
		t.Fatalf("cerrar al final: %d %v", code, o)
	}
	if code, _, _ := f.send("POST", base+"/99/close", tok, `{}`); code != 404 {
		t.Fatalf("inexistente: %d", code)
	}
	// Un borrador: estado `draft`, sale en su filtro y no en las listas, y pasa a abierta al marcarla lista.
	code, o, _ = f.send("POST", base, tok, `{"title":"Aún no","draft":true,"files":[{"path":"docs/b.md","content":"b\n"}]}`)
	if code != 201 || o["state"] != "draft" || o["draft"] != true {
		t.Fatalf("borrador: %d %v", code, o)
	}
	if code, o, _, _ = f.get(base+"?state=draft", ""); code != 200 || len(o["data"].([]any)) != 1 {
		t.Fatalf("lista de borradores: %d %v", code, o)
	}
	if code, o, _, _ = f.get(base+"?q="+"is:lista", ""); code != 200 || len(o["data"].([]any)) != 0 {
		t.Fatalf("un borrador no está lista: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/2/ready", tok, `{}`); code != 200 || o["state"] != "open" || o["draft"] != false {
		t.Fatalf("marcar lista: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/2/draft", tok, `{}`); code != 200 || o["state"] != "draft" {
		t.Fatalf("volver a borrador: %d %v", code, o)
	}
}

// Ataque: millones de entradas vacías en `files`. Se corta al decodificar y la petición cuenta aunque se rechace.
func TestAttackHugeFileListIsCutAndCounted(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	base := "/api/v1/projects/acme/abierto/proposals"
	fuera, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "ajena", DisplayName: "Ajena"})
	if err != nil {
		t.Fatal(err)
	}
	// El tope bajo es el de quien no es de la organización.
	tok := f.token(t, fuera, fuera, authz.ProjectRead, authz.ProjectPropose)
	huge := `{"files":[` + strings.Repeat("{},", 100_000) + `{}]}`
	for i := range proposals.OutsideAttempts {
		if code, o, _ := f.send("POST", base, tok, huge); code != 422 || errCode(o) != "invalid" {
			t.Fatalf("petición %d: %d %v", i, code, o)
		}
	}
	if code, o, _ := f.send("POST", base, tok, huge); code != 429 {
		t.Fatalf("las rechazadas también cuentan: %d %v", code, o)
	}
}

// Un issue de un proyecto en duda no se nombra ni se ofrece cerrar a quien no es su dueño, aunque lo mantenga.
func TestMergeFixesIgnoranElProyectoEnDuda(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	l := labels.New(f.q, cs)
	iss := issues.New(f.pool, f.q, cs, l)
	// Para nombrar un issue de otro proyecto la capa web pone CanUserRead. Aquí dice siempre que sí: lo que esconde el proyecto en
	// duda tiene que ser el permiso de la API.
	iss.CanUserRead = func(context.Context, uuid.UUID, uuid.UUID) bool { return true }
	f.a.SetIssues(api.IssueTools{Issues: iss, Conv: cs, Labels: l})
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	owner := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand)
	if code, o, _ := f.send("POST", "/api/v1/projects/acme/cerrado/issues", owner, `{"title":"Secreto"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, o)
	}
	const project = "/api/v1/projects/acme/abierto"
	code, o, _ := f.send("POST", project+"/proposals", owner, `{"title":"Errata","body":"fixes cerrado#1","files":[{"path":"a.txt","content":"a\n"}]}`)
	if code != 201 {
		t.Fatalf("propuesta: %d %v", code, o)
	}
	path := project + "/proposals/" + fmt.Sprint(o["number"])
	fixes := func() int {
		t.Helper()
		code, o, _, _ := f.get(path, owner)
		if code != 200 {
			t.Fatalf("%d %v", code, o)
		}
		list, _ := o["fixes"].([]any)
		return len(list)
	}
	if n := fixes(); n != 1 {
		t.Fatalf("antes de la duda: %d", n)
	}
	if _, err := f.q.HoldProject(context.Background(), store.HoldProjectParams{ID: f.priv.ID, JigdProject: f.priv.JigdProject, SeenMs: 5}); err != nil {
		t.Fatal(err)
	}
	if n := fixes(); n != 0 {
		t.Fatalf("en duda: %d", n)
	}
}

// El detalle de una propuesta dice qué issues se cerrarían al unirla quien pregunta: la API une cerrando todo lo que puede.
func TestProposalSaysWhatMergingCloses(t *testing.T) {
	f := setup(t)
	f.withIssues()
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	const project = "/api/v1/projects/acme/abierto"
	owner := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand)
	if code, o, _ := f.send("POST", project+"/issues", owner, `{"title":"Uno"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, o)
	}
	code, o, _ := f.send("POST", project+"/proposals", owner, `{"title":"Errata","body":"fixes #1","files":[{"path":"a.txt","content":"a\n"}]}`)
	if code != 201 {
		t.Fatalf("propuesta: %d %v", code, o)
	}
	path := project + "/proposals/" + fmt.Sprint(o["number"])
	for token, closes := range map[string]bool{"": false, owner: true} {
		code, o, _, _ := f.get(path, token)
		fixes, _ := o["fixes"].([]any)
		if code != 200 || len(fixes) != 1 || fixes[0].(map[string]any)["closes"] != closes || fixes[0].(map[string]any)["number"] != float64(1) {
			t.Fatalf("token %v: %d %v", token != "", code, o["fixes"])
		}
	}

	// La descripción cambia entre leerla y unir: cierra solo lo pedido por su número.
	if code, o, _ := f.send("POST", project+"/issues", owner, `{"title":"Dos"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", path, owner, `{"body":"fixes #1, fixes #3"}`); code != 200 {
		t.Fatalf("cambiar la descripción: %d %v", code, o)
	}
	merge := func(path, in string) (map[string]bool, string, string) {
		t.Helper()
		_, cur, _, _ := f.get(path, owner)
		code, o, _ := f.send("POST", path+"/merge", owner, `{"version":`+fmt.Sprint(cur["version"])+in+`}`)
		if code != 200 {
			t.Fatalf("unir: %d %v", code, o)
		}
		closes := map[string]bool{}
		for _, x := range o["fixes"].([]any) {
			fx := x.(map[string]any)
			closes[fmt.Sprint(fx["number"])] = fx["closes"].(bool)
		}
		var stored string
		if err := f.pool.QueryRow(context.Background(), "SELECT coalesce(string_agg(c->>'number', ',' ORDER BY c->>'number'), '') FROM change_marks, jsonb_array_elements(closes) c WHERE proposal = $1", int(cur["number"].(float64))).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		note, _ := o["fixes_note"].(string)
		return closes, note, stored
	}
	closes, note, stored := merge(path, `,"close_fixes":["1"]`)
	if !closes["1"] || closes["3"] || note != "" || stored != "1" {
		t.Fatalf("solo lo pedido: %v %q %q", closes, note, stored)
	}

	// Sin lista no cierra ninguno, y lo dice.
	code, o, _ = f.send("POST", project+"/proposals", owner, `{"title":"Otra","body":"fixes #3","files":[{"path":"b.txt","content":"b\n"}]}`)
	if code != 201 {
		t.Fatalf("propuesta: %d %v", code, o)
	}
	closes, note, stored = merge(project+"/proposals/"+fmt.Sprint(o["number"]), "")
	if closes["3"] || !strings.Contains(note, "close_fixes") || !strings.Contains(note, "--cierra 3") || stored != "" {
		t.Fatalf("sin lista: %v %q %q", closes, note, stored)
	}
}
