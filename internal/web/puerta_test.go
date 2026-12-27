package web_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/fxamacker/cbor/v2"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web"
)

// puerta es una instalación con su política de altas, un correo de mentira y un navegador con varias cookies.
type puerta struct {
	*env
	jar    map[string]*http.Cookie
	mailer *notify.Mailer
	mu     sync.Mutex
	mail   []auth.Mail
}

func newPuerta(t *testing.T, policy string, withMail, withOwner bool, opts ...func(*config.Config)) *puerta {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir(), Signup: policy}
	for _, o := range opts {
		o(&cfg)
	}
	srv, err := web.New(context.Background(), cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	p := &puerta{env: &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}, jar: map[string]*http.Cookie{}}
	if withMail {
		p.mailer = &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "smtp.prueba:587", From: "j@prueba.test"}, Transport: func(to, subject, body, _, _ string) error {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.mail = append(p.mail, auth.Mail{To: to, Subject: subject, Body: body})
			return nil
		}}
		srv.SetAccessMail(p.mailer)
	}
	if withOwner {
		if _, err := q.CreateUser(context.Background(), store.CreateUserParams{Handle: "carmen", DisplayName: "Carmen"}); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func (p *puerta) do(t *testing.T, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	for _, c := range p.jar {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(p.jar, c.Name)
		} else {
			p.jar[c.Name] = c
		}
	}
	return w
}

func (p *puerta) visit(t *testing.T, path string, referer ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, origin+path, nil)
	if len(referer) > 0 {
		r.Header.Set("Referer", referer[0])
	}
	return p.do(t, r)
}

func (p *puerta) send(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, origin+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	return p.do(t, r)
}

func (p *puerta) sendJSON(t *testing.T, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, origin+path, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	return p.do(t, r)
}

// inbox devuelve los correos enviados hasta ahora y los olvida.
func (p *puerta) inbox() []auth.Mail {
	p.srv.WaitAccessMail()
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.mail
	p.mail = nil
	return out
}

var codeRe = regexp.MustCompile(`Tu código es (\d{6})`)

func (p *puerta) code(t *testing.T) string {
	t.Helper()
	mails := p.inbox()
	if len(mails) != 1 {
		t.Fatalf("se esperaba un correo: %+v", mails)
	}
	m := codeRe.FindStringSubmatch(mails[0].Body)
	if m == nil {
		t.Fatalf("el correo no trae código: %s", mails[0].Body)
	}
	return m[1]
}

func goesTo(t *testing.T, w *httptest.ResponseRecorder, to string) {
	t.Helper()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != to {
		t.Fatalf("se esperaba ir a %s: %d %q %.200s", to, w.Code, w.Header().Get("Location"), w.Body.String())
	}
}

// register responde a una ceremonia de registro con una passkey de software (ES256, sin attestation).
func register(t *testing.T, p *puerta, start, finish string, request any) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(request)
	w := p.sendJSON(t, start, body)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", start, w.Code, w.Body.String())
	}
	var options struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &options); err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	cose, _ := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: key.PublicKey.X.FillBytes(make([]byte, 32)), -3: key.PublicKey.Y.FillBytes(make([]byte, 32))})
	var ad bytes.Buffer
	rp := sha256.Sum256([]byte("localhost"))
	ad.Write(rp[:])
	ad.WriteByte(0x01 | 0x04 | 0x40)
	ad.Write(make([]byte, 4+16))
	_ = binary.Write(&ad, binary.BigEndian, uint16(len(id)))
	ad.Write(id)
	ad.Write(cose)
	att, _ := cbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": ad.Bytes()})
	client, _ := json.Marshal(map[string]any{"type": "webauthn.create", "challenge": options.PublicKey.Challenge, "origin": origin, "crossOrigin": false})
	b64 := base64.RawURLEncoding
	cred, _ := json.Marshal(map[string]any{"id": b64.EncodeToString(id), "rawId": b64.EncodeToString(id), "type": "public-key",
		"response":               map[string]any{"clientDataJSON": b64.EncodeToString(client), "attestationObject": b64.EncodeToString(att)},
		"clientExtensionResults": map[string]any{}})
	return p.sendJSON(t, finish, cred)
}

