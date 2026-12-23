package trafico

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const navegador = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"

func TestSoloCuentaUnaPersonaQueAbreUnaPagina(t *testing.T) {
	casos := []struct {
		nombre, metodo string
		cabeceras      map[string]string
		cuenta         bool
	}{
		{"navegador", "GET", nil, true},
		{"navegación", "GET", map[string]string{"Sec-Fetch-Mode": "navigate"}, true},
		{"enlace con hx-boost", "GET", map[string]string{"HX-Request": "true", "HX-Boosted": "true", "Sec-Fetch-Mode": "cors"}, true},
		{"refresco de htmx", "GET", map[string]string{"HX-Request": "true"}, false},
		{"trozo pedido con fetch", "GET", map[string]string{"Sec-Fetch-Mode": "cors"}, false},
		{"con token", "GET", map[string]string{"Authorization": "Bearer x"}, false},
		{"carga por adelantado", "GET", map[string]string{"Sec-Purpose": "prefetch;prerender"}, false},
		{"envío", "POST", nil, false},
		{"cabecera", "HEAD", nil, false},
		{"sin agente", "GET", map[string]string{"User-Agent": ""}, false},
		{"curl", "GET", map[string]string{"User-Agent": "curl/8.4.0"}, false},
		{"buscador", "GET", map[string]string{"User-Agent": "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"}, false},
		{"sin pantalla", "GET", map[string]string{"User-Agent": "Mozilla/5.0 HeadlessChrome/120.0"}, false},
	}
	for _, c := range casos {
		r := httptest.NewRequest(c.metodo, "/equipo/jig", nil)
		r.Header.Set("User-Agent", navegador)
		for k, v := range c.cabeceras {
			r.Header.Set(k, v)
		}
		if got := FromPerson(r); got != c.cuenta {
			t.Errorf("%s: cuenta = %v, quiero %v", c.nombre, got, c.cuenta)
		}
	}
}

func TestDeLaProcedenciaSoloElDominio(t *testing.T) {
	own := []string{"https://hub.example.com", "sitios.example.net:8080"}
	for raw, want := range map[string]string{
		"https://News.Example.ORG/item?id=1&correo=ana@example.org": "news.example.org",
		"https://ana:secreta@foro.example.org:8443/hilo/7":          "foro.example.org",
		"https://hub.example.com/equipo/jig":                        "",
		"https://docs.hub.example.com/":                             "",
		"https://proj.sitios.example.net/":                          "",
		"http://192.168.1.20/panel":                                 "",
		"http://[2001:db8::1]/":                                     "",
		"http://intranet/pagina":                                    "",
		"android-app://com.example.app":                             "",
		"no es una dirección":                                       "",
		"":                                                          "",
	} {
		if got := Referrer(raw, own...); got != want {
			t.Errorf("Referrer(%q) = %q, quiero %q", raw, got, want)
		}
	}
}

func TestPagina(t *testing.T) {
	if got := Page("/equipo/jig", "/equipo/jig"); got != "/" {
		t.Errorf("portada: %q", got)
	}
	if got := Page("/equipo/jig/issues/3", "/equipo/jig"); got != "/issues/3" {
		t.Errorf("issue: %q", got)
	}
	if got := Page("/equipo/jig/"+strings.Repeat("ñ", 300), "/equipo/jig"); len(got) > maxName || !strings.HasPrefix(got, "/ñ") || strings.ContainsRune(got, '�') {
		t.Errorf("recorte: %d bytes, %q", len(got), got)
	}
}

func TestUnicosPorDiaYProyecto(t *testing.T) {
	c := New()
	now := time.Date(2026, 3, 1, 23, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	a, b := uuid.New(), uuid.New()
	v := Visit{Project: a, Page: "/", IP: "203.0.113.7", Agent: navegador}
	c.Add(v)
	c.Add(v)
	v.Project = b
	c.Add(v)
	sal := c.salt
	got := c.pending[dayKey{a, today(now)}]
	if got.views != 2 || got.visitors != 1 {
		t.Fatalf("proyecto a: %d visitas, %d únicos", got.views, got.visitors)
	}
	if got := c.pending[dayKey{b, today(now)}]; got.visitors != 1 {
		t.Fatalf("proyecto b: %d únicos", got.visitors)
	}

	now = now.Add(2 * time.Hour) // otro día
	c.take()
	if c.salt == sal || len(c.seen) != 0 {
		t.Fatal("al cambiar el día se tiran la sal y las huellas, aunque no haya visitas")
	}
}

func TestTopesEnMemoria(t *testing.T) {
	c := New()
	p := uuid.New()
	for i := range MaxPages + 30 {
		c.Add(Visit{Project: p, Page: "/p/" + strconv.Itoa(i), Referrer: "r" + strconv.Itoa(i) + ".example.org", IP: "203.0.113.7", Agent: navegador})
	}
	var got *tally
	for _, x := range c.take() {
		got = x
	}
	if len(got.pages) != MaxPages+1 || got.pages[""] != 30 {
		t.Errorf("páginas: %d nombres, %d en otras", len(got.pages), got.pages[""])
	}
	if len(got.referrers) != MaxReferrers+1 || got.referrers[""] != int64(MaxPages+30-MaxReferrers) {
		t.Errorf("procedencias: %d nombres, %d en otras", len(got.referrers), got.referrers[""])
	}
}
