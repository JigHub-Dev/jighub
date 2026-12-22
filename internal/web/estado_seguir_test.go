package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/notify"
)

const (
	feedEstado      = "/estado-del-servicio/incidentes.atom"
	pedirAvisos     = "/estado-del-servicio/correo"
	respuestaAvisos = "Revisa tu correo"
)

var (
	claveEstado     = []byte("clave de prueba del estado")
	confirmEstadoRe = regexp.MustCompile(`/estado-del-servicio/correo/confirmar\?t=[0-9A-Za-z]+`)
)

// pedir es alguien sin cuenta que pide los avisos desde una conexión.
func (e *env) pedir(t *testing.T, ip, email string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, origin+pedirAvisos, strings.NewReader(url.Values{"correo": {email}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	r.RemoteAddr = ip + ":4000"
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

type correoEstado struct{ to, subject, body, unsubscribe string }

// enviarEstado hace una pasada de correo y devuelve lo que habría salido hacia gente de fuera.
func enviarEstado(t *testing.T, e *env) []correoEstado {
	t.Helper()
	var out []correoEstado
	m := &notify.Mailer{Q: e.q, Status: e.pl, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>", BaseURL: origin, UnsubKey: claveEstado},
		Transport: func(to, subject, body, unsubscribe, _ string) error {
			if strings.HasSuffix(to, "@fuera.test") {
				out = append(out, correoEstado{to, subject, body, unsubscribe})
			}
			return nil
		}}
	if _, err := m.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	return out
}

// conAvisos es una instalación en la nube (la página nace publicada) con correo saliente y ana como administradora.
func conAvisos(t *testing.T) *env {
	t.Helper()
	e := newCloudEnv(t)
	e.srv.SetMail(true)
	e.srv.SetUnsubscribe(claveEstado)
	e.login(t)
	if _, err := e.pl.Exec(context.Background(), `UPDATE users SET is_instance_admin = true, display_name = 'Zutana Secreta' WHERE handle = 'ana'`); err != nil {
		t.Fatal(err)
	}
	return e
}

func abrirIncidente(t *testing.T, e *env, texto string) (nota string) {
	t.Helper()
	expect(t, e.cpost(t, adminEstado+"/incidentes", url.Values{"titulo": {"Lentitud"}, "parte": {"codigo"}, "texto": {texto}}), 303)
	var id string
	if err := e.pl.QueryRow(context.Background(), `SELECT id::text FROM service_incidents ORDER BY opened_at DESC LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return adminEstado + "/incidentes/" + id
}

// Sin confirmar no se recibe nada; los GET no cambian nada; la respuesta es la misma esté o no apuntada la dirección; la baja se
// aplica con un POST sin sesión ni Origin y borra la dirección.
func TestSeguirEstadoPorCorreo(t *testing.T) {
	e := conAvisos(t)
	ctx := context.Background()
	apuntadas := func() int { return e.cuenta(t, `SELECT count(*) FROM status_subscribers`) }
	respuesta := func(w *httptest.ResponseRecorder) string {
		return pageNonce.ReplaceAllString(expect(t, w, 200, respuestaAvisos), "")
	}

	primera := respuesta(e.pedir(t, "192.0.2.10", "Lee@Fuera.test"))
	if otra := respuesta(e.pedir(t, "192.0.2.10", "lee@fuera.test")); otra != primera {
		t.Error("pedir dos veces contesta distinto")
	}
	salio := enviarEstado(t, e)
	if len(salio) != 1 || salio[0].to != "lee@fuera.test" {
		t.Fatalf("confirmaciones: %+v", salio)
	}
	link := confirmEstadoRe.FindString(salio[0].body)
	if link == "" {
		t.Fatalf("sin enlace: %s", salio[0].body)
	}
	if n := len(enviarEstado(t, e)); n != 0 {
		t.Fatalf("la confirmación se repitió: %d", n)
	}
	nota := abrirIncidente(t, e, "Bajar tarda")
	if n := len(enviarEstado(t, e)); n != 0 || apuntadas() != 0 {
		t.Fatalf("sin confirmar no se recibe: %d correos, %d apuntadas", n, apuntadas())
	}

	expect(t, e.anon(t, link), 200, "Confirmar")
	if apuntadas() != 0 {
		t.Fatal("abrir el enlace ya apuntó")
	}
	anon := map[string]string{"anon": "1"}
	expect(t, e.post(t, link, nil, anon), 200, "Dirección apuntada")
	if w := e.post(t, link, nil, anon); w.Code != 404 {
		t.Errorf("enlace usado: %d", w.Code)
	}
	if apuntadas() != 1 {
		t.Fatalf("apuntadas: %d", apuntadas())
	}

	if ya := respuesta(e.pedir(t, "192.0.2.10", "lee@fuera.test")); ya != primera {
		t.Error("una dirección apuntada contesta distinto")
	}
	if n := len(enviarEstado(t, e)); n != 0 || e.cuenta(t, `SELECT count(*) FROM status_subscription_requests`) != 0 {
		t.Fatalf("a una apuntada no se le manda otra confirmación: %d", n)
	}
	expect(t, e.get(t, adminEstado), 200, "1 dirección confirmada recibe")
	if b := body(e.get(t, adminEstado)); strings.Contains(b, "lee@fuera.test") {
		t.Error("la administración no ve la lista")
	}

	expect(t, e.cpost(t, nota, url.Values{"texto": {"Ya va mejor"}}), 303)
	salio = enviarEstado(t, e)
	baja := origin + "/estado-del-servicio/correo/baja?t="
	if len(salio) != 1 || !strings.HasPrefix(salio[0].unsubscribe, baja) || !strings.Contains(salio[0].body, salio[0].unsubscribe) || !strings.Contains(salio[0].body, "Ya va mejor") {
		t.Fatalf("novedad: %+v", salio)
	}
	for _, no := range []string{"Zutana", "@ana", "Bajar tarda"} {
		if strings.Contains(salio[0].body, no) {
			t.Errorf("el correo no debería contener %q", no)
		}
	}

	path := strings.TrimPrefix(salio[0].unsubscribe, origin)
	expect(t, e.anon(t, path), 200, "Darme de baja")
	if apuntadas() != 1 {
		t.Fatal("abrir el enlace de baja ya borró")
	}
	if w := e.post(t, path+"x", nil, anon); w.Code != 404 {
		t.Errorf("baja con la firma cambiada: %d", w.Code)
	}
	// El clic único de RFC 8058: un POST sin cookie ni Origin.
	r := httptest.NewRequest(http.MethodPost, origin+path, strings.NewReader("List-Unsubscribe=One-Click"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	expect(t, w, 200, "Baja hecha")
	var queda int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM status_subscribers s WHERE strpos(s::text, 'lee@fuera.test') > 0`).Scan(&queda); err != nil || queda != 0 {
		t.Fatalf("la dirección sigue: %d %v", queda, err)
	}
	expect(t, e.cpost(t, nota, url.Values{"accion": {"cerrar"}}), 303)
	if n := len(enviarEstado(t, e)); n != 0 {
		t.Errorf("tras la baja: %d correos", n)
	}
}

// Los topes: por conexión, por dirección (sin que se note) y entre todas; y las peticiones caducan.
func TestSeguirEstadoTopes(t *testing.T) {
	e := conAvisos(t)
	ctx := context.Background()
	pendientes := func() int { return e.cuenta(t, `SELECT count(*) FROM status_subscription_requests`) }
	exec := func(sql string) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}

	for i := range 5 {
		expect(t, e.pedir(t, "198.51.100.1", "n"+strconv.Itoa(i)+"@fuera.test"), 200, respuestaAvisos)
	}
	if w := e.pedir(t, "198.51.100.1", "n5@fuera.test"); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("tope por conexión: %d", w.Code)
	}

	for i := range 10 {
		expect(t, e.pedir(t, "203.0.113."+strconv.Itoa(i+1), "victima@fuera.test"), 200, respuestaAvisos)
	}
	if n := e.cuenta(t, `SELECT hits FROM auth_throttle WHERE key = 'estado:correo:todas'`); n != 8 {
		t.Errorf("la dirección en su tope gasta del de todas: %d", n)
	}
	mandados := 0
	for _, c := range enviarEstado(t, e) {
		if c.to == "victima@fuera.test" {
			mandados++
		}
	}
	if mandados != 1 {
		t.Errorf("confirmaciones a la misma dirección: %d", mandados)
	}

	exec(`UPDATE auth_throttle SET hits = 30 WHERE key = 'estado:correo:todas'`)
	antes := pendientes()
	if w := e.pedir(t, "192.0.2.77", "nueva@fuera.test"); w.Code != http.StatusTooManyRequests {
		t.Errorf("tope entre todas: %d", w.Code)
	}
	if pendientes() != antes {
		t.Error("por encima del tope se guardó algo")
	}
	if w := e.pedir(t, "192.0.2.78", "no-es-un-correo"); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("dirección mal escrita: %d", w.Code)
	}

	exec(`UPDATE status_subscription_requests SET expires_at = now() - interval '1 second'`)
	enviarEstado(t, e)
	if n := pendientes(); n != 0 {
		t.Errorf("las caducadas siguen: %d", n)
	}
}