// signUp recorre el alta con correo hasta tener sesión y devuelve adónde manda al terminar.
func (p *puerta) signUp(t *testing.T, email, handle string) string {
	t.Helper()
	goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {email}}), "/registro/codigo")
	goesTo(t, p.send(t, "/registro/codigo", url.Values{"codigo": {p.code(t)}}), "/registro/cuenta")
	w := register(t, p, "/registro/cuenta/inicio", "/registro/cuenta/fin", map[string]string{"handle": handle})
	if w.Code != 200 || p.jar[auth.CookieName] == nil {
		t.Fatalf("alta: %d %s", w.Code, w.Body.String())
	}
	var out struct{ Redirect string }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out.Redirect
}

func TestPuertaSegunLaPolitica(t *testing.T) {
	t.Run("abierto", func(t *testing.T) {
		p := newPuerta(t, "open", true, true)
		expect(t, p.visit(t, "/entrar"), 200, "¿No tienes cuenta?", "Crear cuenta", `href="/registro"`, `href="/recuperar"`)
		page := expect(t, p.visit(t, "/registro"), 200, "Crear una cuenta", `action="/registro/correo"`, "Tengo una invitación")
		if strings.Contains(page, "Continuar con GitHub") {
			t.Error("GitHub no está configurado: no se ofrece")
		}
		if strings.Contains(expect(t, p.visit(t, "/recuperar"), 200, `action="/recuperar/correo"`), "admin enlace") {
			t.Error("la página pública no enseña comandos")
		}
	})
	t.Run("abierto sin correo ni proveedores", func(t *testing.T) {
		p := newPuerta(t, "open", false, true)
		expect(t, p.visit(t, "/registro"), 200, "Todavía no hay ninguna forma de crear cuentas", `action="/registro/invitacion"`)
		if w := p.send(t, "/registro/correo", url.Values{"email": {"ana@example.com"}}); w.Code != 404 {
			t.Fatalf("sin correo saliente no se ofrece: %d", w.Code)
		}
		if strings.Contains(body(p.visit(t, "/recuperar")), "/recuperar/correo") {
			t.Error("sin correo saliente no se recupera por correo")
		}
	})
	t.Run("con invitación", func(t *testing.T) {
		p := newPuerta(t, "invite", true, true)
		expect(t, p.visit(t, "/entrar"), 200, "se crean con invitación", "Tengo una invitación")
		page := expect(t, p.visit(t, "/registro"), 200, "Las cuentas nuevas son con invitación", `action="/registro/invitacion"`)
		if strings.Contains(page, "/registro/correo") {
			t.Error("con invitación no hay alta libre")
		}
		if w := p.send(t, "/registro/correo", url.Values{"email": {"ana@example.com"}}); w.Code != 404 {
			t.Fatalf("alta libre con invitación: %d", w.Code)
		}
		token := "jh_inv_" + strings.Repeat("Ab3_", 8)
		for _, pasted := range []string{token, " https://otro.example/invitacion/" + token + "?x=1 ", "Te invito: " + origin + "/invitacion/" + token} {
			goesTo(t, p.send(t, "/registro/invitacion", url.Values{"invitacion": {pasted}}), "/invitacion/"+token)
		}
		expect(t, p.send(t, "/registro/invitacion", url.Values{"invitacion": {"https://otro.example/"}}), 422, "no es un enlace ni un código")
	})
	t.Run("cerrado", func(t *testing.T) {
		p := newPuerta(t, "closed", true, true)
		expect(t, p.visit(t, "/entrar"), 200, "no admite cuentas nuevas")
		page := expect(t, p.visit(t, "/registro"), 200, "No se admiten cuentas nuevas")
		if strings.Contains(page, "<form") && strings.Contains(page, "/registro/") {
			t.Error("cerrado no ofrece formularios de alta")
		}
		if w := p.send(t, "/registro/correo", url.Values{"email": {"ana@example.com"}}); w.Code != 404 {
			t.Fatalf("alta libre cerrada: %d", w.Code)
		}
		if w := p.send(t, "/registro/invitacion", url.Values{"invitacion": {"jh_inv_" + strings.Repeat("a", 32)}}); w.Code != 422 {
			t.Fatalf("invitación pegada con las altas cerradas: %d", w.Code)
		}
	})
}

