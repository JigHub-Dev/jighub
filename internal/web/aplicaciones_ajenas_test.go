package web_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// La pantalla de una aplicación y la de su uso solo abren la de la dueña de la dirección: la ajena y la que no existe dan 404.
func TestPantallaDeAplicacionAjenaNoSeAbre(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.login(t)
	e.addUser(t, "beto", "reader", false)
	ana, beto := mustUser(t, e, "ana"), mustUser(t, e, "beto")
	app := func(client string, owner uuid.UUID) string {
		a, err := e.q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: client, Name: "Panel " + client, OwnerUserID: &owner,
			RedirectUris: []string{oauthBack}, Scopes: []string{"project.read"}})
		if err != nil {
			t.Fatal(err)
		}
		return a.ID.String()
	}
	suya, ajena := app("jhc_suya", ana.ID), app("jhc_ajena", beto.ID)
	for _, tail := range []string{"", "/uso"} {
		expect(t, e.get(t, devApps+suya+tail), http.StatusOK, "Panel jhc_suya")
		expect(t, e.get(t, devApps+ajena+tail), http.StatusNotFound)
		expect(t, e.get(t, devApps+uuid.NewString()+tail), http.StatusNotFound)
		expect(t, e.get(t, "/orgs/equipo/aplicaciones/"+suya+tail), http.StatusNotFound) // una personal no abre desde una organización
		expect(t, e.get(t, "/orgs/no-existe/aplicaciones/"+suya+tail), http.StatusNotFound)
	}
}

const devApps = "/ajustes/desarrollador/aplicaciones/"
