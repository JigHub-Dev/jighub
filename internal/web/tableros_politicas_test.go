package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Las políticas de la organización (2FA o passkey, SSO obligatorio también con tokens, redes permitidas) valen en los
// tableros como en sus proyectos. Las rutas, web y API, salen de sus registros: una nueva entra sola en estas pruebas.

const (
	tablero1 = "1" // public, con el borrador «Idea abierta»
	tablero2 = "2" // internal, «Reservado»
	ipDentro = "192.0.2.1:1234"
)

var huecoRe = regexp.MustCompile(`\{[a-z]+\}`)

type conTableros struct {
	*env
	tok   string
	rutas []string
}

func nuevosTableros(t *testing.T) *conTableros {
	t.Helper()
	e := newEnv(t)
	e.login(t)
	for _, b := range [][2]string{{"Abierto", "public"}, {"Reservado", "internal"}} {
		if w := e.cpost(t, "/equipo/tableros", url.Values{"titulo": {b[0]}, "visibilidad": {b[1]}}); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %s: %d", b[0], w.Code)
		}
	}
	e.cpost(t, "/equipo/tableros/1/items", url.Values{"borrador": {"Idea abierta"}})
	c := &conTableros{env: e, tok: tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "org.read", "org.project.create"}, "alcance": {"todos"}}), 200, "Token «CLI»"))}

	// Antes de encender nada se entra: si no, las pruebas de abajo pasarían solas.
	expect(t, e.get(t, "/equipo/tableros/2"), 200, "Reservado")
	if code, b := c.pide(t, ipDentro, "GET /api/v1/orgs/{org}/boards/{number}", tablero2); code != 200 || !strings.Contains(b, "Reservado") {
		t.Fatalf("la API antes de las políticas: %d %s", code, b)
	}

	web, api := e.srv.BoardRoutesForTest(), 0
	c.rutas = web
	for _, p := range e.srv.APIRoutesForTest() {
		if strings.Contains(p, "/orgs/{org}/boards") {
			c.rutas, api = append(c.rutas, p), api+1
		}
	}
	if len(web) < 30 || api < 10 {
		t.Fatalf("faltan rutas en el registro: web %d, API %d", len(web), api)
	}
	return c
}

// pide llama a una ruta del registro desde esa dirección: la web con la sesión, la API con el token.
func (c *conTableros) pide(t *testing.T, ip, ruta, board string) (int, string) {
	t.Helper()
	method, path, ok := strings.Cut(ruta, " ")
	if !ok {
		t.Fatalf("ruta sin método: %q", ruta)
	}
	path = huecoRe.ReplaceAllStringFunc(path, func(h string) string {
		switch h {
		case "{org}":
			return "equipo"
		case "{n}", "{number}":
			return board
		}
		return "00000000-0000-0000-0000-000000000001"
	})
	// Como htmx: así un no de la web responde 403 y no una redirección con aviso.
	hdr := []string{"HX-Request", "true"}
	if strings.HasPrefix(path, "/api/") {
		hdr = []string{"Authorization", "Bearer " + c.tok}
	}
	w := c.desde(t, ip, method, path, url.Values{}, hdr...)
	return w.Code, w.Body.String()
}

func esAPI(ruta string) bool { return strings.Contains(ruta, " /api/") }
func esLista(ruta string) bool {
	return ruta == "GET /{org}/tableros" || ruta == "GET /api/v1/orgs/{org}/boards"
}

// intacto comprueba que ninguna de las peticiones cambió nada.
func (c *conTableros) intacto(t *testing.T) {
	t.Helper()
	if n := c.cuenta(t, `SELECT count(*) FROM boards WHERE closed_at IS NULL AND title IN ('Abierto', 'Reservado')`); n != 2 {
		t.Errorf("tableros sin tocar: %d", n)
	}
	if n := c.cuenta(t, `SELECT count(*) FROM boards`); n != 2 {
		t.Errorf("tableros: %d", n)
	}
	if n := c.cuenta(t, `SELECT count(*) FROM board_items`); n != 1 {
		t.Errorf("ítems: %d", n)
	}
}

