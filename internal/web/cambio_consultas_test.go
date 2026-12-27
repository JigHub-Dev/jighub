package web_test

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// volatil es lo que cambia solo de una respuesta a otra, sin que cambie nada.
var volatil = []*regexp.Regexp{
	regexp.MustCompile(`(name="csrf[^"]*" value=|nonce=|content=)"[^"]*"`),
	regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`),
	regexp.MustCompile(`datetime="[^"]*"|title="[^"]*\d{1,2}:\d{2}[^"]*"|hace [^<"]*`),
}

// volcar deja cada página en JIGHUB_VOLCAR, para comparar las de antes y después de un cambio de código.
func volcar(t *testing.T, nombre string, codigo int, cuerpo string) {
	t.Helper()
	dir := os.Getenv("JIGHUB_VOLCAR")
	if dir == "" {
		return
	}
	for _, re := range volatil {
		cuerpo = re.ReplaceAllString(cuerpo, "X")
	}
	if err := os.WriteFile(filepath.Join(dir, nombre+".html"), []byte(fmt.Sprintf("%d\n%s", codigo, strings.ReplaceAll(cuerpo, ">", ">\n"))), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Lo que pide hoy la página a quien más ve: consultas y viajes a la base (lo que va junto en un lote es un viaje). Al entrar,
// sesión y permisos se leen juntos; por eso va un permiso que a la dueña no le haría falta, sin viaje de más.
const (
	topeConsultasDuena = 80
	topeIdasDuena      = 13
)

// La página de un cambio pide lo justo, y lo que enseña a cada quien no depende de cuánto pide.
func TestPaginaDeUnCambioPideLoJusto(t *testing.T) {
	e, contador := countingEnv(t)
	e.login(t) // ana, dueña
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	bea, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bea.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "Robot", ResponsibleUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	for tx, agent := range map[int]string{1: "robot", 2: "ana"} {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, human, motive, task, folder, files, has_notes, landed_at)
			VALUES ($1, $2, $3, 'land', $4, 'bea', 'motivo', 't', 'f', 1, false, now() - interval '1 hour')`, p.ID, tx, tx-1, agent)
	}
	if err := autoria.Registrar(ctx, e.q, p.ID, 2, ana.ID, bea.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &bea.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	// Otros nombres que han trabajado aquí: un carril, una sesión suya, el nombre de antes de luis y un agente.
	nombres := func(n ...string) {
		e.sql(t, `INSERT INTO trunk_counts (project_id, kind, name_hash, name, changes, last_tx)
			SELECT $1, 'agent', sha256(convert_to(n, 'UTF8')), n, 1, 2 FROM unnest($2::text[]) n ON CONFLICT DO NOTHING`, p.ID, n)
	}
	e.sql(t, `INSERT INTO renamed_names (kind, slug, subject) VALUES ('user', 'luisito', $1)`, luis.ID)
	nombres("carril-a", "carril-b/sub", "luisito", "robot")
	if w := e.postForm(t, "/equipo/jig/issues", url.Values{"titulo": {"Lo pedido"}, "texto": {"cuerpo"}}); w.Code != 303 {
		t.Fatalf("crear issue: %d %s", w.Code, body(w))
	}
	const cambio = "/equipo/jig/cambio/2"
	// La primera vista siembra las etiquetas de la organización, y ya las ofrece.
	if primera := expect(t, e.get(t, cambio), 200); !strings.Contains(primera, ">documentación</option>") {
		t.Error("la primera vista no ofrece el juego recién sembrado")
	}
	labels, err := e.q.ListOrgLabels(ctx, org.ID)
	if err != nil || len(labels) < 3 {
		t.Fatalf("etiquetas: %d %v", len(labels), err)
	}
	for _, a := range []struct {
		label     int
		kind, key string
	}{{0, "land", "2"}, {0, "land", "1"}, {1, "land", "1"}} {
		if _, err := e.q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: labels[a.label].ID, ProjectID: p.ID, SubjectKind: a.kind, SubjectKey: a.key, AppliedBy: "ana"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.q.CreateLabel(ctx, store.CreateLabelParams{OrgID: org.ID, ProjectID: &p.ID, Name: "propia-del-proyecto", Color: "112233", Description: "d"}); err != nil {
		t.Fatal(err)
	}
	if w := e.postForm(t, cambio+"/comentarios", url.Values{"body": {"Mira @bea esto de @robot en #1"}}); w.Code != 303 {
		t.Fatalf("comentar: %d %s", w.Code, body(w))
	}
	if w := e.postForm(t, cambio+"/revision", url.Values{"estado": {"ok"}, "body": {"bien"}}); w.Code != 303 {
		t.Fatalf("revisar: %d %s", w.Code, body(w))
	}

	pedidas, idas := 0, 0
	medir := func(quien string) string {
		t.Helper()
		e.get(t, cambio) // lo que se guarda por @N ya está
		var codigo int
		var pagina string
		antes := contador.idas
		by := contador.during(func() {
			w := e.get(t, cambio)
			codigo, pagina = w.Code, body(w)
		})
		pedidas, idas = total(by), contador.idas-antes
		var detalle []string
		for _, n := range slices.Sorted(maps.Keys(by)) {
			detalle = append(detalle, fmt.Sprintf("%2d %s", by[n], n))
		}
		t.Logf("%s: %d, %d consultas en %d idas\n%s\nviajes:\n%s", quien, codigo, pedidas, idas, strings.Join(detalle, "\n"), strings.Join(contador.viajes, "\n"))
		volcar(t, quien, codigo, pagina)
		return pagina
	}

	duena := medir("duena")
	if pedidas > topeConsultasDuena || idas > topeIdasDuena {
		t.Errorf("la dueña: %d consultas en %d idas; los topes son %d y %d", pedidas, idas, topeConsultasDuena, topeIdasDuena)
	}
	for _, quiero := range []string{labels[0].Name, "propia-del-proyecto", `<a href="/u/ana"><span class="agente">`, "Mira ", "Lo pedido"} {
		if !strings.Contains(duena, quiero) {
			t.Errorf("la dueña no ve %q", quiero)
		}
	}
	if _, err := e.q.RemoveLabel(ctx, store.RemoveLabelParams{LabelID: labels[0].ID, ProjectID: p.ID, SubjectKind: "land", SubjectKey: "2"}); err != nil {
		t.Fatal(err)
	}
	if sin := expect(t, e.get(t, cambio), 200); !strings.Contains(sin, ">"+labels[0].Name+"</option>") {
		t.Error("la etiqueta quitada no vuelve a ofrecerse")
	}
	e.sessionFor(t, bea.ID)
	medir("miembro")

	// Quien no ve el proyecto, no ve el cambio; hecho público, sí, y al volver a privado deja de verlo al momento.
	e.sessionFor(t, luis.ID)
	expect(t, e.get(t, cambio), 404)
	e.cookie = nil
	if w := e.get(t, cambio); w.Code == 200 {
		t.Fatal("sin sesión se ve un cambio de un proyecto privado")
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, luis.ID)
	ajeno := medir("ajeno")
	if strings.Contains(ajeno, `action="`+cambio+`/etiquetas"`) || strings.Contains(ajeno, "propia-del-proyecto") {
		t.Error("quien no puede escribir ve el selector de etiquetas")
	}
	e.cookie = nil
	medir("anonimo")
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, luis.ID)
	expect(t, e.get(t, cambio), 404)
}
