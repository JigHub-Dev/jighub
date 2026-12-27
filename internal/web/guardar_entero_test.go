package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/store"
)

// cortar hace fallar las filas nuevas de una tabla que cumplan when.
func (e *env) cortar(t *testing.T, tabla, when string) {
	t.Helper()
	e.sql(t, `CREATE FUNCTION cortar() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'cortado'; END $$`)
	e.sql(t, `CREATE TRIGGER cortar BEFORE INSERT ON `+tabla+` FOR EACH ROW WHEN (`+when+`) EXECUTE FUNCTION cortar()`)
}

// Los formularios del perfil y de la presentación guardan todo o nada.
func TestLaPresentacionSeGuardaEnteraONada(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	jig, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: eq.ID, Slug: "jig"})
	e.sql(t, `UPDATE projects SET visibility='public' WHERE id=$1`, jig.ID)
	// El mismo proyecto fijado dos veces solo lo rechaza el guardado de los fijados, después de otras partes.
	form := func(extra url.Values) url.Values {
		out := url.Values{"readme": {"Texto nuevo"}, "fijado1": {jig.ID.String()}, "fijado2": {jig.ID.String()}}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	quieta := func(que string) {
		t.Helper()
		u, _ := e.q.GetUserByHandle(ctx, "ana")
		if u.DisplayName != "Ana" || u.ProfileReadme != "" || u.ProfileHidden {
			t.Errorf("%s: la cuenta cambió a medias: %q %q %v", que, u.DisplayName, u.ProfileReadme, u.ProfileHidden)
		}
		o, _ := e.q.GetOrgBySlug(ctx, "equipo")
		if o.Name != "Equipo" || o.Description != "" || o.ProfileReadme != "" {
			t.Errorf("%s: la organización cambió a medias: %q %q %q", que, o.Name, o.Description, o.ProfileReadme)
		}
	}
	perfil := url.Values{"display_name": {"Ana Nueva"}, "visibilidad_perfil": {"1"}, "oculto": {"on"}}
	expect(t, e.cpost(t, "/ajustes/perfil", form(perfil)), http.StatusUnprocessableEntity)
	quieta("fijar dos veces en el perfil")
	expect(t, e.cpost(t, "/u/ana/presentacion", form(nil)), http.StatusUnprocessableEntity)
	quieta("fijar dos veces en la presentación")
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", form(url.Values{"descripcion": {"Otra"}})), http.StatusUnprocessableEntity)
	quieta("fijar dos veces en la organización")
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", form(url.Values{"descripcion": {"Otra"}, "nombre": {"Otro nombre"}})), http.StatusUnprocessableEntity)
	quieta("fijar dos veces al cambiar el nombre de la organización")

	// Un fallo en lo último tampoco deja lo anterior.
	e.cortar(t, "profile_links", "true")
	perfil["readme"], perfil["enlace_etiqueta"], perfil["enlace_url"] = []string{"Texto nuevo"}, []string{"Blog"}, []string{"https://example.com"}
	if w := e.cpost(t, "/ajustes/perfil", perfil); w.Code == http.StatusSeeOther {
		t.Fatalf("con la base fallando no se da por guardado: %d", w.Code)
	}
	quieta("fallo al guardar los enlaces")

	// Sin fallos entra todo.
	e.sql(t, `DROP TRIGGER cortar ON profile_links`)
	expect(t, e.cpost(t, "/ajustes/perfil", perfil), http.StatusSeeOther)
	if u, _ := e.q.GetUserByHandle(ctx, "ana"); u.DisplayName != "Ana Nueva" || u.ProfileReadme != "Texto nuevo" || !u.ProfileHidden {
		t.Errorf("guardar el perfil: %q %q %v", u.DisplayName, u.ProfileReadme, u.ProfileHidden)
	}
	expect(t, e.cpost(t, "/orgs/equipo/presentacion", url.Values{"readme": {"Somos"}, "fijado1": {jig.ID.String()}, "descripcion": {"Otra"}, "nombre": {"Otro nombre"}}), http.StatusSeeOther)
	if o, _ := e.q.GetOrgBySlug(ctx, "equipo"); o.Name != "Otro nombre" || o.Description != "Otra" || o.ProfileReadme != "Somos" {
		t.Errorf("guardar la organización: %q %q %q", o.Name, o.Description, o.ProfileReadme)
	}
}

// Una discusión no queda abierta sin su texto, tampoco la de una versión.
func TestNoSeAbreUnaDiscusionSinTexto(t *testing.T) {
	m := newModEnv(t)
	const base = "/equipo/jig/versiones"
	expect(t, m.owner.cpost(t, base, url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"publicar"}}), http.StatusSeeOther)
	m.owner.cortar(t, "conv_events", "NEW.kind = 'described'")
	nueva := url.Values{"categoria": {"general"}, "titulo": {"Una duda"}, "texto": {"El texto de la duda."}}
	if w := m.owner.cpost(t, "/equipo/jig/discusiones", nueva); w.Header().Get("Location") != "/equipo/jig/discusiones/nueva" {
		t.Errorf("no se abre y vuelve al formulario: %d %q", w.Code, w.Header().Get("Location"))
	}
	m.owner.cpost(t, base+"/v1/discusion", url.Values{})
	if n := countRows(t, m.owner, `SELECT count(*) FROM discussions`); n != 0 {
		t.Fatalf("quedaron %d discusiones sin texto", n)
	}
	m.owner.sql(t, `DROP TRIGGER cortar ON conv_events`)
	expect(t, m.owner.cpost(t, "/equipo/jig/discusiones", nueva), http.StatusSeeOther)
	expect(t, m.owner.cpost(t, base+"/v1/discusion", url.Values{}), http.StatusSeeOther)
	if n := countRows(t, m.owner, `SELECT count(*) FROM conv_comments WHERE subject_kind = 'discussion' AND role = 'description' AND body <> ''`); n != 2 {
		t.Fatalf("las dos entran con su texto: %d", n)
	}
}
