package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
)

// desde pide un código desde la IP dada, como alguien de fuera: sin cookies.
func (p *puerta) desde(t *testing.T, ip, path, email string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, origin+path, strings.NewReader(url.Values{"email": {email}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	r.RemoteAddr = ip + ":5000"
	if strings.Contains(ip, ":") {
		r.RemoteAddr = "[" + ip + "]:5000"
	}
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	return w
}

// pasaUnaHora envejece los contadores por hora, sin tocar los del día.
func (p *puerta) pasaUnaHora(t *testing.T) {
	t.Helper()
	if _, err := p.pl.Exec(context.Background(), `UPDATE auth_throttle SET window_start = window_start - interval '61 minutes' WHERE key ~ ':(ip|red|correo):' OR key LIKE 'alta-ip:%' OR key LIKE 'alta-red:%'`); err != nil {
		t.Fatal(err)
	}
}

// El ataque que se vio en una máquina de pruebas: tres IP bastaban para dejar a todos sin alta ni recuperación 24 h.
func TestPuertaAtaqueDeTresIPs(t *testing.T) {
	p := newPuerta(t, "open", true, true, func(c *config.Config) { c.AccessCodesPerDay = 40 })
	p.mailer.Cfg.DailyLimit = 60
	p.signUp(t, "vieja@example.com", "vieja")
	clear(p.jar)
	for _, h := range []string{"atacante-uno", "atacante-dos", "atacante-tres"} { // las tres IP tienen además cuentas propias
		p.pasaUnaHora(t)
		p.signUp(t, h+"@example.com", h)
		clear(p.jar)
	}
	p.pasaUnaHora(t)
	p.inbox()

	for hour := range 4 {
		for a, ip := range []string{"203.0.113.10", "198.51.100.20", "198.18.5.30"} {
			for i := range 8 {
				p.desde(t, ip, "/registro/correo", fmt.Sprintf("relleno-%d-%d-%d@example.com", a, hour, i))
				p.desde(t, ip, "/recuperar/correo", []string{"atacante-uno", "atacante-dos", "atacante-tres"}[i%3]+"@example.com")
			}
			for i := range 8 {
				p.desde(t, ip, "/recuperar/correo", fmt.Sprintf("nadie-%d-%d-%d@example.com", a, hour, i))
			}
		}
		p.pasaUnaHora(t)
	}
	if n := len(p.inbox()); n != 18+9 {
		t.Fatalf("tres IP mandan como mucho 18 códigos de alta y 9 de recuperación, no %d en total", n)
	}
	if n := p.cuenta(t, `SELECT coalesce(sum(hits), 0) FROM auth_throttle WHERE key = 'envio:recuperar:total'`); n != 9 {
		t.Fatalf("cuentas de la reserva: %d", n)
	}
	w := p.desde(t, "203.0.113.10", "/registro/correo", "uno-mas@example.com")
	expect(t, w, 429, "vuelve a probar dentro de")
	if w.Header().Get("Retry-After") == "" {
		t.Error("falta Retry-After")
	}

	// Otra persona se registra y la de antes recupera su cuenta.
	clear(p.jar)
	p.signUp(t, "nueva@example.com", "nueva")
	clear(p.jar)
	goesTo(t, p.send(t, "/recuperar/correo", url.Values{"email": {"vieja@example.com"}}), "/recuperar/codigo")
	goesTo(t, p.send(t, "/recuperar/codigo", url.Values{"codigo": {p.code(t)}}), "/recuperar/passkey")
	if w := register(t, p, "/recuperar/passkey/inicio", "/recuperar/passkey/fin", map[string]string{}); w.Code != 200 {
		t.Fatalf("recuperar: %d %s", w.Code, w.Body.String())
	}
}

func TestPuertaTechoPorSeparadoSinDelatarCuentas(t *testing.T) {
	// Cuatro al día: tres para altas y uno para recuperar.
	p := newPuerta(t, "open", true, true, func(c *config.Config) { c.AccessCodesPerDay = 4 })
	p.signUp(t, "ana@example.com", "ana")
	clear(p.jar)
	p.signUp(t, "bea@example.com", "bea")
	clear(p.jar)
	p.inbox()

	for i := range 5 {
		goesTo(t, p.desde(t, fmt.Sprintf("203.0.%d.1", i), "/recuperar/correo", fmt.Sprintf("nadie%d@example.com", i)), "/recuperar/codigo")
	}
	goesTo(t, p.desde(t, "198.51.100.1", "/recuperar/correo", "ana@example.com"), "/recuperar/codigo")
	if n := len(p.inbox()); n != 1 {
		t.Fatalf("la reserva para recuperar estaba entera: %d correos", n)
	}
	// La primera del día de otra cuenta sale aunque la reserva esté gastada, y dos como mucho.
	for i := range 2 {
		goesTo(t, p.desde(t, fmt.Sprintf("198.18.%d.1", i), "/recuperar/correo", "bea@example.com"), "/recuperar/codigo")
		if n := len(p.inbox()); n != 1 {
			t.Fatalf("garantizado %d: %d correos", i, n)
		}
	}
	p.desde(t, "198.18.8.1", "/recuperar/correo", "nadie@example.com")
	p.desde(t, "198.18.9.1", "/recuperar/correo", "nadie@example.com")
	// Gastada la reserva y las garantizadas: la dirección con cuenta y la que no la tiene reciben la misma respuesta, y no
	// sale correo.
	con := p.desde(t, "198.51.101.1", "/recuperar/correo", "bea@example.com")
	sin := p.desde(t, "198.51.102.1", "/recuperar/correo", "nadie@example.com")
	if con.Code != sin.Code || con.Header().Get("Location") != sin.Header().Get("Location") || con.Body.String() != sin.Body.String() {
		t.Fatalf("la respuesta delata la cuenta: %d %q / %d %q", con.Code, con.Header().Get("Location"), sin.Code, sin.Header().Get("Location"))
	}
	if n := len(p.inbox()); n != 0 {
		t.Fatalf("no sale correo: %d", n)
	}
	// Las altas siguen teniendo la suya (queda una de tres) y, al gastarla, se dice cuándo volver.
	goesTo(t, p.desde(t, "198.51.103.1", "/registro/correo", "cris@example.com"), "/registro/codigo")
	for _, email := range []string{"dani@example.com", "ana@example.com"} {
		expect(t, p.desde(t, "198.51.104.1", "/registro/correo", email), 429, "no se pueden mandar más códigos", "vuelve a probar dentro de")
	}
}

func TestPuertaFrenoPorRed(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	n := 0
	ask := func(ip string) int {
		n++
		return p.desde(t, ip, "/registro/correo", fmt.Sprintf("r%d@example.com", n)).Code
	}
	for _, ip := range []string{"203.0.113.1", "203.0.113.2"} {
		for range 4 {
			if c := ask(ip); c != 303 {
				t.Fatalf("%s: %d", ip, c)
			}
		}
	}
	if c := ask("203.0.113.3"); c != 429 {
		t.Fatalf("la red /24 entera tiene su tope: %d", c)
	}
	for i := range 4 { // en IPv6 toda una /64 es una sola IP
		if c := ask(fmt.Sprintf("2001:db8:1:1::%d", i+1)); c != 303 {
			t.Fatalf("IPv6: %d", c)
		}
	}
	if c := ask("2001:db8:1:1::99"); c != 429 {
		t.Fatalf("la /64 gastó lo suyo: %d", c)
	}
	// Gmail no mira los puntos: es la misma dirección.
	for i, email := range []string{"a.n.a@gmail.com", "an.a@googlemail.com", "ana+x@gmail.com"} {
		if c := p.desde(t, fmt.Sprintf("198.18.%d.1", i), "/registro/correo", email).Code; c != 303 {
			t.Fatalf("%s: %d", email, c)
		}
	}
	expect(t, p.desde(t, "198.18.9.1", "/registro/correo", "ana@gmail.com"), 429, "Demasiados intentos")
}

type registroDePrueba struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (r *registroDePrueba) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.Write(b)
}

func (r *registroDePrueba) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

func TestPuertaUsuarioMientrasSeEscribe(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	check := func(handle string) (out struct {
		Nombre, Texto, Sugerencia string
		Libre                     bool
	}) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"handle": handle})
		w := p.sendJSON(t, "/registro/cuenta/nombre", body)
		if w.Code != 200 {
			t.Fatalf("%q: %d %s", handle, w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if w := p.sendJSON(t, "/registro/cuenta/nombre", []byte(`{"handle":"carmen"}`)); w.Code != 400 {
		t.Fatalf("sin un alta en curso no contesta: %d %s", w.Code, w.Body.String())
	}
	goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {"secreta.persona@example.com"}}), "/registro/codigo")
	if w := p.sendJSON(t, "/registro/cuenta/nombre", []byte(`{"handle":"carmen"}`)); w.Code != 400 {
		t.Fatalf("sin el correo confirmado tampoco: %d", w.Code)
	}
	goesTo(t, p.send(t, "/registro/codigo", url.Values{"codigo": {p.code(t)}}), "/registro/cuenta")
	expect(t, p.visit(t, "/registro/cuenta"), 200, "De 2 a 39 letras", `data-comprobar="/registro/cuenta/nombre"`, `autocapitalize="none"`)

	if got := check(" Juan  Pérez "); got.Nombre != "juan-perez" || !got.Libre || !strings.Contains(got.Texto, "Quedará como «juan-perez»") {
		t.Errorf("corregido: %+v", got)
	}
	if got := check("Carmen"); got.Libre || got.Sugerencia != "carmen-2" {
		t.Errorf("ocupado: %+v", got)
	}
	if got := check("admin"); got.Libre || got.Sugerencia != "secreta-persona" {
		t.Errorf("reservado: %+v", got)
	}
	if got := check("juan@example.com"); got.Libre || got.Sugerencia != "juan" || !strings.Contains(got.Texto, "correo") {
		t.Errorf("un correo como usuario: %+v", got)
	}

	// Los rechazos se anotan con un código, sin lo escrito ni el correo.
	var log registroDePrueba
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)
	for handle, motivo := range map[string]string{"r00t": "reservado", "carrnen": "ocupado", "z": "formato"} {
		w := p.sendJSON(t, "/registro/cuenta/inicio", []byte(`{"handle":"`+handle+`"}`))
		if w.Code == 200 || !strings.Contains(log.String(), "motivo="+motivo) {
			t.Errorf("%s: %d, motivo %s en %s", handle, w.Code, motivo, log.String())
		}
	}
	w := p.sendJSON(t, "/registro/cuenta/inicio", []byte(`{"handle":"Ana Ruiz","display_name":"Ana"}`))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"ana-ruiz"`) {
		t.Fatalf("mayúsculas y espacios se corrigen: %d %s", w.Code, w.Body.String())
	}
	if _, err := p.pl.Exec(context.Background(), `UPDATE email_codes SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	expect(t, p.sendJSON(t, "/registro/cuenta/inicio", []byte(`{"handle":"ana"}`)), 400, "venció")
	out := log.String()
	if !strings.Contains(out, "motivo=vencido") {
		t.Errorf("falta el motivo vencido: %s", out)
	}
	for _, secret := range []string{"secreta", "r00t", "carrnen", "ana-ruiz", "Ana Ruiz"} {
		if strings.Contains(out, secret) {
			t.Errorf("el registro lleva %q: %s", secret, out)
		}
	}
}

