package web_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web"
)

// sseEnv es un servidor con la capa en vivo conectada (Hub + Bus), con Ana dentro, un proyecto «jig» y un servidor HTTP real
// (los flujos SSE no caben en un ResponseRecorder).
type sseEnv struct {
	*env
	hub  *notify.Hub
	bus  *live.Bus
	ts   *httptest.Server
	proj store.Project
}

func newSSEEnv(t *testing.T) *sseEnv {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeVivo(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	bus := live.NewBus()
	hub := notify.New(q, nil, bus)
	srv.SetVivo(hub, bus, nil)
	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	ctx := context.Background()
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	return &sseEnv{env: e, hub: hub, bus: bus, ts: ts, proj: p}
}

// flujo abre un GET de larga vida y va entregando sus líneas.
type flujo struct {
	resp  *http.Response
	lines chan string
	stop  context.CancelFunc
}

func (e *sseEnv) abre(t *testing.T, path string, hdr map[string]string) *flujo {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.ts.URL+path, nil)
	if e.cookie != nil {
		req.AddCookie(e.cookie)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	f := &flujo{resp: resp, lines: make(chan string, 256), stop: cancel}
	go func() {
		defer close(f.lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			f.lines <- sc.Text()
		}
	}()
	t.Cleanup(func() { cancel(); resp.Body.Close() })
	return f
}

// hasta lee líneas hasta ver una que contenga want y devuelve todo lo leído; falla si pasa el plazo.
func (f *flujo) hasta(t *testing.T, want string, plazo time.Duration) string {
	t.Helper()
	var got strings.Builder
	fin := time.After(plazo)
	for {
		select {
		case l, ok := <-f.lines:
			if !ok {
				t.Fatalf("el flujo se cerró antes de ver %q:\n%s", want, got.String())
			}
			got.WriteString(l + "\n")
			if strings.Contains(l, want) {
				return got.String()
			}
		case <-fin:
			t.Fatalf("no llegó %q en %s:\n%s", want, plazo, got.String())
		}
	}
}

// silencio comprueba que en ese plazo no llegue ninguna línea con contenido (las vacías son el separador de evento).
func (f *flujo) silencio(plazo time.Duration) (string, bool) {
	fin := time.After(plazo)
	for {
		select {
		case l := <-f.lines:
			if l != "" {
				return l, false
			}
		case <-fin:
			return "", true
		}
	}
}

func TestSSEHeadersAndRetry(t *testing.T) {
	e := newSSEEnv(t)
	f := e.abre(t, "/equipo/jig/eventos", nil)
	if f.resp.StatusCode != http.StatusOK {
		t.Fatalf("código %d", f.resp.StatusCode)
	}
	h := f.resp.Header
	if ct := h.Get("Content-Type"); ct != "text/event-stream; charset=utf-8" {
		t.Errorf("Content-Type: %q", ct)
	}
	if cc := h.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control: %q (un proxy no debe guardar el flujo)", cc)
	}
	if h.Get("X-Accel-Buffering") != "no" {
		t.Error("falta X-Accel-Buffering: no (nginx guardaría el flujo en búfer)")
	}
	f.hasta(t, "retry: 3000", time.Second)
}

func TestSSELiveDeliveryIsFastAndCarriesNoDetails(t *testing.T) {
	e := newSSEEnv(t)
	f := e.abre(t, "/equipo/jig/eventos", nil)
	f.hasta(t, "retry: 3000", time.Second)
	ctx := context.Background()
	if _, err := e.hub.Publish(ctx, notify.Event{Project: e.proj, Kind: notify.KindLand, Tx: 7, Actor: "ana", Title: "secreto en el título", Body: "secreto en el cuerpo", Key: "land:7"}); err != nil {
		t.Fatal(err)
	}
	got := f.hasta(t, `"tipo":"land"`, 2*time.Second)
	if !strings.Contains(got, "id: ") || strings.Contains(got, "event: ") {
		t.Errorf("un evento durable lleva id y va sin nombre:\n%s", got)
	}
	if !strings.Contains(got, `"tx":7`) {
		t.Errorf("falta el @N:\n%s", got)
	}
	if strings.Contains(got, "secreto") {
		t.Errorf("el flujo no lleva títulos ni cuerpos:\n%s", got)
	}
}

func TestSSEStateChangeHasNameAndNoID(t *testing.T) {
	e := newSSEEnv(t)
	f := e.abre(t, "/equipo/jig/eventos", nil)
	f.hasta(t, "retry: 3000", time.Second)
	e.bus.Send(live.Signal{Project: e.proj.ID, Kind: "estado", Tx: 9})
	got := f.hasta(t, `"tipo":"estado"`, time.Second)
	if !strings.Contains(got, "event: estado\n") || strings.Contains(got, "id: ") {
		t.Errorf("un cambio de estado sale como event: estado y sin id (no se repite al reconectar):\n%s", got)
	}
}