// nada: a quien la organización deja fuera no le sirve ninguna ruta, tampoco las del tablero público.
func (c *conTableros) nada(t *testing.T, muro string) {
	t.Helper()
	for _, board := range []string{tablero1, tablero2} {
		for _, ruta := range c.rutas {
			code, b := c.pide(t, ipDentro, ruta, board)
			if strings.Contains(b, "Reservado") || strings.Contains(b, "Idea abierta") {
				t.Errorf("%s (tablero %s) enseña el tablero: %d", ruta, board, code)
			}
			switch {
			case !esAPI(ruta):
				if code != http.StatusForbidden || !strings.Contains(b, muro) {
					t.Errorf("%s (tablero %s): sin el muro, %d", ruta, board, code)
				}
			case code < 400 && !esLista(ruta):
				t.Errorf("%s (tablero %s): %d", ruta, board, code)
			}
		}
	}
	c.intacto(t)
}

// soloPublico: quien cuenta como nadie (fuera de las redes, o con un token sin autorizar) lee lo público y nada más.
func (c *conTableros) soloPublico(t *testing.T, ip string, rutas []string) {
	t.Helper()
	for _, ruta := range rutas {
		code, b := c.pide(t, ip, ruta, tablero2)
		if strings.Contains(b, "Reservado") {
			t.Errorf("%s enseña el interno: %d", ruta, code)
		}
		// Crear en la web sin permiso vuelve a la lista con un aviso; que no crea nada lo mira intacto.
		if code < 400 && !esLista(ruta) && ruta != "POST /{org}/tableros" {
			t.Errorf("%s sobre el interno: %d", ruta, code)
		}
		code, _ = c.pide(t, ip, ruta, tablero1)
		if !strings.HasPrefix(ruta, "GET ") && code < 400 && ruta != "POST /{org}/tableros" {
			t.Errorf("%s escribe en el público: %d", ruta, code)
		}
	}
	c.intacto(t)
}

func TestTablerosConDosPasosObligatorios(t *testing.T) {
	c := nuevosTableros(t)
	if err := c.q.SetOrgStrongAuth(t.Context(), store.SetOrgStrongAuthParams{ID: mustOrg(t, c.env).ID, RequireStrongAuth: true}); err != nil {
		t.Fatal(err)
	}
	c.nada(t, "/ajustes/dos-pasos")
}

// La sesión no viene del SSO y el token no está autorizado: la web se cierra entera y el token cuenta como nadie.
func TestTablerosConSSOObligatorio(t *testing.T) {
	c := nuevosTableros(t)
	c.exec(t, `UPDATE organizations SET require_sso = true WHERE slug = 'equipo'`)
	var web, api []string
	for _, ruta := range c.rutas {
		if esAPI(ruta) {
			api = append(api, ruta)
		} else {
			web = append(web, ruta)
		}
	}
	for _, board := range []string{tablero1, tablero2} {
		for _, ruta := range web {
			if code, b := c.pide(t, ipDentro, ruta, board); code != http.StatusForbidden || !strings.Contains(b, "exige inicio de sesión único") {
				t.Errorf("%s (tablero %s): sin el muro, %d", ruta, board, code)
			}
		}
	}
	c.soloPublico(t, ipDentro, api)
}

func TestTablerosFueraDeLasRedes(t *testing.T) {
	c := nuevosTableros(t)
	c.cpost(t, "/orgs/equipo/redes", url.Values{"redes": {redPropia}})
	if c.redes(t) != 1 {
		t.Fatal("la red no se guardó")
	}
	c.soloPublico(t, ipFuera, c.rutas)
	if code, b := c.pide(t, ipFuera, "GET /{org}/tableros/{n}", tablero2); code != http.StatusForbidden || !strings.Contains(b, muroDeRed) {
		t.Errorf("el interno desde fuera: %d", code)
	}
	expect(t, c.desde(t, ipFuera, http.MethodGet, "/equipo/tableros/1", nil), 200, "Abierto")
}
