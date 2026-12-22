package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"jighub/internal/store"
	"jighub/internal/web"
)

// De un proyecto privado el navegador no conserva nada, y quien pierde el permiso deja de recibir aunque no pase nada en él:
// el flujo se corta solo, /acceso lo confirma y la pestaña va a la página de «sin acceso».
func TestProyectoPrivadoSinCopiasYSeCortaAlPerderElPermiso(t *testing.T) {
	e := newSSEEnv(t)
	web.SetLiveRecheck(e.srv, 100*time.Millisecond)
	ctx := context.Background()
	ana := mustUser(t, e.env, "ana")
	e.ajeno(t, "abierto")
	p := e.ajeno(t, "reservado")
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}

	for _, ruta := range []string{"/", "/tronco", "/estado", "/acceso", "/issues", "/versiones", "/historia", "/no-existe"} {
		w := e.get(t, "/otra/reservado"+ruta)
		if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
			t.Errorf("%s (%d): Cache-Control %q", ruta, w.Code, cc)
		}
	}
	pagina := e.get(t, "/otra/reservado/issues").Body.String()
	for _, want := range []string{`data-privado`, `data-acceso="/otra/reservado/acceso"`, `data-vivo-sse="/otra/reservado/eventos"`} {
		if !strings.Contains(pagina, want) {
			t.Errorf("la página privada no lleva %s", want)
		}
	}
	if abierta := e.get(t, "/otra/abierto/issues").Body.String(); strings.Contains(abierta, "data-privado") || strings.Contains(abierta, `data-vivo-sse="/otra/abierto/eventos"`) {
		t.Error("una página pública no se vigila")
	}
	if w := e.get(t, "/otra/reservado/acceso"); w.Code != http.StatusNoContent {
		t.Fatalf("/acceso con permiso: %d", w.Code)
	}

	flujo := e.abre(t, "/otra/reservado/eventos", nil)
	flujo.hasta(t, "retry: 3000", time.Second)
	roles, err := e.q.ListProjectRoles(ctx, p.ID)
	if err != nil || len(roles) != 1 {
		t.Fatalf("roles: %v %v", roles, err)
	}
	if _, err := e.q.DeleteProjectRole(ctx, store.DeleteProjectRoleParams{ID: roles[0].ID, ProjectID: p.ID}); err != nil {
		t.Fatal(err)
	}
	fin := time.After(3 * time.Second) // sin ninguna señal de jig
	for abierto := true; abierto; {
		select {
		case _, abierto = <-flujo.lines:
		case <-fin:
			t.Fatal("el flujo sigue abierto sin permiso")
		}
	}
	// Solo con sesión válida dice «perdido»; sin ella (o vencida) es «entrar», y lo que no existe responde igual que lo ajeno.
	acceso := func(ruta, want string) {
		t.Helper()
		if w := e.get(t, ruta); w.Code != http.StatusNotFound || w.Header().Get("Jighub-Acceso") != want {
			t.Errorf("%s: %d %q, quería %q", ruta, w.Code, w.Header().Get("Jighub-Acceso"), want)
		}
	}
	acceso("/otra/reservado/acceso", "perdido")
	acceso("/otra/no-existe/acceso", "perdido")
	sesion := e.cookie
	e.cookie = &http.Cookie{Name: sesion.Name, Value: "vencida"}
	acceso("/otra/reservado/acceso", "entrar")
	e.cookie = nil
	acceso("/otra/reservado/acceso", "entrar")
	acceso("/otra/no-existe/acceso", "entrar")
	e.cookie = sesion
	// La organización pasa a exigir segundo factor: a su miembro se le pide entrar, no se le borra nada.
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: p.OrgID, UserID: ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetOrgStrongAuth(ctx, store.SetOrgStrongAuthParams{ID: p.OrgID, RequireStrongAuth: true}); err != nil {
		t.Fatal(err)
	}
	acceso("/otra/reservado/acceso", "entrar")
	w := e.get(t, "/proyectos/sin-acceso")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Ya no tienes acceso a este proyecto") || strings.Contains(w.Body.String(), "reservado") {
		t.Fatalf("sin-acceso: %d", w.Code)
	}
	// Si falla la consulta del rol no se sabe nada: 503 y sin cabecera, para que el navegador no borre.
	if err := e.q.SetOrgStrongAuth(ctx, store.SetOrgStrongAuthParams{ID: p.OrgID, RequireStrongAuth: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `ALTER VIEW project_roles_live RENAME COLUMN role TO role_roto`); err != nil { // los roles se leen de la vista
		t.Fatal(err)
	}
	if w := e.get(t, "/otra/reservado/acceso"); w.Code != http.StatusServiceUnavailable || w.Header().Get("Jighub-Acceso") != "" {
		t.Errorf("con la base fallando: %d %q", w.Code, w.Header().Get("Jighub-Acceso"))
	}
	e.pool(t).Close()
	if w := e.get(t, "/otra/reservado/acceso"); w.Code != http.StatusServiceUnavailable || w.Header().Get("Jighub-Acceso") != "" {
		t.Errorf("sin base: %d %q", w.Code, w.Header().Get("Jighub-Acceso"))
	}
}
