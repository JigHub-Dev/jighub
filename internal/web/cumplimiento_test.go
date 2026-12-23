package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestElResumenDeSeguridadSoloParaDuenos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	org := mustOrg(t, e)
	expect(t, e.get(t, "/orgs/equipo/seguridad/resumen"), http.StatusOK, "Resumen de seguridad", "Personas sin segundo paso", "Agentes sin responsable activo")
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	other := *e
	other.cookie = e.loginAs(t, "beto")
	noLoVe := func(quien string) {
		t.Helper()
		w := other.get(t, "/orgs/equipo/seguridad/resumen")
		if w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", quien, w.Code)
		}
		if strings.Contains(w.Body.String(), "Personas sin segundo paso") {
			t.Errorf("%s ve el resumen", quien)
		}
	}
	noLoVe("cuenta ajena")
	// Con cuenta dentro de la organización pero sin ser dueño tampoco.
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	noLoVe("miembro que no es dueño")
}