func TestSSECursorFromHeaderAndQuery(t *testing.T) {
	e := newSSEEnv(t)
	ctx := context.Background()
	var ids []int64
	for i, k := range []string{"a", "b", "c"} {
		if _, err := e.hub.Publish(ctx, notify.Event{Project: e.proj, Kind: notify.KindLand, Tx: uint64(i + 1), Actor: "ana", Title: "t" + k, Key: "land:" + k}); err != nil {
			t.Fatal(err)
		}
		id, err := e.q.MaxEventID(ctx, &e.proj.ID)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for nombre, f := range map[string]*flujo{
		"Last-Event-ID": e.abre(t, "/equipo/jig/eventos", map[string]string{"Last-Event-ID": itoa(ids[0])}),
		"?cursor=":      e.abre(t, "/equipo/jig/eventos?cursor="+itoa(ids[0]), nil),
	} {
		got := f.hasta(t, "id: "+itoa(ids[2]), time.Second)
		if strings.Contains(got, "id: "+itoa(ids[0])+"\n") || !strings.Contains(got, "id: "+itoa(ids[1])+"\n") {
			t.Errorf("%s: debe reenviar solo lo posterior al cursor, en orden:\n%s", nombre, got)
		}
	}
	// Sin cursor no se reenvía la historia: solo lo que ocurra desde ahora.
	f := e.abre(t, "/equipo/jig/eventos", nil)
	got := f.hasta(t, "retry: 3000", time.Second)
	if l, ok := f.silencio(150 * time.Millisecond); !ok {
		t.Errorf("sin cursor no hay historia, pero llegó %q (antes: %s)", l, got)
	}
}

func TestSSEAnonymousOnPrivateProjectGetsNoStream(t *testing.T) {
	e := newSSEEnv(t)
	e.cookie = nil
	req, _ := http.NewRequest(http.MethodGet, e.ts.URL+"/equipo/jig/eventos", nil)
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("un anónimo no debe abrir el flujo de un proyecto privado: %d %q", resp.StatusCode, ct)
	}
}

func TestSSEOtherProjectsDoNotLeak(t *testing.T) {
	e := newSSEEnv(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	otro, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "private"})
	if err != nil {
		t.Skipf("no se pudo crear un segundo proyecto en esta prueba: %v", err)
	}
	f := e.abre(t, "/equipo/jig/eventos", nil)
	f.hasta(t, "retry: 3000", time.Second)
	e.bus.Send(live.Signal{Project: otro.ID, Kind: "estado", Tx: 1})
	if l, ok := f.silencio(150 * time.Millisecond); !ok {
		t.Errorf("el flujo de un proyecto recibió algo de otro: %q", l)
	}
}

func TestInboxSSEJoinsOwnProjectsAndNeedsLogin(t *testing.T) {
	e := newSSEEnv(t)
	f := e.abre(t, "/avisos/eventos", nil)
	if ct := f.resp.Header.Get("Content-Type"); ct != "text/event-stream; charset=utf-8" {
		t.Fatalf("Content-Type: %q", ct)
	}
	f.hasta(t, "retry: 3000", time.Second)
	if _, err := e.hub.Publish(context.Background(), notify.Event{Project: e.proj, Kind: notify.KindApproval, Tx: 4, Actor: "ana", Title: "secreto de la bandeja", Key: "aprobacion:A9"}); err != nil {
		t.Fatal(err)
	}
	got := f.hasta(t, `"tipo":"aprobacion"`, time.Second)
	if !strings.Contains(got, "event: estado\n") || strings.Contains(got, "id: ") || strings.Contains(got, "secreto") {
		t.Errorf("la bandeja recibe solo señales de estado, sin id ni títulos:\n%s", got)
	}

	e.cookie = nil
	w := e.get(t, "/avisos/eventos")
	if w.Code != http.StatusSeeOther {
		t.Errorf("sin sesión se manda a entrar: %d", w.Code)
	}
}

// ajeno crea en otra organización, de la que ana no es miembro, un proyecto público.
func (e *sseEnv) ajeno(t *testing.T, slug string) store.Project {
	t.Helper()
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "otra")
	if err != nil {
		if org, err = e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInboxSSEListensToOwnProjectsNotToPublicOnes(t *testing.T) {
	e := newSSEEnv(t)
	ctx := context.Background()
	ana := mustUser(t, e.env, "ana")
	publico, seguido, silenciado := e.ajeno(t, "publico"), e.ajeno(t, "seguido"), e.ajeno(t, "silenciado")
	for p, level := range map[uuid.UUID]string{seguido.ID: "todo", silenciado.ID: "silencio"} {
		if err := e.q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: ana.ID, ProjectID: p, Level: level}); err != nil {
			t.Fatal(err)
		}
	}
	f := e.abre(t, "/avisos/eventos", nil)
	f.hasta(t, "retry: 3000", time.Second)
	e.bus.Send(live.Signal{Project: publico.ID, Kind: "estado", Tx: 1})
	e.bus.Send(live.Signal{Project: silenciado.ID, Kind: "estado", Tx: 2})
	if l, ok := f.silencio(150 * time.Millisecond); !ok {
		t.Errorf("un proyecto público sin relación o silenciado no refresca la bandeja: %q", l)
	}
	for tx, p := range map[uint64]uuid.UUID{3: seguido.ID, 4: e.proj.ID} {
		e.bus.Send(live.Signal{Project: p, Kind: "estado", Tx: tx})
		f.hasta(t, `"tx":`+itoa(int64(tx)), time.Second)
	}
}

