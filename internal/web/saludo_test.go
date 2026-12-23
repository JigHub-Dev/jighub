package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// El saludo se enseña a quien llega y no a quien ya es de la casa.
func TestSaludoAQuienContribuyePorPrimeraVez(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña
	e.get(t, "/equipo/jig/tronco")
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{".jighub/bienvenida.md": "# Hola, qué bien que vengas\n"}
	lastJigd.mu.Unlock()
	e.touchPaths(t, "jig", ".jighub/bienvenida.md")

	// Sin plantillas propias se ofrecen las de fábrica: el formulario en blanco es «?plantilla=-».
	if b := expect(t, e.get(t, "/equipo/jig/issues/nuevo?plantilla=-"), 200, "Título"); strings.Contains(b, "qué bien que vengas") {
		t.Errorf("a quien mantiene no se le saluda: %.300s", b)
	}
	expect(t, e.get(t, "/equipo/jig/comunidad"), 200, "Saludo a quien llega", "/equipo/jig/editar/.jighub/bienvenida.md")

	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility = 'public' WHERE org_id = $1 AND slug = 'jig'`, org.ID); err != nil {
		t.Fatal(err)
	}
	nueva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nueva", DisplayName: "Nueva"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nueva.ID)
	expect(t, e.get(t, "/equipo/jig/issues/nuevo"), 200, "qué bien que vengas", "Es la primera vez que escribes aquí")
	expect(t, e.get(t, "/equipo/jig/discusiones/nueva"), 200, "qué bien que vengas")

	// Al abrir lo primero suyo recibe el aviso del proyecto; al abrir lo segundo, ninguno más; y no sale por correo.
	for _, title := range []string{"Primera pregunta", "Segunda pregunta"} {
		form := url.Values{"categoria": {"general"}, "titulo": {title}, "texto": {"Hola a todos."}}
		if w := e.post(t, "/equipo/jig/discusiones", form, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("abrir %q: %d %.300s", title, w.Code, w.Body.String())
		}
	}
	var n, mail int
	if err := e.pool(t).QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE mail_pending) FROM conv_notices WHERE recipient_user_id = $1 AND kind = 'welcome'`,
		nueva.ID).Scan(&n, &mail); err != nil {
		t.Fatal(err)
	}
	if n != 1 || mail != 0 {
		t.Errorf("saludo: %d avisos (1) y %d por correo (0)", n, mail)
	}
}
