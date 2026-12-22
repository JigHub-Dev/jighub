package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// Una organización privada con SSO no abre sus rutas a quien llega sin nada: responde como un identificador inventado. Sí las abre
// a quien trae la dirección con su clave, a una sesión que la ve y a quien busca por el dominio de su correo (que va directo al
// proveedor). Los metadatos del SP no piden clave: no nombran nada y el proveedor vuelve a leerlos.
func TestSSOOrganizacionPrivadaNoSeConfirma(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	ctx := context.Background()

	// La dirección de entrada que ven los dueños lleva la clave.
	screen := expect(t, e.get(t, "/orgs/equipo/seguridad/sso"), 200, "Dirección de entrada")
	m := regexp.MustCompile(`/sso/` + ssoRef + `/entrar\?clave=([0-9a-f]{32})`).FindStringSubmatch(screen)
	if m == nil {
		t.Fatal("la pantalla no muestra la dirección de entrada con su clave")
	}
	entry := "/sso/" + ssoRef + "/entrar?clave=" + m[1]

	if _, err := e.pl.Exec(ctx, `UPDATE organizations SET private = true WHERE slug = 'equipo'`); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"entrar", "callback", "saml/entrar"} {
		hidden := e.do(t, "GET", "/sso/"+ssoRef+"/"+p, nil)
		absent := e.do(t, "GET", "/sso/no-existe/"+p, nil)
		if hidden.Code != 404 || absent.Code != 404 {
			t.Errorf("%s: privada %d, inexistente %d", p, hidden.Code, absent.Code)
		}
		if strings.Contains(hidden.Body.String(), "Acme") {
			t.Errorf("%s: la respuesta de la privada nombra su proveedor", p)
		}
	}
	for _, p := range []string{"/sso/" + ssoRef + "/entrar?clave=" + strings.Repeat("0", 32), "/sso/" + ssoRef + "/entrar?invitacion=inventada", "/sso/equipo/entrar?clave=" + m[1]} {
		if w := e.do(t, "GET", p, nil); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}

	// Con la clave, con la sesión de un dueño y por el dominio del correo se entra como siempre.
	issuer := e.idp.Issuer() + "/authorize?"
	for name, w := range map[string]string{
		"clave":   e.do(t, "GET", entry, nil).Header().Get("Location"),
		"sesión":  salida(t, e.do(t, "POST", "/sso/"+ssoRef+"/vincular", e.pantalla(t, "/sso/"+ssoRef+"/entrar", e.cookie), e.cookie)),
		"dominio": salida(t, e.do(t, "POST", "/sso/entrar", url.Values{"correo": {"nuevo@empresa.test"}})),
	} {
		if !strings.HasPrefix(w, issuer) {
			t.Errorf("%s: no empieza la entrada (%q)", name, w)
		}
	}
	// La vuelta del proveedor se atiende por su ceremonia, sin clave ni sesión.
	e.idp.Subject = "sub-privada"
	e.idp.Claims["email"] = "privada@empresa.test"
	e.idp.Claims["name"] = "Persona Privada"
	if cb := e.flow(t, entry); cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/orgs/equipo/proyectos" {
		t.Errorf("la entrada completa con clave: %d %s", cb.Code, cb.Header().Get("Location"))
	}
}
