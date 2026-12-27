package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// README de perfil y fijados: la fuente (campo o proyecto `perfil`), el saneado del markdown, los permisos y que solo se fijen públicos.
func TestPerfilReadmeYFijados(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña de «equipo»
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	jig, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: eq.ID, Slug: "jig"})
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}

	// Editor: solo la propia cuenta.
	expect(t, e.get(t, "/ajustes/perfil"), 200, "Ajustes de la cuenta", "README", "Fijado 1", "equipo/jig")
	if w := anon.get(t, "/u/ana/presentacion"); w.Code != http.StatusSeeOther {
		t.Errorf("sin sesión el editor pide entrar: %d", w.Code)
	}
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)
	if w := other.get(t, "/u/ana/presentacion"); w.Code != http.StatusForbidden {
		t.Errorf("otra persona no edita el perfil de Ana: %d", w.Code)
	}
	if w := other.cpost(t, "/u/ana/presentacion", url.Values{"readme": {"# Mío"}}); w.Code != http.StatusForbidden {
		t.Errorf("otra persona no guarda en el perfil de Ana: %d", w.Code)
	}

	// Sin proyecto `perfil` manda el campo; el markdown se sanea y lo fijado sale como tarjeta.
	md := "# Hola desde el campo\n\nUn <script>alert(1)</script> [enlace](javascript:alert(2)) **fuerte**.\n"
	if w := e.cpost(t, "/u/ana/presentacion", url.Values{"readme": {md}, "fijado1": {jig.ID.String()}}); w.Code != http.StatusSeeOther {
		t.Fatalf("guardar la presentación: %d", w.Code)
	}
	b := expect(t, anon.get(t, "/u/ana"), 200, "Hola desde el campo", "<strong>fuerte</strong>", "Fijados", "equipo/jig")
	if strings.Contains(b, "<script>alert(1)") || strings.Contains(b, `href="javascript:`) {
		t.Errorf("el README del perfil no se sanea: %.600s", b)
	}
	expect(t, e.get(t, "/u/ana"), 200, "Editar perfil")
	if strings.Contains(body(anon.get(t, "/u/ana")), "Editar perfil") {
		t.Error("el botón de editar es solo de la propia cuenta")
	}

	// Un tope de caracteres; lo guardado no cambia.
	long := strings.Repeat("a", 10001)
	e.cpost(t, "/u/ana/presentacion", url.Values{"readme": {long}})
	if u, _ := e.q.GetUserByHandle(ctx, "ana"); !strings.HasPrefix(u.ProfileReadme, "# Hola desde el campo") {
		t.Errorf("un README demasiado largo no se guarda: %d caracteres", len(u.ProfileReadme))
	}

	// Solo se fijan proyectos públicos y que la cuenta pueda fijar.
	priv, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: eq.ID, Slug: "secreto", Name: "secreto", JigdProject: "secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/u/ana/presentacion", url.Values{"readme": {md}, "fijado1": {priv.ID.String()}})
	if n := pinCount(t, e, "ana"); n != 1 {
		t.Errorf("un privado no se fija (y lo anterior se conserva): %d fijados", n)
	}
	if strings.Contains(body(e.get(t, "/ajustes/perfil")), "secreto") {
		t.Error("el editor no ofrece proyectos privados")
	}
	// Si lo fijado deja de ser público, deja de mostrarse.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='private' WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body(anon.get(t, "/u/ana")), "Fijados") {
		t.Error("un fijado que ya no es público no se muestra")
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}

	// El proyecto `perfil` de la organización que se llama como la persona manda sobre el campo.
	home, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "ana", Name: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: home.ID, UserID: mustUser(t, e, "ana").ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	pp, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: home.ID, Slug: "perfil", Name: "perfil", JigdProject: "jig", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	b = expect(t, anon.get(t, "/u/ana"), 200, `id="u-hola"`)
	if strings.Contains(b, "Hola desde el campo") || strings.Contains(b, "<script>alert(1)") {
		t.Errorf("con proyecto perfil, el campo no se usa y el README se sanea: %.500s", b)
	}
	expect(t, e.get(t, "/ajustes/perfil"), 200, "ana/perfil", "no se usa")
	// Un proyecto `perfil` privado no se enseña a quien no lo puede leer, y tampoco cae al campo.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='private' WHERE id=$1`, pp.ID); err != nil {
		t.Fatal(err)
	}
	if b := body(anon.get(t, "/u/ana")); strings.Contains(b, `id="u-hola"`) || strings.Contains(b, "Hola desde el campo") {
		t.Errorf("un perfil privado no se enseña ni cae al campo: %.300s", b)
	}
	// Otra persona que no es miembro de la organización «ana» no hereda ese proyecto.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, pp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `DELETE FROM org_members WHERE org_id=$1`, home.ID); err != nil {
		t.Fatal(err)
	}
	if b := body(anon.get(t, "/u/ana")); strings.Contains(b, `id="u-hola"`) || !strings.Contains(b, "Hola desde el campo") {
		t.Errorf("sin ser miembro de la organización, vale el campo: %.300s", b)
	}
}

func TestPerfilDeAgenteYOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana := mustUser(t, e, "ana")
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	jig, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: eq.ID, Slug: "jig"})
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}

	// Agente: lo edita su responsable, no otra persona.
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/u/robot/ajustes", url.Values{"publico": {"on"}})
	expect(t, e.cpost(t, "/u/robot/presentacion", url.Values{"readme": {"Migra bases de datos."}, "fijado1": {jig.ID.String()}}), 303)
	expect(t, anon.get(t, "/u/robot"), 200, "Migra bases de datos.", "equipo/jig")
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	other := &env{h: e.h, q: e.q, srv: e.srv, service: e.service, pl: e.pl}
	other.sessionFor(t, beto.ID)
	if w := other.cpost(t, "/u/robot/presentacion", url.Values{"readme": {"mío"}}); w.Code != http.StatusForbidden {
		t.Errorf("otra persona no edita a un agente ajeno: %d", w.Code)
	}

	// Organización: solo los dueños.
	if w := other.get(t, "/orgs/equipo/presentacion"); w.Code != http.StatusForbidden {
		t.Errorf("quien no es dueño no edita la organización: %d", w.Code)
	}
	expect(t, e.get(t, "/orgs/equipo/presentacion"), 200, "Presentación de Equipo", "proyecto llamado perfil en esta organización")
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"readme": {"## Quiénes somos\n\nHacemos **jig**."}, "fijado1": {jig.ID.String()}}), 303)
	expect(t, anon.get(t, "/equipo"), 200, "Quiénes somos", "<strong>jig</strong>", "Fijados")
	expect(t, e.get(t, "/equipo"), 200, "Editar presentación")
	if strings.Contains(body(anon.get(t, "/equipo")), "Editar presentación") {
		t.Error("el botón de editar la organización es de sus dueños")
	}
	// «Editar perfil» es una sola página, con los fijados dentro, y se llega desde el menú de la cuenta.
	page := expect(t, e.get(t, "/ajustes/perfil"), 200, "Fijado 1", "Tu perfil", "Guardar perfil")
	// «Tu perfil» no es la página en la que se está.
	_, link, found := strings.Cut(page, `<a class="cab-op" href="/u/`)
	if opening, _, _ := strings.Cut(link, ">"); !found || strings.Contains(opening, "aria-current") {
		t.Errorf("menú de la cuenta, «Tu perfil»: %v %q", found, opening)
	}
}

func pinCount(t *testing.T, e *env, handle string) int {
	t.Helper()
	var n int
	if err := e.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM profile_pins p JOIN users u ON u.id = p.owner_user_id WHERE u.handle = $1`, handle).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
