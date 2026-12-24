package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// POST /issues/{n}/transfer: pide project.land en los dos proyectos y un destino que no se puede leer es como uno que no existe.
func TestIssueTransferAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	src := "/api/v1/projects/acme/abierto"
	dst := "/api/v1/projects/acme/cerrado"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)

	if code, obj, _ := f.send("POST", src+"/issues", maint, `{"title":"Se va a otro proyecto","body":"Ver #1 y @ana"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/1/comments", maint, `{"body":"Un comentario que viaja"}`); code != 201 {
		t.Fatalf("comentar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues", maint, `{"title":"Se queda"}`); code != 201 {
		t.Fatalf("crear segundo: %d %v", code, obj)
	}

	// sin sesión, sin permiso de entrar cambios o sin cuerpo no se transfiere
	if code, _, _ := f.send("POST", src+"/issues/1/transfer", "", `{"project":"cerrado"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _ := f.send("POST", src+"/issues/1/transfer", noLand, `{"project":"cerrado"}`); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/1/transfer", maint, `{}`); code != 422 || errCode(obj) != "invalid" {
		t.Fatalf("sin destino: %d %v", code, obj)
	}
	// el mismo proyecto y uno que no existe
	if code, obj, _ := f.send("POST", src+"/issues/1/transfer", maint, `{"project":"abierto"}`); code != 422 || errCode(obj) != "invalid" {
		t.Fatalf("mismo proyecto: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/1/transfer", maint, `{"project":"no-existe"}`); code != 404 || errCode(obj) != "not_found" {
		t.Fatalf("destino inexistente: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues/99/transfer", maint, `{"project":"cerrado"}`); code != 404 {
		t.Fatalf("issue inexistente: %d %v", code, obj)
	}
	// beto entra cambios en `abierto` pero no lee `cerrado`: para él no existe, y el issue no se mueve
	if code, obj, _ := f.send("POST", src+"/issues/1/transfer", beto, `{"project":"cerrado"}`); code != 404 {
		t.Fatalf("destino que no se lee: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", src+"/issues/1", "", ""); code != 200 || obj["state"] != "open" {
		t.Fatalf("no debió cambiar: %d %v", code, obj)
	}

	// ana sí: el issue nace en el destino con sus comentarios y el de origen se cierra y apunta al nuevo
	code, obj, _ := f.send("POST", src+"/issues/1/transfer", maint, `{"project":"cerrado"}`)
	if code != 201 || obj["number"].(float64) != 1 || obj["project"] != "cerrado" || obj["org"] != "acme" || obj["transferred_from"] != "abierto#1" {
		t.Fatalf("transferir: %d %v", code, obj)
	}
	if obj["state"] != "open" || obj["carried_comments"].(float64) != 1 {
		t.Fatalf("el nuevo llega abierto y con su comentario: %v", obj)
	}
	code, nuevo, _ := f.send("GET", dst+"/issues/1", maint, "")
	if code != 200 || nuevo["title"] != "Se va a otro proyecto" {
		t.Fatalf("el nuevo en el destino: %d %v", code, nuevo)
	}
	if thread, _ := nuevo["thread"].([]any); len(thread) != 1 {
		t.Fatalf("el comentario viajó: %v", nuevo["thread"])
	}
	code, viejo, _ := f.send("GET", src+"/issues/1", maint, "")
	moved, _ := viejo["moved_to"].(map[string]any)
	if code != 200 || viejo["state"] != "closed" || viejo["state_reason"] != "not_planned" || moved["project"] != "cerrado" || moved["number"].(float64) != 1 {
		t.Fatalf("el de origen queda cerrado y apunta al nuevo: %d %v", code, viejo)
	}
	// quien no lee el destino no ve a dónde fue
	if code, anon, _ := f.send("GET", src+"/issues/1", "", ""); code != 200 || anon["moved_to"] != nil {
		t.Fatalf("moved_to no debe revelar un proyecto privado: %d %v", code, anon)
	}
	// un comentario en el viejo no se publica donde nadie lo verá: dice dónde comentar
	if code, obj, _ := f.send("POST", src+"/issues/1/comments", maint, `{"body":"tarde"}`); code != 409 || !strings.Contains(fmt.Sprint(obj), "cerrado#1") {
		t.Fatalf("comentar el movido: %d %v", code, obj)
	}
	// ni acompañando una reapertura (MCP update_issue): no se publica nada ni se reabre
	if code, obj, _ := f.send("PATCH", src+"/issues/1", maint, `{"state":"open","comment":"tarde"}`); code != 409 || !strings.Contains(fmt.Sprint(obj), "cerrado#1") {
		t.Fatalf("reabrir el movido con comentario: %d %v", code, obj)
	}
	code, viejo, _ = f.send("GET", src+"/issues/1", maint, "")
	if code != 200 || viejo["state"] != "closed" || strings.Contains(fmt.Sprint(viejo["thread"]), "tarde") {
		t.Fatalf("el movido no se toca: %d %v", code, viejo)
	}
	// un issue ya transferido no se transfiere otra vez; el otro sigue donde estaba
	if code, obj, _ := f.send("POST", src+"/issues/1/transfer", maint, `{"project":"cerrado"}`); code != 409 || errCode(obj) != "conflict" {
		t.Fatalf("doble transferencia: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", src+"/issues/2", "", ""); code != 200 || obj["state"] != "open" {
		t.Fatalf("el otro issue no se toca: %d %v", code, obj)
	}
}

// Un cierre por `fixes abierto#1` desde un proyecto privado: quien no lo lee no recibe el @N, ni el proyecto, ni el motivo.
func TestIssueClosedFromPrivateProjectHidesTheLand(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := issues.New(f.pool, f.q, c, l)
	f.a.SetIssues(api.IssueTools{Issues: svc, Conv: c, Labels: l})
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	src := "/api/v1/projects/acme/abierto"
	if code, obj, _ := f.send("POST", src+"/issues", maint, `{"title":"Lo arreglan desde dentro"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	ctx := context.Background()
	// Solo un agente con cuenta cierra en otro proyecto, y el land por socket es suyo porque alguien vinculó el nombre.
	robot, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "robot", DisplayName: "Robot"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: f.org.ID, Names: []string{"robot"}, UserID: robot.ID, CreatedBy: robot.ID}); err != nil {
		t.Fatal(err)
	}
	cp := conv.Project{ID: f.priv.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: "cerrado"}
	if err := svc.Reconcile(ctx, f.priv, cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 0}); err != nil {
		t.Fatal(err)
	}
	// En otro proyecto solo cierra lo confirmado al unir: la marca de jighub, con su cierre.
	svc.Jig = entradoPor("robot")
	mark, err := issues.Marcar(ctx, f.q, f.priv.ID, robot.ID, 1, []issues.Confirmado{{Project: f.pub.ID, Number: 1}}, issues.Entra{Agent: "robot"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.priv.ID, Tx: 1, Kind: "land", Agent: "robot", Motive: "secreto; fixes abierto#1 " + mark,
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Second), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reconcile(ctx, f.priv, cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: 1}); err != nil {
		t.Fatal(err)
	}
	code, obj, _ := f.send("GET", src+"/issues/1", "", "")
	lands, _ := obj["lands"].([]any)
	if code != 200 || obj["state"] != "closed" || obj["closed_by_tx"] != nil || obj["closed_by_project"] != nil || len(lands) != 1 {
		t.Fatalf("anónimo: %d %v", code, obj)
	}
	land := lands[0].(map[string]any)
	if land["hidden"] != true || land["tx"].(float64) != 0 || land["project"] != nil || land["motive"] != nil || land["agent"] != nil {
		t.Fatalf("land oculto: %v", land)
	}
	if code, obj, _ := f.send("GET", src+"/issues/1", maint, ""); code != 200 || obj["closed_by_project"] != "cerrado" || obj["closed_by_tx"].(float64) != 1 {
		t.Fatalf("quien lee los dos: %d %v", code, obj)
	}
}

// entradoPor es un jig que dice que todo @N lo entró esa cuenta.
type entradoPor string

func (e entradoPor) Show(context.Context, string, uint64) (jigd.Show, error) {
	return jigd.Show{Record: jigd.Record{Agent: string(e)}}, nil
}

func (e entradoPor) Approval(context.Context, string, string) (jigd.Approval, error) {
	return jigd.Approval{}, nil
}

func (e entradoPor) DiffStat(context.Context, string, uint64) (jigd.Diff, error) {
	return jigd.Diff{}, nil
}

// Un token limitado a un proyecto no cierra en otro aunque su dueña pueda: al unir, `Cierra cerrado#1` no se confirma.
func TestProjectTokenDoesNotCloseElsewhere(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	l := labels.New(f.q, cs)
	iss := issues.New(f.pool, f.q, cs, l)
	iss.CanUserRead = func(context.Context, uuid.UUID, uuid.UUID) bool { return true }
	f.a.SetIssues(api.IssueTools{Issues: iss, Conv: cs, Labels: l})
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand}
	owner := f.token(t, f.ana, f.ana, perms...)
	if code, o, _ := f.send("POST", "/api/v1/projects/acme/cerrado/issues", owner, `{"title":"De otro"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, o)
	}
	limited, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: perms, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	const project = "/api/v1/projects/acme/abierto"
	code, o, _ := f.send("POST", project+"/proposals", limited, `{"title":"Errata","body":"Cierra cerrado#1","files":[{"path":"a.txt","content":"a\n"}]}`)
	if code != 201 {
		t.Fatalf("propuesta: %d %v", code, o)
	}
	number := int(o["number"].(float64))
	path := project + "/proposals/" + fmt.Sprint(number)
	_, cur, _, _ := f.get(path, limited)
	code, o, _ = f.send("POST", path+"/merge", limited, `{"version":`+fmt.Sprint(cur["version"])+`,"close_fixes":["cerrado#1"]}`)
	if code != 200 {
		t.Fatalf("unir: %d %v", code, o)
	}
	var stored int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM change_marks, jsonb_array_elements(closes) c WHERE proposal = $1", number).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Fatalf("la unión quedó con %d cierres que el token no alcanza", stored)
	}
	if code, o, _, _ := f.get("/api/v1/projects/acme/cerrado/issues/1", owner); code != 200 || o["state"] != "open" {
		t.Fatalf("issue: %d %v", code, o["state"])
	}
}
