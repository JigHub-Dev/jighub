package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestLasContribucionesSoloParaDuenos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	org := mustOrg(t, e)
	expect(t, e.get(t, "/orgs/equipo/contribuciones?dias=30"), http.StatusOK, "Por persona y agente", "@ana", "Bajar en CSV")
	expect(t, e.get(t, "/orgs/equipo/contribuciones?formato=csv"), http.StatusOK, "account,kind,responsible,project", "ana,person")
	expect(t, e.get(t, "/orgs/equipo/contribuciones?desde=ayer"), http.StatusBadRequest, "dos fechas")
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	other := *e
	other.cookie = e.loginAs(t, "beto")
	noLoVe := func(quien string) {
		t.Helper()
		for _, path := range []string{"/orgs/equipo/contribuciones", "/orgs/equipo/contribuciones?formato=csv"} {
			w := other.get(t, path)
			if w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d", quien, path, w.Code)
			}
			if strings.Contains(w.Body.String(), "ana,person") || strings.Contains(w.Body.String(), "Por persona y agente") {
				t.Errorf("%s ve el informe en %s", quien, path)
			}
		}
	}
	noLoVe("cuenta ajena")
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	noLoVe("miembro que no es dueño")
}
