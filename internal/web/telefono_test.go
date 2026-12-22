package web_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/notify"
	"jighub/internal/push"
	"jighub/internal/store"
)

// fakePush guarda lo que se habría enviado; nada sale a la red.
type fakePush struct {
	sent   []string
	err    error
	onSend func()
}

func (f *fakePush) Send(_ context.Context, _ push.Subscription, payload []byte) error {
	f.sent = append(f.sent, string(payload))
	if f.onSend != nil {
		f.onSend()
	}
	return f.err
}

func phoneEnv(t *testing.T) (*env, *fakePush) {
	t.Helper()
	e := newEnv(t, func(c *config.Config) { c.Push = true })
	f := &fakePush{}
	e.srv.Push().Sender, e.srv.Push().Margin = f, 0
	e.login(t)
	return e, f
}

// phoneBody es lo que manda el navegador; las claves son de verdad y siempre las mismas para el mismo nombre.
func phoneBody(t *testing.T, keys map[string][2]string, name string, reattach bool) (endpoint, body string) {
	t.Helper()
	k, ok := keys[name]
	if !ok {
		priv, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		secret := make([]byte, 16)
		_, _ = rand.Read(secret)
		k = [2]string{base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(secret)}
		keys[name] = k
	}
	endpoint = "https://fcm.googleapis.com/fcm/send/" + name
	m := map[string]any{"endpoint": endpoint, "p256dh": k[0], "auth": k[1], "tz": "UTC", "nombre": name}
	if reattach {
		m["reatar"] = true
	}
	b, _ := json.Marshal(m)
	return endpoint, string(b)
}

func (e *env) register(t *testing.T, body string, code int) {
	t.Helper()
	if w := e.post(t, "/push/dispositivo", nil, map[string]string{"json": body}); w.Code != code {
		t.Fatalf("alta: %d (se esperaba %d)", w.Code, code)
	}
}