// La primera cuenta de una instalación nueva no la crea un desconocido por ninguna de las vías nuevas.
func TestPuertaPrimeraCuenta(t *testing.T) {
	for _, policy := range []string{"open", "invite", "closed"} {
		t.Run(policy, func(t *testing.T) {
			p := newPuerta(t, policy, true, false)
			expect(t, p.visit(t, "/registro"), 200, "Crear al dueño")
			goesTo(t, p.visit(t, "/entrar"), "/registro")
			goesTo(t, p.visit(t, "/recuperar"), "/registro")
			w := p.send(t, "/registro/correo", url.Values{"email": {"intruso@example.com"}})
			if policy == "open" {
				goesTo(t, w, "/registro")
			} else if w.Code != 404 {
				t.Fatalf("alta libre: %d", w.Code)
			}
			if w := p.sendJSON(t, "/registro/cuenta/inicio", []byte(`{"handle":"intruso"}`)); w.Code != 400 {
				t.Fatalf("alta sin código: %d", w.Code)
			}
			if mails := p.inbox(); len(mails) != 0 {
				t.Fatalf("no sale correo: %+v", mails)
			}
			if n := p.cuenta(t, `SELECT count(*) FROM users`); n != 0 {
				t.Fatalf("cuentas creadas: %d", n)
			}
		})
	}
}