func TestInboxSSESeesMentionFromForeignProject(t *testing.T) {
	e := newSSEEnv(t)
	e.srv.SetInboxBeatForTest(20 * time.Millisecond)
	ctx := context.Background()
	ana := mustUser(t, e.env, "ana")
	publico := e.ajeno(t, "publico")
	f := e.abre(t, "/avisos/eventos", nil)
	f.hasta(t, "retry: 3000", time.Second)
	if err := e.q.InsertNotice(ctx, store.InsertNoticeParams{RecipientUserID: &ana.ID, ProjectID: publico.ID, Kind: "mention", SubjectKind: "issue", SubjectKey: "1", FromName: "beto", Excerpt: "@ana mira"}); err != nil {
		t.Fatal(err)
	}
	f.hasta(t, `"tipo":"aviso"`, 2*time.Second)
}

func TestLivePagesCarrySSEMarkersAndKeepOnlyTheBackupPoll(t *testing.T) {
	e := newSSEEnv(t)
	for _, c := range []struct{ path, poll string }{
		{"/equipo/jig/enjambre", "/equipo/jig/enjambre/vivo"},
		{"/equipo/jig/verificacion", "/equipo/jig/verificacion/vivo"},
		{"/equipo/jig/aprobaciones", "/equipo/jig/aprobaciones/vivo"},
		{"/avisos", "/avisos/vivo"},
	} {
		b := body(e.get(t, c.path))
		want := `data-vivo-sse="/equipo/jig/eventos"`
		if c.path == "/avisos" {
			want = `data-vivo-sse="/avisos/eventos"`
		}
		for _, w := range []string{want, `data-island="vivo-sse"`, `hx-get="` + c.poll, `hx-trigger="every 30s, vivo"`} {
			if !strings.Contains(b, w) {
				t.Errorf("%s: falta %q", c.path, w)
			}
		}
		if strings.Contains(b, "every 4s") || strings.Contains(b, "every 15s") {
			t.Errorf("%s: no debe quedar el sondeo rápido", c.path)
		}
		if c.path != "/avisos" && (!strings.Contains(b, "data-vivo-estado") || !strings.Contains(b, "Reconectando")) {
			t.Errorf("%s: la franja debe llevar el estado «En vivo» / «Reconectando…»", c.path)
		}
	}
	// El fragmento de la franja que se pide por htmx conserva el disparador y el indicador.
	b := body(e.get(t, "/equipo/jig/estado"))
	for _, w := range []string{`id="franja-estado"`, `hx-trigger="every 30s, vivo"`, `data-vivo-sse="/equipo/jig/eventos"`, `data-island="vivo-sse"`, "En vivo"} {
		if !strings.Contains(b, w) {
			t.Errorf("/estado: falta %q", w)
		}
	}
}

func TestInboxSSEHidesApprovalsFromFollower(t *testing.T) {
	e := newSSEEnv(t)
	ana := mustUser(t, e.env, "ana")
	seguido := e.ajeno(t, "seguido")
	if err := e.q.SetSubscription(context.Background(), store.SetSubscriptionParams{UserID: ana.ID, ProjectID: seguido.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	f := e.abre(t, "/avisos/eventos", nil)
	f.hasta(t, "retry: 3000", time.Second)
	e.bus.Send(live.Signal{Project: seguido.ID, Kind: string(notify.KindApproval), Tx: 7})
	if l, ok := f.silencio(150 * time.Millisecond); !ok {
		t.Errorf("quien sigue sin ser miembro no se entera de que hay una aprobación pendiente: %q", l)
	}
	e.bus.Send(live.Signal{Project: seguido.ID, Kind: "estado", Tx: 8})
	if got := f.hasta(t, `"tx":8`, time.Second); strings.Contains(got, "aprobacion") {
		t.Errorf("la aprobación llegó tarde:\n%s", got)
	}
	// Las demás clases de solo miembros tampoco: decisiones y atascos.
	for _, kind := range []notify.Kind{notify.KindDecision, notify.KindStall, notify.KindStallOver} {
		e.bus.Send(live.Signal{Project: seguido.ID, Kind: string(kind), Tx: 9})
		if l, ok := f.silencio(150 * time.Millisecond); !ok {
			t.Errorf("%s llegó a quien solo sigue: %q", kind, l)
		}
	}
}
