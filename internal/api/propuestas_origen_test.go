package api_test

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// forkJig es apiJig con un derivado («derivado», en @2) que desde su corte añadió `added` archivos.
type forkJig struct {
	apiJig
	added   int
	content string // lo que traen los archivos nuevos; vacío es un texto cualquiera
}

func (j *forkJig) DiffRange(context.Context, string, uint64, uint64, string, bool) (jigd.Diff, error) {
	var d jigd.Diff
	for i := range j.added {
		d.Files = append(d.Files, jigd.FileDiff{Path: "nuevo" + strconv.Itoa(i), Op: "add"})
	}
	return d, nil
}

func (j *forkJig) ReadFile(ctx context.Context, project string, tx uint64, path string, max int64) ([]byte, jigd.CatInfo, error) {
	if project == "derivado" && tx == 2 && strings.HasPrefix(path, "nuevo") {
		return []byte(cmp.Or(j.content, "del derivado\n")), jigd.CatInfo{}, nil
	}
	return j.apiJig.ReadFile(ctx, project, tx, path, max)
}

func (j *forkJig) Log(context.Context, string, uint64, uint64, int) (jigd.LogResult, error) {
	return jigd.LogResult{Tip: 2}, nil
}

// conDerivado arma la API con un derivado de acme/abierto en el que ana es mantenedora.
func conDerivado(t *testing.T, visibility string) (*fixture, *forkJig) {
	t.Helper()
	f := setup(t)
	ctx := context.Background()
	fork, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: "derivado", Name: "Derivado", JigdProject: "derivado", Visibility: visibility})
	if err != nil {
		t.Fatal(err)
	}
	cut := int64(1)
	if err := f.q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: fork.ID, OriginProjectID: &f.pub.ID, OriginTx: &cut}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: fork.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	cs := conv.New(f.pool, f.q)
	jd := &forkJig{added: 1}
	svc := proposals.New(f.pool, f.q, jd, cs, nil)
	svc.SetAccess(authz.New(f.q))
	cs.Register(svc.Kind())
	f.a.SetProposals(api.ProposalTools{Props: svc})
	return f, jd
}

const (
	rutaPropuestas = "/api/v1/projects/acme/abierto/proposals"
	desdeDerivado  = `{"title":"Del derivado","source":{"project":"acme/derivado"}}`
	confirmado     = `{"title":"Del derivado","source":{"project":"acme/derivado","confirm_private":true}}`
)

func TestProponerDesdeUnDerivadoPrivadoPideConfirmarYSoloLeerYProponer(t *testing.T) {
	f, jd := conDerivado(t, "private")
	justo := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)

	code, o, _ := f.send("POST", rutaPropuestas, justo, desdeDerivado)
	if code != 422 || errCode(o) != "confirm_private_required" {
		t.Fatalf("sin confirmar: %d %v", code, o)
	}
	code, o, _ = f.send("POST", rutaPropuestas, justo, confirmado)
	if code != 201 || o["number"].(float64) != 1 {
		t.Fatalf("con leer y proponer basta: %d %v", code, o)
	}
	jd.added = 2
	code, o, _ = f.send("POST", rutaPropuestas+"/1/versions", justo, `{"version":1,"source":{"project":"acme/derivado"}}`)
	if code != 422 || errCode(o) != "confirm_private_required" {
		t.Fatalf("la versión nueva también se confirma: %d %v", code, o)
	}
	code, o, _ = f.send("POST", rutaPropuestas+"/1/versions", justo, `{"version":1,"source":{"project":"acme/derivado","confirm_private":true}}`)
	if code != 200 || o["version"].(float64) != 2 {
		t.Fatalf("versión nueva: %d %v", code, o)
	}
}