func (e *env) devices(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM push_devices`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) flush(t *testing.T) int {
	t.Helper()
	if _, err := e.pl.Exec(context.Background(), `UPDATE push_devices SET next_at = now()`); err != nil {
		t.Fatal(err)
	}
	n, err := e.srv.Push().Flush(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func phoneProject(t *testing.T, e *env) store.Project {
	t.Helper()
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "tel", Name: "Tel", JigdProject: "tel", Visibility: authz.VisPublic})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func phoneNotice(t *testing.T, e *env, user, project uuid.UUID, title string) {
	t.Helper()
	if _, err := e.q.InsertNotification(context.Background(), store.InsertNotificationParams{UserID: user, ProjectID: &project,
		Kind: "incidente", Urgency: string(notify.Immediate), Subject: title, Title: title, Body: "cuerpo " + title,
		Href: "/equipo/tel", Detail: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
}

func TestTelefonoApagado(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	_, body := phoneBody(t, map[string][2]string{}, "a", false)
	e.register(t, body, http.StatusNotFound)
	if w := e.get(t, "/push/clave"); w.Code != http.StatusNotFound {
		t.Errorf("/push/clave: %d", w.Code)
	}
	expect(t, e.get(t, "/ajustes/telefono"), 200, "apagados en esta instalación")
	// La aplicación instalable se sirve igual, sin sesión.
	e.cookie = nil
	for _, p := range []string{"/sw.js", "/manifest.webmanifest", "/pwa/icono-192.png", "/pwa/apple-touch-icon.png", "/pwa/favicon.svg", "/favicon.ico"} {
		if w := e.get(t, p); w.Code != http.StatusOK || p == "/sw.js" && w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %q", p, w.Code, w.Header().Get("Cache-Control"))
		}
	}
}

func TestTelefonoCadaQuienLosSuyos(t *testing.T) {
	e, f := phoneEnv(t)
	keys := map[string][2]string{}
	endpoint, body := phoneBody(t, keys, "de-ana", false)
	e.register(t, body, http.StatusNoContent)
	expect(t, e.get(t, "/ajustes/telefono"), 200, "de-ana", `data-telefono-huella="`+push.Fingerprint(endpoint)+`"`, "data-clave=")
	var id uuid.UUID
	if err := e.pl.QueryRow(context.Background(), `SELECT id FROM push_devices`).Scan(&id); err != nil {
		t.Fatal(err)
	}

	beto, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID)
	if b := expect(t, e.get(t, "/ajustes/telefono"), 200); strings.Contains(b, "de-ana") {
		t.Error("beto ve el dispositivo de ana")
	}
	for _, path := range []string{"", "/quitar", "/probar"} {
		e.cpost(t, "/ajustes/telefono/"+id.String()+path, url.Values{"texto": {"1"}})
	}
	var shows, broken bool
	if err := e.pl.QueryRow(context.Background(), `SELECT show_text, broken FROM push_devices WHERE id = $1`, id).Scan(&shows, &broken); err != nil {
		t.Fatalf("beto quitó el de ana: %v", err)
	}
	if shows || !broken || len(f.sent) != 0 {
		t.Errorf("beto tocó el de ana: texto=%v rotos=%v envíos=%d", shows, broken, len(f.sent))
	}
	// Tampoco sabiendo la dirección se lo lleva sin las claves del navegador.
	_, stolen := phoneBody(t, map[string][2]string{}, "de-ana", false)
	e.register(t, stolen, http.StatusBadRequest)
}

// replacing añade al alta automática la dirección que sustituye.
func replacing(body, previous string) string {
	return strings.Replace(body, "{", `{"anterior":"`+previous+`",`, 1)
}

func TestTelefonoSinSesionNoRecibeYConservaLoElegido(t *testing.T) {
	e, f := phoneEnv(t)
	keys := map[string][2]string{}
	_, body := phoneBody(t, keys, "a", false)
	_, again := phoneBody(t, keys, "a", true)
	e.register(t, body, http.StatusNoContent)
	ana := mustUser(t, e, "ana")
	p := phoneProject(t, e)
	if _, err := e.pl.Exec(context.Background(), `UPDATE push_devices SET show_text = true`); err != nil {
		t.Fatal(err)
	}
	e.cpost(t, "/salir", url.Values{})
	if n := e.devices(t); n != 1 {
		t.Fatalf("tras salir quedan %d dispositivos", n)
	}
	phoneNotice(t, e, ana.ID, p.ID, "algo")
	if e.flush(t) != 0 || len(f.sent) != 0 {
		t.Fatalf("envió sin sesión: %v", f.sent)
	}
	e.sessionFor(t, ana.ID)
	expect(t, e.get(t, "/ajustes/telefono"), 200, "Sin sesión: no recibe")
	e.register(t, again, http.StatusNoContent)
	var shows bool
	if err := e.pl.QueryRow(context.Background(), `SELECT show_text FROM push_devices`).Scan(&shows); err != nil || !shows {
		t.Fatalf("perdió las preferencias: %v %v", shows, err)
	}
	if e.flush(t) != 1 {
		t.Fatal("con sesión otra vez no envió")
	}
}

func TestTelefonoLoAutomaticoNoCrea(t *testing.T) {
	e, _ := phoneEnv(t)
	ctx := context.Background()
	keys := map[string][2]string{}
	old, body := phoneBody(t, keys, "a", false)
	_, again := phoneBody(t, keys, "a", true)
	e.register(t, again, http.StatusGone) // nunca se activó
	e.register(t, body, http.StatusNoContent)

	// El navegador cambia de dirección: sigue siendo el mismo dispositivo, con lo elegido.
	if _, err := e.pl.Exec(ctx, `UPDATE push_devices SET show_text = true`); err != nil {
		t.Fatal(err)
	}
	moved, change := phoneBody(t, keys, "b", true)
	e.register(t, change, http.StatusGone) // sin decir a cuál sustituye
	e.register(t, replacing(change, old), http.StatusNoContent)
	var endpoint string
	var shows bool
	var id uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT id, endpoint, show_text FROM push_devices`).Scan(&id, &endpoint, &shows); err != nil {
		t.Fatal(err)
	}
	if endpoint != moved || !shows || e.devices(t) != 1 {
		t.Fatalf("al cambiar de dirección: %s texto=%v", endpoint, shows)
	}

	// Ana activa y sale, entra Beto en ese navegador y la dirección cambia: no queda en la cuenta de Beto.
	ana := mustUser(t, e, "ana")
	e.cpost(t, "/salir", url.Values{})
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID)
	_, third := phoneBody(t, keys, "c", true)
	e.register(t, replacing(third, moved), http.StatusGone)
	var owner uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT user_id FROM push_devices`).Scan(&owner); err != nil || owner != ana.ID || e.devices(t) != 1 {
		t.Fatalf("el dispositivo es de %s (%v)", owner, err)
	}

	// Lo quitado no vuelve solo.
	e.sessionFor(t, ana.ID)
	e.cpost(t, "/ajustes/telefono/"+id.String()+"/quitar", url.Values{})
	_, current := phoneBody(t, keys, "b", true)
	e.register(t, current, http.StatusGone)
	e.register(t, replacing(third, moved), http.StatusGone)
	if n := e.devices(t); n != 0 {
		t.Fatalf("quedan %d", n)
	}
}

func TestTelefonoSeReleeAntesDeEnviar(t *testing.T) {
	e, f := phoneEnv(t)
	keys := map[string][2]string{}
	for _, name := range []string{"a", "b"} {
		_, body := phoneBody(t, keys, name, false)
		e.register(t, body, http.StatusNoContent)
	}
	phoneNotice(t, e, mustUser(t, e, "ana").ID, phoneProject(t, e).ID, "algo")
	// Mientras sale el primero, se cierra la sesión: al segundo ya no se le envía.
	f.onSend = func() {
		if _, err := e.pl.Exec(context.Background(), `UPDATE push_devices SET session_token_hash = NULL`); err != nil {
			t.Error(err)
		}
	}
	if n := e.flush(t); n != 1 || len(f.sent) != 1 {
		t.Fatalf("salieron %d (%d)", n, len(f.sent))
	}
}

func TestTelefonoDireccionesYTope(t *testing.T) {
	e, _ := phoneEnv(t)
	keys := map[string][2]string{}
	_, body := phoneBody(t, keys, "a", false)
	e.register(t, strings.Replace(body, "fcm.googleapis.com", "127.0.0.1", 1), http.StatusBadRequest)
	e.register(t, strings.Replace(body, "https:", "http:", 1), http.StatusBadRequest)
	for _, name := range strings.Fields("a b c d e f g h i j") {
		_, body := phoneBody(t, keys, name, false)
		e.register(t, body, http.StatusNoContent)
	}
	e.register(t, body, http.StatusNoContent) // repetirlo no cuenta dos veces
	_, eleventh := phoneBody(t, keys, "k", false)
	e.register(t, eleventh, http.StatusConflict)
	if n := e.devices(t); n != 10 {
		t.Fatalf("%d dispositivos", n)
	}
	// Con uno sin sesión, el botón lo desaloja.
	if _, err := e.pl.Exec(context.Background(), `UPDATE push_devices SET session_token_hash = NULL WHERE name = 'c'`); err != nil {
		t.Fatal(err)
	}
	e.register(t, eleventh, http.StatusNoContent)
	var gone int
	if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM push_devices WHERE name = 'c'`).Scan(&gone); err != nil || gone != 0 || e.devices(t) != 10 {
		t.Fatalf("no desalojó el de sin sesión: %d %v", gone, err)
	}
}

