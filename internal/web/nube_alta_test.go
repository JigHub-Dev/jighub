package web_test

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// El alta de un cliente en la nube: crea su organización, nace en Gratis y ve los límites.
func TestAltaDeOrganizacionEnCloud(t *testing.T) {
	e := newCloudEnv(t)
	e.login(t)
	u, err := e.q.GetUserByHandle(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	// Con JIGHUB_OPEN_ORG_CREATION (encendido por defecto en cloud) cualquiera crea la suya; aquí basta con hacer admin a ana.
	if err := e.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: u.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	w := e.cpost(t, "/orgs", url.Values{"slug": {"acme"}, "nombre": {"Acme"}})
	if loc := w.Header().Get("Location"); loc != "/orgs/acme/proyectos" {
		t.Fatalf("se esperaba ir a los proyectos de la organización: %d %q", w.Code, loc)
	}
	expect(t, e.get(t, "/orgs/acme/facturacion"), 200, "Gratis", "Espacio (código, historial y adjuntos del dueño)", "Historia de auditoría")
	expect(t, e.get(t, "/orgs/acme/proyectos"), 200, "/nuevo?org=acme")
}

// Ningún primer segmento reservado por la web puede ser el nombre de una organización.
func TestRutasReservadasNoSonNombres(t *testing.T) {
	handle := regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}$`)
	for _, seg := range strings.Fields("actividad admin ajustes api assets avisos ayuda bienvenida buscar entrar colecciones para-empezar importaciones importar insignias invitacion issues listo metrics migraciones migrar moderacion nuevo oauth orgs para-mirar proyectos recuperar registro salir salud scim sitemap sso static tableros push pwa") {
		if handle.MatchString(seg) && !accounts.Reserved[seg] {
			t.Errorf("%q es una ruta y accounts.Reserved no lo tiene", seg)
		}
	}
}
