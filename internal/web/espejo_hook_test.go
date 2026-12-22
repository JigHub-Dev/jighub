package web_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Webhook entrante del espejo (docs/ESPEJO-ENTRANTE.md).

const hookBody = `{"ref":"refs/heads/main"}`

func githubSign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// hook llama como lo hace un servidor de git: sin cookie, sin Origin.
func (e *env) hook(path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, origin+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

var hookSecretRe = regexp.MustCompile(`data-copiar="([0-9A-Za-z_-]{43})"`)

func TestMirrorHook(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	svc, _ := e.withOnboarding(t)
	var queued []uuid.UUID
	svc.EnqueueMirror = func(_ context.Context, _ pgx.Tx, id uuid.UUID, _ bool) error { queued = append(queued, id); return nil }

	expect(t, e.cpost(t, "/equipo/jig/ajustes/espejo", url.Values{"url": {"http://127.0.0.1:9/x/proyecto.git"}, "rama": {"main"}}), 303)
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := e.q.GetMirrorByProject(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := "/hooks/espejo/" + m.ID.String()

	w := e.get(t, "/equipo/jig/ajustes/espejo")
	page := body(w)
	found := hookSecretRe.FindStringSubmatch(page)
	if w.Code != 200 || found == nil || !strings.Contains(page, origin+path) {
		t.Fatalf("la pantalla debía mostrar la dirección y el secreto al dueño: %d", w.Code)
	}
	secret := found[1]
	if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Error("una pantalla con el secreto no se guarda en caché")
	}
	if st := body(e.get(t, "/equipo/jig/ajustes/espejo/estado")); strings.Contains(st, secret) {
		t.Error("el panel que se sondea no lleva el secreto")
	}
	queued = nil

	send := func(path string, hdr map[string]string, want int) string {
		t.Helper()
		w := e.hook(path, hookBody, hdr)
		if w.Code != want {
			t.Fatalf("%s %v: %d, quiero %d", path, hdr, w.Code, want)
		}
		return body(w)
	}
	signed := map[string]string{"X-Hub-Signature-256": githubSign(secret, hookBody)}
	send(path, signed, 202)
	send(path, map[string]string{"X-Gitlab-Token": secret}, 202)
	// Un origen ajeno da igual: no hay cookie que proteger.
	send(path, map[string]string{"X-Gitlab-Token": secret, "Origin": "https://gitlab.example"}, 202)
	// Los avisos seguidos se aceptan, pero solo el primero del minuto encola: los demás los recoge el reloj.
	if len(queued) != 1 || queued[0] != m.ID {
		t.Fatalf("encoladas: %v", queued)
	}
	queued = nil

	// Firma mala, token malo, sin cabeceras, id que no existe e id que no es un id responden lo mismo.
	bad := send(path, map[string]string{"X-Hub-Signature-256": githubSign("otro", hookBody)}, 401)
	for name, got := range map[string]string{
		"sin prefijo":   send(path, map[string]string{"X-Hub-Signature-256": strings.TrimPrefix(githubSign(secret, hookBody), "sha256=")}, 401),
		"token malo":    send(path, map[string]string{"X-Gitlab-Token": secret + "x"}, 401),
		"sin cabeceras": send(path, nil, 401),
		"id ajeno":      send("/hooks/espejo/"+uuid.NewString(), signed, 401),
		"no es un id":   send("/hooks/espejo/nada", signed, 401),
	} {
		if got != bad {
			t.Errorf("%s: la respuesta delata la diferencia: %q != %q", name, got, bad)
		}
	}
	if big := e.hook(path, strings.Repeat("x", 6<<20), signed); big.Code != 413 {
		t.Errorf("cuerpo enorme: %d", big.Code)
	}
	if w := e.hook("/hooks/otra-cosa", hookBody, nil); w.Code != 403 {
		t.Errorf("solo el webhook del espejo queda fuera de la comprobación de origen: %d", w.Code)
	}
	if len(queued) != 0 {
		t.Fatalf("un aviso rechazado no encola: %v", queued)
	}

	// Pausado: se acepta la firma, no se encola.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/espejo/pausar", url.Values{}), 303)
	send(path, signed, 202)
	send(path, map[string]string{"X-Gitlab-Token": "malo"}, 401)
	if len(queued) != 0 {
		t.Fatalf("un espejo pausado no encola: %v", queued)
	}
	expect(t, e.cpost(t, "/equipo/jig/ajustes/espejo/reanudar", url.Values{}), 303)

	// Regenerar invalida el anterior.
	expect(t, e.cpost(t, "/equipo/jig/ajustes/espejo/secreto", url.Values{}), 303)
	send(path, signed, 401)
	again := hookSecretRe.FindStringSubmatch(body(e.get(t, "/equipo/jig/ajustes/espejo")))
	if again == nil || again[1] == secret {
		t.Fatal("el secreto no cambió")
	}
	send(path, map[string]string{"X-Gitlab-Token": again[1]}, 202)

	// Un mantenedor ajusta el espejo pero no ve ni cambia el secreto.
	bea := e.addUser(t, "bea", "", false)
	if err := e.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &bea.ID, Role: "maintainer", CreatedBy: &bea.ID}); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "bea")
	if b := body(e.get(t, "/equipo/jig/ajustes/espejo")); strings.Contains(b, again[1]) || strings.Contains(b, path) || !strings.Contains(b, "Traer ahora") {
		t.Error("un mantenedor no debía ver el webhook")
	}
	e.cpost(t, "/equipo/jig/ajustes/espejo/secreto", url.Values{})
	send(path, map[string]string{"X-Gitlab-Token": again[1]}, 202)
}