// Sin correo saliente no se ofrece; con la página retirada no hay canal ni formulario, y lo pendiente no sale.
func TestSeguirEstadoDisponibilidad(t *testing.T) {
	apagada := newEnv(t)
	apagada.srv.SetMail(true)
	apagada.srv.SetUnsubscribe(claveEstado)
	if w := apagada.anon(t, feedEstado); w.Code != 404 {
		t.Errorf("canal con la página apagada: %d", w.Code)
	}
	if w := apagada.pedir(t, "192.0.2.1", "lee@fuera.test"); w.Code != 404 {
		t.Errorf("formulario con la página apagada: %d", w.Code)
	}

	e := newCloudEnv(t)
	b := expect(t, e.anon(t, paginaEstado), 200, feedEstado)
	if strings.Contains(b, `name="correo"`) {
		t.Error("sin correo saliente no se ofrece")
	}
	if w := e.pedir(t, "192.0.2.1", "lee@fuera.test"); w.Code != 404 {
		t.Errorf("formulario sin correo saliente: %d", w.Code)
	}
	e.srv.SetMail(true)
	e.srv.SetUnsubscribe(claveEstado)
	expect(t, e.anon(t, paginaEstado), 200, `name="correo"`)
}

// El canal Atom dice lo mismo que la página, sin quién lo escribió.
func TestSeguirEstadoAtom(t *testing.T) {
	e := conAvisos(t)
	nota := abrirIncidente(t, e, "<b>Bajar</b> tarda")
	expect(t, e.cpost(t, nota, url.Values{"accion": {"cerrar"}}), 303)
	w := e.anon(t, feedEstado)
	b := expect(t, w, 200, "<feed", "Lentitud", "Resuelto.", "&lt;b&gt;Bajar")
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/atom+xml") {
		t.Errorf("tipo: %q", ct)
	}
	if n := strings.Count(b, "<entry>"); n != 2 {
		t.Errorf("entradas: %d", n)
	}
	for _, no := range []string{"Zutana", "@ana"} {
		if strings.Contains(b, no) {
			t.Errorf("el canal no debería contener %q", no)
		}
	}
}