func TestPuertaUsuarioTieneTope(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {"ana@example.com"}}), "/registro/codigo")
	goesTo(t, p.send(t, "/registro/codigo", url.Values{"codigo": {p.code(t)}}), "/registro/cuenta")
	for i := range 41 {
		w := p.sendJSON(t, "/registro/cuenta/nombre", []byte(`{"handle":"carmen"}`))
		if want := map[bool]int{true: 200, false: 429}[i < 40]; w.Code != want {
			t.Fatalf("comprobación %d: %d %s", i+1, w.Code, w.Body.String())
		}
	}
}

// Con el tope de cuentas lleno no se ofrece crear ninguna, y la invitación de la administración sigue a mano.
func TestPuertaConElTopeLleno(t *testing.T) {
	p := newPuerta(t, "open", true, true, func(c *config.Config) { c.MaxAccounts = 1 })
	page := expect(t, p.visit(t, "/registro"), 200, "Ahora mismo no se pueden crear cuentas nuevas", `action="/registro/invitacion"`)
	if strings.Contains(page, `action="/registro/correo"`) {
		t.Error("lleno no se ofrece el correo")
	}
	for _, email := range []string{"nueva@example.com", "otra@example.com"} {
		expect(t, p.send(t, "/registro/correo", url.Values{"email": {email}}), 403, "no se pueden crear cuentas nuevas")
	}
	if n := len(p.inbox()); n != 0 {
		t.Fatalf("no sale correo: %d", n)
	}
	if _, _, err := p.service.StartEmailCode(context.Background(), auth.EmailRequest{Purpose: auth.CodeRecover, Email: "carmen@example.com", IP: "203.0.113.9"}); err != nil {
		t.Errorf("recuperar no depende del tope: %v", err)
	}
}