// En la nube, el aviso llega sin sesión ni organización en la dirección: la RLS la fija el propio espejo.
func TestMirrorHookConRLS(t *testing.T) {
	ctx := context.Background()
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	cfg := config.Config{Mode: config.ModeCloud, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", DataDir: t.TempDir()}
	srv, err := web.New(rls.Maintenance(ctx, "prueba: arranque"), cfg, app, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	q := store.New(admin)
	e := &env{srv: srv, h: srv.Handler(), q: q, pl: admin}
	svc, err := onboarding.New(app, &memJigd{}, authz.New(store.New(app)), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir(), AllowHTTP: true, AllowPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	var queued []uuid.UUID
	svc.EnqueueMirror = func(_ context.Context, _ pgx.Tx, id uuid.UUID, _ bool) error { queued = append(queued, id); return nil }
	srv.SetOnboarding(svc)

	org := mustOrg(t, e)
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	ana := e.addUser(t, "ana", "", false)
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	octx, owner := rls.WithOrg(ctx, org.ID), accounts.Caller{Actor: authz.ActorOf(ana)}
	m, err := svc.EnableMirror(octx, owner, onboarding.MirrorRequest{Project: p, URL: "http://127.0.0.1:9/x/proyecto.git", Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := svc.MirrorHookSecret(octx, owner, p)
	if err != nil || secret == "" {
		t.Fatalf("sin secreto: %v", err)
	}
	queued = nil
	if w := e.hook("/hooks/espejo/"+m.ID.String(), hookBody, map[string]string{"X-Hub-Signature-256": githubSign(secret, hookBody)}); w.Code != 202 || len(queued) != 1 {
		t.Fatalf("aviso con RLS: %d, encoladas %v", w.Code, queued)
	}
}

// cuentagotas es un cuerpo que avisa cuando el servidor empieza a leerlo y no acaba hasta que se suelta.
type cuentagotas struct {
	once    sync.Once
	leyendo chan struct{}
	soltar  <-chan struct{}
}

func (c *cuentagotas) Read([]byte) (int, error) {
	c.once.Do(func() { close(c.leyendo) })
	<-c.soltar
	return 0, io.EOF
}

// intocado es un cuerpo que anota si alguien llegó a leerlo.
type intocado struct{ leido bool }

func (i *intocado) Read([]byte) (int, error) {
	i.leido = true
	return 0, io.EOF
}

// Ataque: quien conoce el id de un espejo manda firmas inventadas a cuentagotas. No gasta los sitios de quien avisa desde otra
// dirección, ni consigue que se lean más cuerpos a la vez que el tope.
func TestMirrorHookCuentagotasNoTapaLosAvisos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	svc, _ := e.withOnboarding(t)
	svc.EnqueueMirror = func(context.Context, pgx.Tx, uuid.UUID, bool) error { return nil }
	expect(t, e.cpost(t, "/equipo/jig/ajustes/espejo", url.Values{"url": {"http://127.0.0.1:9/x/proyecto.git"}, "rama": {"main"}}), 303)
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := e.q.GetMirrorByProject(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := hookSecretRe.FindStringSubmatch(body(e.get(t, "/equipo/jig/ajustes/espejo")))
	if found == nil {
		t.Fatal("sin secreto")
	}
	secret, path := found[1], "/hooks/espejo/"+m.ID.String()

	send := func(addr string, b io.Reader, hdr map[string]string) int {
		r := httptest.NewRequest(http.MethodPost, origin+path, b)
		r.RemoteAddr = addr
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	fake := map[string]string{"X-Hub-Signature-256": "sha256=" + strings.Repeat("0", 64)}
	signed := map[string]string{"X-Hub-Signature-256": githubSign(secret, hookBody)}
	const github = "192.0.2.10:4000"

	soltar := make(chan struct{})
	var wg sync.WaitGroup
	soltarTodo := sync.OnceFunc(func() { close(soltar); wg.Wait() })
	defer soltarTodo()
	gotea := func(addr string) {
		t.Helper()
		c := &cuentagotas{leyendo: make(chan struct{}), soltar: soltar}
		done := make(chan int, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			done <- send(addr, c, fake)
		}()
		select {
		case <-c.leyendo:
		case code := <-done:
			t.Fatalf("%s: contestó %d sin leer", addr, code)
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: no llegó a leerse", addr)
		}
	}
	rechazado := func(addr string) {
		t.Helper()
		b := &intocado{}
		if code := send(addr, b, fake); code != 503 || b.leido {
			t.Fatalf("%s: %d, leído %v", addr, code, b.leido)
		}
	}

	gotea("203.0.113.1:4000")
	if code := send(github, strings.NewReader(hookBody), signed); code != 202 {
		t.Fatalf("el aviso legítimo, con el cuentagotas en marcha: %d", code)
	}
	rechazado("203.0.113.1:4001") // la misma dirección no hace leer otro
	gotea("[2001:db8::1]:4000")
	rechazado("[2001:db8::2]:4000") // un /64 cuenta como una dirección

	// Con muchas direcciones se llena el tope global, y ahí se queda: no se lee ni uno más.
	for i := 2; i <= 7; i++ {
		gotea(fmt.Sprintf("203.0.113.%d:4000", i))
	}
	rechazado("203.0.113.8:4000")

	// El de GitLab se autentica con la cabecera: entra igual, y su cuerpo no se lee.
	gitlab := &intocado{}
	if code := send(github, gitlab, map[string]string{"X-Gitlab-Token": secret}); code != 202 || gitlab.leido {
		t.Fatalf("GitLab con el tope lleno: %d, leído %v", code, gitlab.leido)
	}
	if code := send("203.0.113.9:4000", &intocado{}, map[string]string{"X-Gitlab-Token": secret + "x"}); code != 401 {
		t.Fatalf("token malo: %d", code)
	}

	soltarTodo()
	if code := send(github, strings.NewReader(hookBody), signed); code != 202 {
		t.Fatalf("suelto el cuentagotas: %d", code)
	}
}