func TestTelefonoTextoSilencioYVisibilidad(t *testing.T) {
	e, f := phoneEnv(t)
	ctx := context.Background()
	p := phoneProject(t, e)
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, beto.ID) // no es miembro de la organización: solo lee lo público
	_, body := phoneBody(t, map[string][2]string{}, "de-beto", false)
	e.register(t, body, http.StatusNoContent)
	var id uuid.UUID
	if err := e.pl.QueryRow(ctx, `SELECT id FROM push_devices`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	prefs := func(extra url.Values) {
		t.Helper()
		v := url.Values{"rotos": {"1"}, "revision": {"1"}, "menciones": {"1"}}
		for k, x := range extra {
			v[k] = x
		}
		e.cpost(t, "/ajustes/telefono/"+id.String(), v)
	}

	phoneNotice(t, e, beto.ID, p.ID, "SECRETO uno")
	if e.flush(t) != 1 || strings.Contains(f.sent[0], "SECRETO") || strings.Contains(f.sent[0], "equipo/tel ·") || !strings.Contains(f.sent[0], "Algo se rompió") {
		t.Fatalf("sin texto: %v", f.sent)
	}
	if e.flush(t) != 0 {
		t.Fatal("lo ya avisado se repite")
	}

	now := time.Now().UTC()
	prefs(url.Values{"desde": {now.Add(-time.Hour).Format("15:04")}, "hasta": {now.Add(time.Hour).Format("15:04")}, "texto": {"1"}})
	phoneNotice(t, e, beto.ID, p.ID, "SECRETO dos")
	if e.flush(t) != 0 {
		t.Fatal("salió en horas de silencio")
	}
	prefs(url.Values{"texto": {"1"}})
	if e.flush(t) != 1 || !strings.Contains(f.sent[1], "equipo/tel · SECRETO dos") {
		t.Fatalf("al terminar el silencio, con texto: %v", f.sent)
	}

	phoneNotice(t, e, beto.ID, p.ID, "SECRETO tres")
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: authz.VisPrivate}); err != nil {
		t.Fatal(err)
	}
	if e.flush(t) != 0 || len(f.sent) != 2 {
		t.Fatalf("avisó de un proyecto que ya no lee: %v", f.sent)
	}

	// La mención que pasó el cupo de correo tampoco sale al teléfono.
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: authz.VisPublic}); err != nil {
		t.Fatal(err)
	}
	e.flush(t)
	sent := len(f.sent)
	mention := func(capped bool) {
		t.Helper()
		if err := e.q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &beto.ID, ProjectID: p.ID, Kind: "mention",
			SubjectKind: "issue", SubjectKey: "1", FromName: "x", Excerpt: "hola", Quiet: capped, Stranger: true}); err != nil {
			t.Fatal(err)
		}
	}
	mention(true)
	if e.flush(t) != 0 || len(f.sent) != sent {
		t.Fatalf("salió una mención por encima del cupo: %v", f.sent)
	}
	mention(false)
	if e.flush(t) != 1 || !strings.Contains(f.sent[len(f.sent)-1], "equipo/tel · x te mencionó") {
		t.Fatalf("la mención dentro del cupo no salió con su proyecto: %v", f.sent)
	}

	// Un 410 quita el dispositivo.
	f.err = push.ErrGone
	e.cpost(t, "/ajustes/telefono/"+id.String()+"/probar", url.Values{})
	if n := e.devices(t); n != 0 {
		t.Fatalf("quedan %d tras un 410", n)
	}
}