// Repetir la del derivado devuelve la abierta; con cambios u otro título no se junta ni se abre otra.
func TestRepetirLaPropuestaDelDerivadoNoAbreOtra(t *testing.T) {
	f, jd := conDerivado(t, "private")
	justo := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	if code, o, _ := f.send("POST", rutaPropuestas, justo, confirmado); code != 201 {
		t.Fatalf("la primera: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", rutaPropuestas, justo, confirmado); code != 200 || o["already_open"] != true || o["number"].(float64) != 1 {
		t.Fatalf("repetida: %d %v", code, o)
	}
	otroTitulo := strings.Replace(confirmado, "Del derivado", "Otro", 1)
	if code, o, _ := f.send("POST", rutaPropuestas, justo, otroTitulo); code != 409 || errCode(o) != "proposal_exists" {
		t.Errorf("otro título: %d %v", code, o)
	}
	jd.added = 2
	if code, o, _ := f.send("POST", rutaPropuestas, justo, confirmado); code != 409 || errCode(o) != "proposal_exists" {
		t.Errorf("otros cambios: %d %v", code, o)
	}
}

func TestUnTokenConMenosAlcanceNoProponeDesdeElDerivado(t *testing.T) {
	f, _ := conDerivado(t, "private")
	soloLee := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, o, _ := f.send("POST", rutaPropuestas, soloLee, confirmado); code != 403 {
		t.Errorf("sin project.propose: %d %v", code, o)
	}
	sinLeer := f.token(t, f.ana, f.ana, authz.ProjectPropose)
	if code, o, _ := f.send("POST", rutaPropuestas, sinLeer, confirmado); code != 404 || errCode(o) != "not_found" {
		t.Errorf("sin leer el derivado: %d %v", code, o)
	}
}

// Un derivado que no se puede leer, o que se lee pero en el que no se entran cambios, contesta lo mismo que uno que no existe.
func TestElDerivadoAjenoContestaComoElQueNoExiste(t *testing.T) {
	f, _ := conDerivado(t, "private")
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose)
	ajeno := func() {
		t.Helper()
		_, nada, _ := f.send("POST", rutaPropuestas, beto, `{"title":"x","source":{"project":"acme/nada","confirm_private":true}}`)
		code, o, _ := f.send("POST", rutaPropuestas, beto, confirmado)
		if code != 422 || errCode(o) != "invalid" || o["error"].(map[string]any)["message"] != nada["error"].(map[string]any)["message"] {
			t.Errorf("derivado ajeno: %d %v (el que no existe: %v)", code, o, nada)
		}
		if _, o, _ := f.send("GET", "/api/v1/proposal-sources?jig_project=derivado", beto, ""); len(o["sources"].([]any)) != 0 {
			t.Errorf("se lo ofrece: %v", o)
		}
	}
	ajeno() // no lo lee
	ctx := context.Background()
	fork, err := f.q.GetProject(ctx, store.GetProjectParams{OrgID: f.org.ID, Slug: "derivado"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: fork.ID, UserID: &f.beto.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	ajeno() // lo lee, pero no es suyo
}

func TestLosDerivadosPosiblesDicenElDestinoYElRango(t *testing.T) {
	f, _ := conDerivado(t, "private")
	justo := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	code, o, _ := f.send("GET", "/api/v1/proposal-sources?jig_project=derivado", justo, "")
	if code != 200 || len(o["sources"].([]any)) != 1 {
		t.Fatalf("fuentes: %d %v", code, o)
	}
	s := o["sources"].([]any)[0].(map[string]any)
	if s["source"] != "acme/derivado" || s["destination"] != "acme/abierto" || s["from"].(float64) != 1 || s["to"].(float64) != 2 || s["confirm_private"] != true {
		t.Errorf("fuente: %v", s)
	}
	if code, _, _ := f.send("GET", "/api/v1/proposal-sources?jig_project=derivado", "", ""); code != 401 {
		t.Errorf("sin token: %d", code)
	}
}

func TestElTopeDeArchivosDiceCuantoSobra(t *testing.T) {
	f, jd := conDerivado(t, "public")
	justo := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose)
	jd.added = proposals.MaxFiles + 1
	code, o, _ := f.send("POST", rutaPropuestas, justo, desdeDerivado)
	if code != 422 || !strings.Contains(o["error"].(map[string]any)["message"].(string), "sobran 1") {
		t.Errorf("desde un derivado: %d %v", code, o)
	}
	files := strings.TrimSuffix(strings.Repeat(`{"path":"a","content":""},`, 2*proposals.MaxFiles+3), ",")
	code, o, _ = f.send("POST", rutaPropuestas, justo, `{"title":"x","files":[`+files+`]}`)
	if code != 422 || !strings.Contains(o["error"].(map[string]any)["message"].(string), "sobran 3") {
		t.Errorf("con files: %d %v", code, o)
	}
	if code, o, _ = f.send("POST", rutaPropuestas, justo, `{"title":"x","patch":"p","source":{"project":"acme/derivado"}}`); code != 422 {
		t.Errorf("source con patch: %d %v", code, o)
	}
}

// agenteEnDerivado es el agente de ana, contribuidor en el derivado privado.
func agenteEnDerivado(t *testing.T) (*fixture, store.Project) {
	t.Helper()
	f, _ := conDerivado(t, "private")
	ctx := context.Background()
	fork, err := f.q.GetProject(ctx, store.GetProjectParams{OrgID: f.org.ID, Slug: "derivado"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: fork.ID, UserID: &f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	return f, fork
}

// noLlega comprueba que al agente con ese token el derivado privado le contesta lo mismo que uno que no existe.
func noLlega(t *testing.T, f *fixture, token string) {
	t.Helper()
	_, nada, _ := f.send("POST", rutaPropuestas, token, `{"title":"x","source":{"project":"acme/nada","confirm_private":true}}`)
	code, o, _ := f.send("POST", rutaPropuestas, token, confirmado)
	if code != 422 || errCode(o) != "invalid" || o["error"].(map[string]any)["message"] != nada["error"].(map[string]any)["message"] {
		t.Errorf("derivado al que no llega: %d %v (el que no existe: %v)", code, o, nada)
	}
}

func TestUnAgenteProponeDesdeElDerivadoSiSuTokenLoAlcanza(t *testing.T) {
	f, _ := agenteEnDerivado(t)
	if code, o, _ := f.send("POST", rutaPropuestas, f.token(t, f.bot, f.ana, authz.ProjectPropose), confirmado); code != 404 {
		t.Errorf("sin leer: %d %v", code, o)
	}
	corto, _, err := f.tok.Create(context.Background(), f.caller(f.ana), tokens.CreateInput{Owner: f.bot, Name: "solo-original",
		Permissions: []authz.Action{authz.ProjectRead, authz.ProjectPropose}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	noLlega(t, f, corto) // sin ese proyecto
	code, o, _ := f.send("POST", rutaPropuestas, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectPropose), confirmado)
	if code != 201 {
		t.Fatalf("con el derivado al alcance: %d %v", code, o)
	}
}

func TestUnAgenteNoProponeLoQueSuResponsableNoPuedeCambiar(t *testing.T) {
	f, fork := agenteEnDerivado(t)
	token := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectPropose)
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: fork.ID, UserID: &f.ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	noLlega(t, f, token)
}

// De dónde salió solo lo recibe quien puede leer ese derivado, y la orden de subir otra versión, solo quien la propuso y
// todavía puede.
func TestElOrigenLoVeQuienLeeElDerivadoYLaOrdenEsDeQuienPropuso(t *testing.T) {
	f, _ := conDerivado(t, "private")
	ctx := context.Background()
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose, authz.UserRead)
	if code, o, _ := f.send("POST", rutaPropuestas, ana, confirmado); code != 201 {
		t.Fatalf("proponer: %d %v", code, o)
	}
	const orden = "jh proponer --derivado acme/derivado --propuesta 1 --de 1 --publicar-privado"
	ve := func(quien, token string, origen bool, esperada string) {
		t.Helper()
		code, o, _ := f.send("GET", rutaPropuestas+"/1", token, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", quien, code, o)
		}
		s, hay := o["source"].(map[string]any)
		if hay != origen {
			t.Errorf("%s: origen %v", quien, o["source"])
		}
		if hay && (s["project"] != "acme/derivado" || cmp.Or(s["new_version_command"], any("")) != esperada) {
			t.Errorf("%s: origen %v", quien, s)
		}
		if !origen && strings.Contains(fmt.Sprint(o), "acme/derivado") {
			t.Errorf("%s: nombra el derivado: %v", quien, o)
		}
		code, o, _ = f.send("GET", rutaPropuestas+"/1/missing", token, "")
		if code != 200 || cmp.Or(o["new_version_command"], any("")) != esperada {
			t.Errorf("%s, lo que falta: %d %v", quien, code, o)
		}
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead)
	ve("quien la propuso", ana, true, orden)
	ve("anónimo", "", false, "")
	ve("quien no lee el derivado", beto, false, "")
	soloOriginal, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo-original",
		Permissions: []authz.Action{authz.ProjectRead, authz.ProjectPropose}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	ve("su token sin el derivado", soloOriginal, false, "")

	// Con cambios pedidos, «lo que espera por mí» da la orden.
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.beto.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if code, o, _ := f.send("POST", rutaPropuestas+"/1/verdicts", beto, `{"version":1,"verdict":"request_changes","body":"falta algo"}`); code != 201 {
		t.Fatalf("pedir cambios: %d %v", code, o)
	}
	code, o, _ := f.send("GET", "/api/v1/user/waiting?kind=pide_cambios", ana, "")
	if code != 200 || !strings.Contains(fmt.Sprint(o["items"]), orden) {
		t.Errorf("lo que espera por quien la propuso: %d %v", code, o)
	}

	fork, err := f.q.GetProject(ctx, store.GetProjectParams{OrgID: f.org.ID, Slug: "derivado"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.User{f.beto, f.ana} { // los dos quedan como lectores del derivado
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: fork.ID, UserID: &u.ID, Role: "reader"}); err != nil {
			t.Fatal(err)
		}
	}
	ve("quien lee el derivado y no la propuso", beto, true, "")
	ve("quien la propuso y ya no entra cambios en él", ana, true, "")
	code, o, _ = f.send("GET", "/api/v1/user/waiting?kind=pide_cambios", ana, "")
	if code != 200 || strings.Contains(fmt.Sprint(o["items"]), "jh proponer") {
		t.Errorf("sin poder entrar en el derivado no hay orden: %d %v", code, o)
	}
}
