package web_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/social"
)

// proveedorAnotado es el falso que apunta si se le pidió preguntar por la cuenta y puede no entregar el perfil.
type proveedorAnotado struct {
	proveedorFalso
	ask  *bool
	fail *bool
}

func (p proveedorAnotado) AuthURL(ctx context.Context, redirect string, st social.State) (string, error) {
	*p.ask = st.Reauth
	return p.proveedorFalso.AuthURL(ctx, redirect, st)
}

func (p proveedorAnotado) Profile(ctx context.Context, redirect, code string, st social.State) (social.Profile, error) {
	if *p.fail {
		return social.Profile{}, errors.New("sin respuesta")
	}
	return p.proveedorFalso.Profile(ctx, redirect, code, st)
}

// empieza pulsa el botón y devuelve el state con el que se salió hacia el proveedor.
func empieza(t *testing.T, p *puerta, path string) string {
	t.Helper()
	w := p.send(t, path, url.Values{})
	to, err := url.Parse(strings.TrimPrefix(w.Header().Get("Refresh"), "0;url="))
	if w.Code != 200 || err != nil || to.Query().Get("state") == "" {
		t.Fatalf("empezar %s: %d %q %v", path, w.Code, w.Header().Get("Location"), err)
	}
	return to.Query().Get("state")
}

const retorno = "/entrar/github/retorno?"

// Vincular que no termina vuelve a Entrar y seguridad, lo dice y no vincula nada.
func TestVincularSinTerminarVuelveAAjustes(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	ask, fail := new(bool), new(bool)
	p.srv.SetSocialForTest(proveedorAnotado{ask: ask, fail: fail})
	p.signUp(t, "ana@example.com", "ana")
	identities := func() int { return p.cuenta(t, `SELECT count(*) FROM identities`) }
	const link = "/ajustes/seguridad/vincular/github"
	back := func(query, notice string) {
		t.Helper()
		goesTo(t, p.visit(t, retorno+query), "/ajustes/seguridad")
		expect(t, p.visit(t, "/ajustes/seguridad"), 200, notice, "Vincular GitHub")
		if n := identities(); n != 0 {
			t.Fatalf("no debe quedar vinculada: %d", n)
		}
	}

	state := empieza(t, p, link)
	if !*ask {
		t.Fatal("al vincular se pide elegir la cuenta")
	}
	back("error=access_denied&state="+url.QueryEscape(state), "No se vinculó GitHub")

	state = empieza(t, p, link)
	delete(p.jar, auth.CeremonyCookie) // la cookie venció
	back("code=c&state="+url.QueryEscape(state), "No pudimos vincular GitHub")

	state = empieza(t, p, link)
	*fail = true
	back("code=c&state="+url.QueryEscape(state), "No pudimos vincular GitHub")
	*fail = false

	empieza(t, p, link)
	back("code=c&state=v.otro", "no corresponde a tu petición")

	// Bien vinculada, recargar el retorno no enseña un error.
	state = empieza(t, p, link)
	goesTo(t, p.visit(t, retorno+"code=c&state="+url.QueryEscape(state)), "/ajustes/seguridad")
	if n := identities(); n != 1 {
		t.Fatalf("vinculada: %d", n)
	}
	p.srv.ForgetReturnsForTest()
	goesTo(t, p.visit(t, retorno+"code=c&state="+url.QueryEscape(state)), "/ajustes/seguridad")
	w := p.visit(t, "/ajustes/seguridad")
	if strings.Contains(w.Body.String(), "No pudimos vincular") {
		t.Fatal("recargar el retorno de una vinculación hecha no es un fallo")
	}

	// Sin sesión, la marca del state no abre nada ni lleva a los ajustes.
	clear(p.jar)
	goesTo(t, p.visit(t, retorno+"code=c&state=v.otro"), "/entrar")
	if p.jar[auth.CookieName] != nil || identities() != 1 {
		t.Fatal("sin sesión no se entra ni se vincula")
	}
}

// Una cuenta de GitHub que ya es de otro no se vincula, y se dice cómo resolverlo. La única forma de entrar no se quita.
func TestVincularCuentaAjenaYUnicaForma(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	ask := new(bool)
	p.srv.SetSocialForTest(proveedorAnotado{ask: ask, fail: new(bool)})
	state := empieza(t, p, "/entrar/github")
	if *ask {
		t.Fatal("al entrar no se cambia lo que se pide al proveedor")
	}
	goesTo(t, p.visit(t, retorno+"code=c&state="+url.QueryEscape(state)), "/bienvenida")

	expect(t, p.visit(t, "/ajustes/seguridad"), 200, "para desvincularla, añade antes una passkey")
	var id string
	if err := p.pl.QueryRow(context.Background(), `SELECT id::text FROM identities`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	goesTo(t, p.send(t, "/ajustes/seguridad/identidad/"+id+"/quitar", url.Values{}), "/ajustes/seguridad")
	expect(t, p.visit(t, "/ajustes/seguridad"), 200, "No puedes quitar tu única forma de entrar")
	if n := p.cuenta(t, `SELECT count(*) FROM identities`); n != 1 {
		t.Fatalf("la única forma de entrar no se quita: %d", n)
	}

	clear(p.jar)
	p.signUp(t, "beto@example.com", "beto")
	state = empieza(t, p, "/ajustes/seguridad/vincular/github")
	goesTo(t, p.visit(t, retorno+"code=c&state="+url.QueryEscape(state)), "/ajustes/seguridad")
	expect(t, p.visit(t, "/ajustes/seguridad"), 200, "«nora» ya está vinculada a otra cuenta", "Vincular GitHub")
	if n := p.cuenta(t, `SELECT count(*) FROM identities i JOIN users u ON u.id = i.user_id WHERE u.handle = 'beto'`); n != 0 {
		t.Fatalf("la cuenta ajena no se vincula: %d", n)
	}
	if n := p.cuenta(t, `SELECT count(*) FROM identities`); n != 1 {
		t.Fatalf("sigue siendo de quien era: %d", n)
	}
}
