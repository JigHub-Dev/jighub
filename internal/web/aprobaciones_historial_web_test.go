package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

// El jigd de juguete de vivo_test.go trae A3 (pendiente, bea, zona pagos), A2 (aprobada, entró como @7, decidió ana) y A4
// (pendiente, de ana). Sus filtros se aplican en jighub, no en jigd, así que valen contra ese jigd que ignora los argumentos.
func TestApprovalsHistoryPageFiltersAndLinks(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t) // «ana»: dueña
	b := body(e.get(t, "/equipo/jig/aprobaciones/historial"))
	for _, want := range []string{
		"Historial de aprobaciones", `id="A3"`, `id="A2"`, `id="A4"`, "cambia el cobro", "pendiente", "aprobada, entró",
		"pagos/cobro.go", "Zona", "Decidió", "ana", "Entró como", `href="/equipo/jig/cambio/7"`, "Tardó", "en decidirse",
		`name="estado"`, `name="zona"`, `name="agente"`, `name="decidio"`, `name="q"`, "3 de 3 aprobaciones",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("historial: falta %q", want)
		}
	}
	if strings.Contains(b, "Más antiguas") || strings.Contains(b, "Quitar filtros") {
		t.Error("con tres aprobaciones y sin filtros no hay paginación ni «Quitar filtros»")
	}
	// La más nueva primero: A4, A3, A2.
	if i4, i3, i2 := strings.Index(b, `id="A4"`), strings.Index(b, `id="A3"`), strings.Index(b, `id="A2"`); !(i4 < i3 && i3 < i2) {
		t.Errorf("orden: A4=%d A3=%d A2=%d", i4, i3, i2)
	}
	// Desde Aprobaciones se llega al historial.
	if a := body(e.get(t, "/equipo/jig/aprobaciones")); !strings.Contains(a, `href="/equipo/jig/aprobaciones/historial"`) {
		t.Error("Aprobaciones enlaza al historial completo")
	}
	for _, c := range []struct {
		query    string
		want     []string
		wantNot  []string
		summary  string
		hasClear bool
	}{
		{"estado=aprobada", []string{`id="A2"`}, []string{`id="A3"`, `id="A4"`}, "1 de 1 aprobación según los filtros (hay 3 en total)", true},
		{"estado=pendiente&agente=bea", []string{`id="A3"`}, []string{`id="A2"`, `id="A4"`}, "", true},
		{"zona=pagos", []string{`id="A3"`, `id="A4"`}, []string{`id="A2"`}, "", true},
		{"decidio=ana", []string{`id="A2"`}, []string{`id="A3"`}, "", true},
		{"q=cobro", []string{`id="A3"`}, []string{`id="A2"`, `id="A4"`}, "", true},
		{"q=ya+decidido", []string{`id="A2"`}, []string{`id="A3"`}, "", true},
	} {
		got := body(e.get(t, "/equipo/jig/aprobaciones/historial?"+c.query))
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("?%s: falta %q", c.query, w)
			}
		}
		for _, w := range c.wantNot {
			if strings.Contains(got, w) {
				t.Errorf("?%s: no debía salir %q", c.query, w)
			}
		}
		if c.summary != "" && !strings.Contains(got, c.summary) {
			t.Errorf("?%s: falta el resumen %q", c.query, c.summary)
		}
		if c.hasClear && !strings.Contains(got, "Quitar filtros") {
			t.Errorf("?%s: con un filtro puesto se ofrece quitarlo", c.query)
		}
	}
	// El filtro puesto se ve en su selector (no solo funciona).
	if got := body(e.get(t, "/equipo/jig/aprobaciones/historial?zona=pagos")); !strings.Contains(got, `<option value="pagos" selected`) {
		t.Error("el selector de zona conserva lo elegido")
	}
	// Sin coincidencias: estado vacío que dice qué hacer, no una lista vacía.
	got := body(e.get(t, "/equipo/jig/aprobaciones/historial?q=nadaquecoincida"))
	if !strings.Contains(got, "Ninguna aprobación cumple esos filtros") || strings.Contains(got, `class="aprob-lista"`) {
		t.Error("sin coincidencias se explica y se ofrece quitar los filtros")
	}
	// Un cursor viejo o un estado inventado no rompen la página.
	if w := e.get(t, "/equipo/jig/aprobaciones/historial?antes=zzz&estado=inventado"); w.Code != http.StatusOK {
		t.Errorf("parámetros rotos: %d", w.Code)
	}
	// Con cursor se ofrece volver al principio.
	if got := body(e.get(t, "/equipo/jig/aprobaciones/historial?antes=A4")); !strings.Contains(got, "Volver a las más nuevas") || strings.Contains(got, `id="A4"`) || !strings.Contains(got, `id="A3"`) {
		t.Error("el cursor deja fuera A4 y ofrece volver a las más nuevas")
	}
}

func TestApprovalsHistoryIsForMembers(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	w := e.get(t, "/equipo/jig/aprobaciones/historial")
	b := body(w)
	if w.Code != http.StatusOK || !strings.Contains(b, "El historial es de los miembros") {
		t.Fatalf("el anónimo ve un aviso, no el historial: %d", w.Code)
	}
	for _, leak := range []string{"cambia el cobro", "pagos/cobro.go", "ya decidido"} {
		if strings.Contains(b, leak) {
			t.Errorf("el anónimo no debe ver %q", leak)
		}
	}
}
