package web_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/live"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Vencido el acceso, sin que pase ningún trabajo: la página, la API con un token suyo y el flujo en vivo ya abierto dejan de
// servir. Si debajo había un rol sin fecha, sigue entrando con él.
func TestAccesoCaducadoSeCortaEnWebAPIyEnVivo(t *testing.T) {
	for _, c := range []struct {
		name string
		back bool
	}{{"sin rol anterior", false}, {"con rol anterior", true}} {
		t.Run(c.name, func(t *testing.T) {
			e := newSSEEnv(t)
			web.SetLiveRecheck(e.srv, 100*time.Millisecond)
			ctx := context.Background()
			ana := mustUser(t, e.env, "ana")
			p := e.ajeno(t, "temporal")
			if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
				t.Fatal(err)
			}
			if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &ana.ID, Role: "contributor"}); err != nil {
				t.Fatal(err)
			}
			exec := func(sql string) {
				t.Helper()
				if _, err := e.pl.Exec(ctx, sql, p.ID); err != nil {
					t.Fatal(err)
				}
			}
			exec("UPDATE project_roles SET expires_at = now() + interval '1 day' WHERE project_id = $1")
			if c.back {
				exec("UPDATE project_roles SET fallback_role = 'reader' WHERE project_id = $1")
			}
			raw, _, err := tokens.New(e.pl, authz.New(e.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
				tokens.CreateInput{Owner: ana, Name: "temporal", Permissions: []authz.Action{authz.ProjectRead}})
			if err != nil {
				t.Fatal(err)
			}
			if w := e.get(t, "/otra/temporal/issues"); w.Code != http.StatusOK {
				t.Fatalf("la página antes de la fecha: %d", w.Code)
			}
			if code, _ := e.api(t, "/api/v1/projects/otra/temporal", raw); code != http.StatusOK {
				t.Fatalf("la API antes de la fecha: %d", code)
			}
			flujo := e.abre(t, "/otra/temporal/eventos", nil)
			flujo.hasta(t, "retry: 3000", time.Second)

			exec("UPDATE project_roles SET expires_at = now() - interval '1 second' WHERE project_id = $1")

			page := e.get(t, "/otra/temporal/issues").Code
			code, _ := e.api(t, "/api/v1/projects/otra/temporal", raw)
			if c.back {
				if page != http.StatusOK || code != http.StatusOK {
					t.Errorf("con rol anterior sigue leyendo: página %d, API %d", page, code)
				}
				// Pasada la respuesta guardada, la señal obliga a preguntar otra vez: que llegue es que el flujo sigue con permiso.
				time.Sleep(300 * time.Millisecond)
				e.bus.Send(live.Signal{Project: p.ID, Kind: "estado", Tx: 7})
				flujo.hasta(t, `"tx":7`, time.Second)
				return
			}
			fin := time.After(2 * time.Second)
			closed := false
			for waiting := true; waiting; {
				select {
				case _, ok := <-flujo.lines:
					if !ok {
						closed, waiting = true, false
					}
				case <-fin:
					waiting = false
				}
			}
			if page != http.StatusNotFound || code == http.StatusOK || !closed {
				t.Errorf("vencido sigue llegando: página %d, API %d, flujo cerrado %v", page, code, closed)
			}
		})
	}
}