// Con las altas del día gastadas se responde 429 con cuándo volver, aunque queden plazas del tope total.
func TestPuertaConLasAltasDelDiaGastadas(t *testing.T) {
	p := newPuerta(t, "open", true, true, func(c *config.Config) { c.SignupsPerDay = 1 }) // la primera cuenta es de hoy
	w := p.send(t, "/registro/correo", url.Values{"email": {"nueva@example.com"}})
	expect(t, w, 429, "no se pueden crear más cuentas nuevas")
	if w.Header().Get("Retry-After") == "" {
		t.Error("falta Retry-After")
	}
	if n := len(p.inbox()); n != 0 {
		t.Fatalf("no sale correo: %d", n)
	}
}

// El cupo del día avanza igual tenga o no cuenta la dirección: ni el aviso de «pocos envíos» ni el 429 la delatan.
func TestPuertaElCupoNoDelataCuentas(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	p.signUp(t, "ana@example.com", "ana")
	clear(p.jar)
	p.inbox()
	p.mailer.Cfg.DailyLimit = 100
	const gastado = `SELECT coalesce(sum(sent), 0) FROM mail_days`
	before := p.cuenta(t, gastado)
	p.desde(t, "198.51.100.1", "/recuperar/correo", "ana@example.com")
	p.inbox()
	withAccount := p.cuenta(t, gastado)
	p.desde(t, "198.51.101.1", "/recuperar/correo", "nadie@example.com")
	if n := len(p.inbox()); n != 0 {
		t.Fatalf("sin cuenta no sale correo: %d", n)
	}
	if got := p.cuenta(t, gastado); withAccount-before != 1 || got-withAccount != 1 {
		t.Fatalf("cupo: %d, %d, %d", before, withAccount, got)
	}
}
