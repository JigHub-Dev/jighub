package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/store"
)

func TestRegistroDeSeguridadEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	org := mustOrg(t, e)
	for _, ev := range []audit.Event{
		// Otra persona cambia algo de la cuenta de Ana: se ve el hecho, no quién, desde dónde ni su texto.
		{OrgID: &org.ID, ActorID: beto.ID, Action: audit.MemberRole, ResourceKind: "user", ResourceID: "ana", IP: "203.0.113.9",
			Detail: map[string]any{"rol": "maintainer", "motivo": "texto-interno"}},
		// Lo de Beto es de Beto.
		{ActorID: beto.ID, Action: audit.LoginPasskey, ResourceKind: "user", ResourceID: "beto", IP: "203.0.113.50"},
	} {
		if err := audit.Write(ctx, e.q, ev); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"/ajustes/registro", "/ajustes/registro.csv", "/ajustes/seguridad"} {
		b := expect(t, e.get(t, path), 200, "Cambió el rol de un miembro", "administración de @equipo")
		for _, hidden := range []string{"203.0.113.9", "203.0.113.50", "texto-interno", "@beto"} {
			if strings.Contains(b, hidden) {
				t.Errorf("%s enseña %q", path, hidden)
			}
		}
	}
	expect(t, e.get(t, "/ajustes/registro?tipo=tokens"), 200, "Nada con esos filtros")
}

// En la instalación de una sola empresa el SSO de quien la administra abre la cuenta entera: la persona ve su registro, y
// solo el suyo.
func TestRegistroDeSeguridadConSSODeLaCuentaEntera(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	ana := mustUser(t, e.env, "ana")
	if err := audit.Write(context.Background(), e.q, audit.Event{ActorID: ana.ID, Action: audit.LoginPasskey, ResourceKind: "user", ResourceID: "ana", IP: "203.0.113.77"}); err != nil {
		t.Fatal(err)
	}
	e.idp.Subject = "sub-nora"
	e.idp.Claims["email"] = "nora@empresa.test"
	cb := e.flow(t, "/sso/"+ssoRef+"/entrar")
	ses := cookieOf(cb, auth.CookieName)
	if ses == nil {
		t.Fatalf("entrada SSO: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	b := expect(t, e.do(t, http.MethodGet, "/ajustes/registro", nil, ses), 200, "Entró con inicio de sesión único", "no salen aquí")
	if strings.Contains(b, "203.0.113.77") {
		t.Error("el registro de Nora enseña la entrada de Ana")
	}
}

// La sesión de SSO recortada a su organización no abre el registro.
func TestRegistroDeSeguridadRechazaSesionDeSSO(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	e.idp.Subject = "sub-nora"
	e.idp.Claims["email"] = "nora@empresa.test"
	cb := e.flow(t, "/sso/"+ssoRef+"/entrar")
	ses := cookieOf(cb, auth.CookieName)
	if ses == nil {
		t.Fatalf("entrada SSO: %d %s", cb.Code, cb.Header().Get("Location"))
	}
	for _, p := range []string{"/ajustes/registro", "/ajustes/registro.csv"} {
		if w := e.do(t, http.MethodGet, p, nil, ses); w.Code != http.StatusSeeOther && w.Code != http.StatusForbidden {
			t.Errorf("%s con sesión de SSO: %d", p, w.Code)
		}
	}
}