func TestPuertaAltaConCorreo(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	// Se pulsó «Entrar» desde un proyecto: allí se vuelve.
	p.visit(t, "/entrar", origin+"/equipo/jig/")
	goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {" Ana@Example.com "}}), "/registro/codigo")
	code := p.code(t)
	expect(t, p.visit(t, "/registro/codigo"), 200, "ana@example.com", `autocomplete="one-time-code"`)
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	expect(t, p.send(t, "/registro/codigo", url.Values{"codigo": {wrong}}), 422, "no es correcto")
	if w := p.visit(t, "/registro/cuenta"); w.Header().Get("Location") != "/registro/codigo" {
		t.Fatalf("sin código escrito no se elige usuario: %d", w.Code)
	}
	goesTo(t, p.send(t, "/registro/codigo", url.Values{"codigo": {code[:3] + " " + code[3:]}}), "/registro/cuenta")
	expect(t, p.visit(t, "/registro/cuenta"), 200, "Elige tu usuario", `data-passkey="invitado"`, `data-fin="/registro/cuenta/fin"`)
	for handle, want := range map[string]int{"admin": 400, "adm1n": 400, "j1ghub": 400, "entrar": 400, "car-men": 409, "carrnen": 409, "X!": 400} {
		if w := p.sendJSON(t, "/registro/cuenta/inicio", []byte(`{"handle":"`+handle+`"}`)); w.Code != want {
			t.Errorf("usuario %q: %d (se esperaba %d) %s", handle, w.Code, want, w.Body.String())
		}
	}
	w := register(t, p, "/registro/cuenta/inicio", "/registro/cuenta/fin", map[string]string{"handle": "ana", "display_name": "Ana Ruiz"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"redirect":"/"`) || p.jar[auth.CookieName] == nil {
		t.Fatalf("alta: %d %s", w.Code, w.Body.String())
	}
	goesTo(t, p.visit(t, "/proyectos"), "/equipo/jig/")
	ana := mustUser(t, p.env, "ana")
	if ana.Email == nil || *ana.Email != "ana@example.com" || ana.DisplayName != "Ana Ruiz" {
		t.Fatalf("cuenta: %+v", ana)
	}
	if n := p.cuenta(t, `SELECT count(*) FROM account_emails WHERE email = 'ana@example.com' AND user_id = $1`, ana.ID); n != 1 {
		t.Fatalf("correo demostrado: %d", n)
	}
	if n := p.cuenta(t, `SELECT count(*) FROM sessions WHERE user_id = $1 AND confirmed_method = 'passkey'`, ana.ID); n != 1 {
		t.Fatalf("sesión de la passkey: %d", n)
	}
	// El código no vale dos veces.
	if w := p.sendJSON(t, "/registro/cuenta/inicio", []byte(`{"handle":"otra"}`)); w.Code != 400 {
		t.Fatalf("código reutilizado: %d", w.Code)
	}

	// La misma dirección otra vez: idéntica respuesta, sin código y con un correo que explica cómo entrar.
	clear(p.jar)
	goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {"ana@example.com"}}), "/registro/codigo")
	mails := p.inbox()
	if len(mails) != 1 || !strings.Contains(mails[0].Subject, "Ya tienes una cuenta") || codeRe.MatchString(mails[0].Body) || !strings.Contains(mails[0].Body, origin+"/recuperar") {
		t.Fatalf("correo a quien ya tiene cuenta: %+v", mails)
	}
	expect(t, p.send(t, "/registro/codigo", url.Values{"codigo": {"123456"}}), 422, "no es correcto")
}

func TestPuertaDestinoSoloPropio(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	for _, bad := range []string{"https://otro.example/equipo/jig/", origin + "/registro", origin + "/salir", origin + "/avisos/baja?t=valorDePrueba", ""} {
		p.visit(t, "/entrar", bad)
		if c := p.jar["jighub_volver"]; c != nil {
			t.Fatalf("%q no se recuerda: %s", bad, c.Value)
		}
	}
	for _, bad := range []string{"//otro.example", "https://otro.example", `/\otro.example`} {
		p.visit(t, "/registro?volver="+url.QueryEscape(bad))
		if c := p.jar["jighub_volver"]; c != nil {
			t.Fatalf("%q no se recuerda: %s", bad, c.Value)
		}
	}
}

func TestPuertaFrenos(t *testing.T) {
	t.Run("correo temporal y dirección mala", func(t *testing.T) {
		p := newPuerta(t, "open", true, true)
		expect(t, p.send(t, "/registro/correo", url.Values{"email": {"x@mailinator.com"}}), 422, "correo temporales")
		expect(t, p.send(t, "/registro/correo", url.Values{"email": {"x@sub.yopmail.com"}}), 422, "correo temporales")
		expect(t, p.send(t, "/registro/correo", url.Values{"email": {"nada"}}), 422, "no parece válida")
	})
	t.Run("por dirección de correo", func(t *testing.T) {
		p := newPuerta(t, "open", true, true)
		for _, email := range []string{"ana@example.com", "ana+1@example.com", "ANA@example.com"} {
			goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {email}}), "/registro/codigo")
		}
		expect(t, p.send(t, "/registro/correo", url.Values{"email": {"ana+9@example.com"}}), 429, "Demasiados intentos", "vuelve a probar dentro de")
		if n := len(p.inbox()); n != 3 {
			t.Fatalf("correos: %d", n)
		}
	})
	t.Run("por IP", func(t *testing.T) {
		p := newPuerta(t, "open", true, true)
		for i := range 4 {
			goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {"p" + string(rune('a'+i)) + "@example.com"}}), "/registro/codigo")
		}
		expect(t, p.send(t, "/registro/correo", url.Values{"email": {"otra@example.com"}}), 429, "Demasiados intentos")
	})
	t.Run("techo de la instalación", func(t *testing.T) {
		pool := dbtest.Pool(t)
		a, err := auth.New(pool, store.New(pool), origin, false)
		if err != nil {
			t.Fatal(err)
		}
		a.CodesPerDay = 3 // dos para altas y uno para recuperar
		ask := func(email, ip string) error {
			_, _, err := a.StartEmailCode(context.Background(), auth.EmailRequest{Purpose: auth.CodeSignup, Email: email, IP: ip, BaseURL: origin})
			return err
		}
		for i := range 2 {
			if err := ask("t"+string(rune('a'+i))+"@example.com", "203.0.113."+string(rune('1'+i))); err != nil {
				t.Fatal(err)
			}
		}
		if err := ask("otra@example.com", "203.0.113.9"); !errors.Is(err, auth.ErrNoMoreCodes) {
			t.Fatalf("techo global: %v", err)
		}
	})
	t.Run("cupo de correo del día", func(t *testing.T) {
		p := newPuerta(t, "open", true, true)
		p.mailer.Cfg.DailyLimit = 2 // las altas llegan al 85 %: aquí, uno
		goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {"ana@example.com"}}), "/registro/codigo")
		if n := len(p.inbox()); n != 1 {
			t.Fatalf("correos: %d", n)
		}
		// Lo último del cupo es para recuperar: a las altas ya no les queda.
		expect(t, p.send(t, "/registro/correo", url.Values{"email": {"otra@example.com"}}), 429, "no se pueden mandar más códigos", "vuelve a probar dentro de")
		goesTo(t, p.send(t, "/recuperar/correo", url.Values{"email": {"nadie@example.com"}}), "/recuperar/codigo")
		p.inbox() // espera al cupo gastado antes de cambiar el tope
		p.mailer.Cfg.DailyLimit = 1
		// Gastado el cupo, se dice lo mismo tenga o no cuenta la dirección.
		for _, path := range []string{"/registro/correo", "/recuperar/correo"} {
			expect(t, p.send(t, path, url.Values{"email": {"otra@example.com"}}), 429, "no se pueden mandar más códigos")
		}
	})
	t.Run("intentos de código", func(t *testing.T) {
		p := newPuerta(t, "open", true, true)
		goesTo(t, p.send(t, "/registro/correo", url.Values{"email": {"ana@example.com"}}), "/registro/codigo")
		code := p.code(t)
		wrong := "000000"
		if code == wrong {
			wrong = "000001"
		}
		for range 4 {
			expect(t, p.send(t, "/registro/codigo", url.Values{"codigo": {wrong}}), 422, "no es correcto")
		}
		goesTo(t, p.send(t, "/registro/codigo", url.Values{"codigo": {wrong}}), "/registro")
		if n := p.cuenta(t, `SELECT count(*) FROM email_codes WHERE attempts = 5 AND verified_at IS NULL`); n != 1 {
			t.Fatalf("intentos contados: %d", n)
		}
	})
}

func TestPuertaRecuperarPorCorreo(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	p.signUp(t, "ana@example.com", "ana")
	ana := mustUser(t, p.env, "ana")
	clear(p.jar)

	// Una dirección sin cuenta recibe la misma respuesta y ningún correo.
	goesTo(t, p.send(t, "/recuperar/correo", url.Values{"email": {"nadie@example.com"}}), "/recuperar/codigo")
	if mails := p.inbox(); len(mails) != 0 {
		t.Fatalf("sin cuenta no sale correo: %+v", mails)
	}
	expect(t, p.send(t, "/recuperar/codigo", url.Values{"codigo": {"123456"}}), 422, "no es correcto")

	goesTo(t, p.send(t, "/recuperar/correo", url.Values{"email": {"ana@example.com"}}), "/recuperar/codigo")
	goesTo(t, p.send(t, "/recuperar/codigo", url.Values{"codigo": {p.code(t)}}), "/recuperar/passkey")
	if p.jar[auth.CookieName] != nil {
		t.Fatal("el código no abre sesión")
	}
	expect(t, p.visit(t, "/recuperar/passkey"), 200, "@ana", `data-passkey="agregar"`)
	w := register(t, p, "/recuperar/passkey/inicio", "/recuperar/passkey/fin", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "/ajustes/seguridad") || p.jar[auth.CookieName] == nil {
		t.Fatalf("passkey de recuperación: %d %s", w.Code, w.Body.String())
	}
	if n := p.cuenta(t, `SELECT count(*) FROM webauthn_credentials WHERE user_id = $1`, ana.ID); n != 2 {
		t.Fatalf("passkeys: %d", n)
	}
	if n := p.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'auth.recovery.email' AND actor_id = $1`, ana.ID); n != 1 {
		t.Fatalf("recuperación auditada: %d", n)
	}
	// La sesión nace sin confirmar: los cambios sensibles piden «confirma que eres tú».
	if n := p.cuenta(t, `SELECT count(*) FROM sessions WHERE user_id = $1 AND confirmed_at IS NULL`, ana.ID); n != 1 {
		t.Fatalf("sesión sin confirmar: %d", n)
	}
	// Recuperar cerró la sesión que había (la del alta): solo queda la nueva.
	if n := p.cuenta(t, `SELECT count(*) FROM sessions WHERE user_id = $1`, ana.ID); n != 1 {
		t.Fatalf("sesiones tras recuperar: %d", n)
	}
	// El permiso se gastó.
	if w := p.sendJSON(t, "/recuperar/passkey/inicio", nil); w.Code != 400 {
		t.Fatalf("permiso reutilizado: %d", w.Code)
	}
}

