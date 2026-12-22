package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Tres personas recorren las mismas rutas de un proyecto público: sin cuenta, con cuenta sin ser miembro y colaboradora con permiso
// de lectura. Las dos primeras ven lo mismo (cuántos agentes trabajan y el estado) y la tercera ve el trabajo sin terminar.
func TestMembersOnlySwarmAndApprovalsForThreeViewers(t *testing.T) {
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeVivo(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	bus := live.NewBus()
	hub := notify.New(q, nil, bus)
	srv.SetVivo(hub, bus, nil)
	ctx := context.Background()
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, _ := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	nora, lola := mk("nora"), mk("lola") // nora: solo cuenta; lola: lectora explícita del proyecto, sin ser de la organización
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &lola.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	for i, ev := range []notify.Event{
		{Project: p, Kind: notify.KindLand, Tx: 1, Actor: "ana", Title: "a", Key: "land:v1"},
		{Project: p, Kind: notify.KindApproval, Subject: "A3", Actor: "bea", Title: "A3", Key: "ap:v1"},
	} {
		if _, err := hub.Publish(ctx, ev); err != nil {
			t.Fatal(i, err)
		}
	}
	secretos := []string{"migrar la autenticación", "jig-01", "src/auth.go", "src/login.go", "tocar pagos", "cambia el cobro", "A3", "revisar el login"}
	rutas := []string{"/enjambre", "/enjambre/vivo", "/cola", "/cola/vivo", "/aprobaciones", "/aprobaciones/vivo", "/aprobaciones/historial", "/issues", "/propuestas", "/cambio/3", "/tronco", "/verificacion", "/incidentes"}
	visto := func() map[string][]string {
		out := map[string][]string{}
		for _, ruta := range rutas {
			w := e.get(t, "/equipo/jig"+ruta)
			b := sinRecursos(body(w))
			for _, s := range secretos {
				if strings.Contains(b, s) {
					out[ruta] = append(out[ruta], s)
				}
			}
		}
		rctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/eventos?cursor=1", nil).WithContext(rctx)
		if e.cookie != nil {
			r.AddCookie(e.cookie)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "aprobacion") {
			out["/eventos"] = []string{"aprobacion"}
		}
		return out
	}
	// Los incidentes y la verificación nombran al responsable de un cambio ya entrado: eso es público y no entra en la comparación.
	trabajo := func(v map[string][]string) map[string][]string {
		delete(v, "/verificacion")
		delete(v, "/incidentes")
		delete(v, "/tronco")
		delete(v, "/cambio/3")
		return v
	}
	e.cookie = nil
	anonimo := trabajo(visto())
	e.sessionFor(t, nora.ID)
	sinSerMiembro := trabajo(visto())
	if len(anonimo) != 0 || len(sinSerMiembro) != 0 {
		t.Errorf("quien no es miembro no ve el trabajo sin terminar:\n anónimo: %v\n con cuenta: %v", anonimo, sinSerMiembro)
	}
	e.sessionFor(t, lola.ID)
	miembro := visto()
	for _, ruta := range []string{"/enjambre", "/enjambre/vivo", "/aprobaciones", "/aprobaciones/vivo", "/eventos"} {
		if len(miembro[ruta]) == 0 {
			t.Errorf("una colaboradora de lectura es miembro: en %s no ve nada de lo suyo", ruta)
		}
	}
}