func TestPuertaRecuperarConDosPasos(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	p.signUp(t, "ana@example.com", "ana")
	p.cookie = p.jar[auth.CookieName]
	_, codes := p.activarTOTP(t)
	p.cookie = nil
	clear(p.jar)

	goesTo(t, p.send(t, "/recuperar/correo", url.Values{"email": {"ana@example.com"}}), "/recuperar/codigo")
	goesTo(t, p.send(t, "/recuperar/codigo", url.Values{"codigo": {p.code(t)}}), "/entrar/verificar")
	if w := p.visit(t, "/recuperar/passkey"); w.Header().Get("Location") != "/recuperar" {
		t.Fatalf("el correo no salta el segundo factor: %d %s", w.Code, w.Header().Get("Location"))
	}
	expect(t, p.visit(t, "/entrar/verificar"), 200, "con un código de correo")
	goesTo(t, p.send(t, "/entrar/verificar", url.Values{"codigo": {codes[0]}}), "/recuperar/passkey")
	if p.jar[auth.CookieName] != nil {
		t.Fatal("el segundo factor de la recuperación no abre sesión")
	}
	expect(t, p.visit(t, "/recuperar/passkey"), 200, "@ana")
}

// Una cuenta nueva no recibe correo de actividad hasta que lo enciende.
func TestPuertaCorreoDeActividadApagado(t *testing.T) {
	p := newPuerta(t, "open", true, true)
	p.signUp(t, "ana@example.com", "ana")
	p.cookie = p.jar[auth.CookieName]
	page := expect(t, p.get(t, "/ajustes/avisos"), 200)
	if strings.Contains(page, `name="inmediato" checked`) || strings.Contains(page, `value="dia" checked`) {
		t.Error("el correo de actividad nace apagado")
	}
	ana := mustUser(t, p.env, "ana")
	p.sql(t, `INSERT INTO notification_prefs (user_id, email) VALUES ($1, 'ana@example.com')`, ana.ID)
	if n := p.cuenta(t, `SELECT count(*) FROM notification_prefs WHERE user_id = $1 AND NOT email_immediate AND digest = 'nunca'`, ana.ID); n != 1 {
		t.Fatalf("preferencias por defecto: %d", n)
	}
}
