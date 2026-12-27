package webhooks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

type recv struct {
	mu   sync.Mutex
	hits []hit
	code int
	srv  *httptest.Server
}

// compacto quita los espacios con los que jsonb devuelve el cuerpo, para buscar `"clave":valor` en él (también cuando
// se comprueba que algo no está).
func compacto(b []byte) string {
	var out bytes.Buffer
	if json.Compact(&out, b) != nil {
		return string(b)
	}
	return out.String()
}

type hit struct {
	h    http.Header
	body []byte
}

func newRecv(code int) *recv {
	r := &recv{code: code}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.hits = append(r.hits, hit{h: req.Header.Clone(), body: b})
		c := r.code
		r.mu.Unlock()
		w.WriteHeader(c)
		_, _ = w.Write([]byte("respuesta"))
	}))
	return r
}

func (r *recv) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.hits) }

type env struct {
	pool *pgxpool.Pool
	s    *webhooks.Service
	q    *store.Queries
	org  store.Organization
	p    store.Project
	ctx  context.Context
}

func setup(t *testing.T) env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "abierto", Name: "Abierto", JigdProject: "abierto", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	s := webhooks.New(q, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true})
	s.Inline = true
	return env{pool: pool, s: s, q: q, org: org, p: p, ctx: ctx}
}

func TestSignAndVerify(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{"a":1}`)
	h := webhooks.Sign("whsec_x", now, body)
	if err := webhooks.Verify("whsec_x", h, body, now.Add(time.Minute), 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	if webhooks.Verify("whsec_x", h, []byte(`{"a":2}`), now, 5*time.Minute) == nil {
		t.Fatal("un cuerpo distinto debía fallar")
	}
	if webhooks.Verify("otro", h, body, now, 5*time.Minute) == nil {
		t.Fatal("otro secreto debía fallar")
	}
	if webhooks.Verify("whsec_x", h, body, now.Add(time.Hour), 5*time.Minute) == nil {
		t.Fatal("una firma vieja debía fallar")
	}
}

// Vector fijo: el mismo valor está en sdk/go/jighub/webhooks/webhooks_test.go (TestSignVector). Si uno cambia sin el otro, el
// servidor y el SDK dejaron de firmar igual. Calculado con
// hmac.new(b"whsec_vector_fijo", b'1700000000.{"event":"ping","id":"evt_1"}', hashlib.sha256).hexdigest().
func TestSignVector(t *testing.T) {
	const want = "t=1700000000,v1=8d06a3b30e564e7fc9b836cf79708e8b4860818ebe87314fa2c013380d9b4c5b"
	got := webhooks.Sign("whsec_vector_fijo", time.Unix(1700000000, 0), []byte(`{"event":"ping","id":"evt_1"}`))
	if got != want {
		t.Fatalf("Sign = %q, se esperaba %q", got, want)
	}
}

func TestBackoffAndMatches(t *testing.T) {
	want := []time.Duration{30 * time.Second, 2 * time.Minute, 8 * time.Minute, 32 * time.Minute}
	for i, w := range want {
		if got := webhooks.Backoff(i + 1); got != w {
			t.Fatalf("Backoff(%d) = %v, quiero %v", i+1, got, w)
		}
	}
	if webhooks.Backoff(30) != 6*time.Hour {
		t.Fatal("el tope es 6 h")
	}
	if !webhooks.Matches([]string{"*"}, "revert") || webhooks.Matches([]string{"land.created"}, "revert") || !webhooks.Matches([]string{"revert", "x"}, "revert") {
		t.Fatal("Matches")
	}
}

func TestValidation(t *testing.T) {
	e := setup(t)
	strict := webhooks.New(e.q, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com"})
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	for _, bad := range []string{"http://ejemplo.com/x", "https://localhost/x", "https://127.0.0.1/x", "https://10.0.0.5/x", "https://169.254.169.254/x", "https://u:p@ejemplo.com/x", "ftp://ejemplo.com", ""} {
		if _, _, err := strict.Create(e.ctx, sc, nil, webhooks.Input{Name: "x", URL: bad, Events: []string{"*"}}); err == nil {
			t.Errorf("%q debía rechazarse", bad)
		}
	}
	if _, _, err := strict.Create(e.ctx, sc, nil, webhooks.Input{Name: "x", URL: "https://ejemplo.com/x", Events: []string{"*"}}); err != nil {
		t.Fatalf("una https pública sirve: %v", err)
	}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "x", URL: "https://ejemplo.com/x", Events: []string{"no.existe"}}); err == nil {
		t.Fatal("un evento desconocido debía rechazarse")
	}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "x", URL: "https://ejemplo.com/x", Format: "xml", Events: []string{"*"}}); err != webhooks.ErrFormat {
		t.Fatalf("formato: %v", err)
	}
}

func TestEmitDeliversSigned(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, sec, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "ci", URL: r.srv.URL, Events: []string{webhooks.LandCreated}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sec, "whsec_") || h.SecretHint != sec[len(sec)-4:] {
		t.Fatalf("secreto: %q %q", sec, h.SecretHint)
	}
	// Uno de otro proyecto de la misma organización, a nivel de organización.
	oh, osec, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID}, nil, webhooks.Input{Name: "org", URL: r.srv.URL, Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Actor: "ana", Data: map[string]any{"tx": 12, "motive": "arregla"}})
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.Revert, Data: map[string]any{"tx": 12}}) // solo lo recibe el de la organización
	if r.count() != 3 {
		t.Fatalf("entregas: %d, quiero 3", r.count())
	}
	for _, ht := range r.hits {
		var ev webhooks.Envelope
		if err := json.Unmarshal(ht.body, &ev); err != nil {
			t.Fatal(err)
		}
		if ht.h.Get("Jighub-Event") != ev.Type || ev.Org != "acme" || ev.Project == nil || ev.Project.URL != "https://hub.example.com/acme/abierto" {
			t.Fatalf("envoltorio: %+v %v", ev, ht.h)
		}
		secret := sec
		if ev.Type == webhooks.Revert {
			secret = osec
		}
		sig := ht.h.Get("Jighub-Signature")
		if webhooks.Verify(secret, sig, ht.body, time.Now(), time.Minute) != nil && webhooks.Verify(osec, sig, ht.body, time.Now(), time.Minute) != nil {
			t.Fatalf("firma inválida: %s", sig)
		}
	}
	list, next, err := e.s.Deliveries(e.ctx, h.ID, webhooks.Cursor{}, 10)
	if err != nil || next != nil || len(list) != 1 || list[0].State != "delivered" || list[0].StatusCode != 200 || list[0].ResponseExcerpt != "respuesta" {
		t.Fatalf("historial: %+v %v %v", list, next, err)
	}
	_ = oh
}

func TestEmitFiltersByLabel(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "bugs", URL: r.srv.URL, Events: []string{"*"}, Labels: []string{" Bug ", "bug", "seguridad"}})
	if err != nil || len(h.Labels) != 2 || h.Labels[0] != "Bug" || h.Labels[1] != "seguridad" {
		t.Fatalf("crear con etiquetas: %+v %v", h, err)
	}
	if got, err := e.s.Get(e.ctx, h.ID); err != nil || len(got.Labels) != 2 {
		t.Fatalf("las etiquetas se guardan: %+v %v", got, err)
	}
	ev := func(typ string, labels []string, unknown bool) {
		e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: typ, Data: map[string]any{"number": 1}, Labels: labels, LabelsUnknown: unknown})
	}
	ev(webhooks.IssueOpened, []string{"BUG"}, false)       // coincide sin distinguir mayúsculas: llega
	ev(webhooks.IssueOpened, []string{"docs"}, false)      // otra etiqueta: no llega
	ev(webhooks.IssueOpened, nil, false)                   // sin etiquetas: no llega
	ev(webhooks.IssueClosed, nil, true)                    // no se pudieron leer: llega igual
	ev(webhooks.VerifyRed, nil, false)                     // sin sujeto etiquetable: el filtro no aplica, llega
	ev(webhooks.LandCreated, []string{"seguridad"}, false) // llega
	ev(webhooks.LandCreated, []string{"otra"}, false)      // no llega
	if n := r.count(); n != 4 {
		t.Fatalf("entregas: %d, quiero 4", n)
	}
	// Quitar el filtro (lista vacía) vuelve a recibir todo.
	if h, err = e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "bugs", URL: r.srv.URL, Events: []string{"*"}, Labels: []string{}}); err != nil || len(h.Labels) != 0 {
		t.Fatalf("quitar el filtro: %+v %v", h, err)
	}
	ev(webhooks.IssueOpened, []string{"docs"}, false)
	if n := r.count(); n != 5 {
		t.Fatalf("sin filtro llega todo: %d, quiero 5", n)
	}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "x", URL: r.srv.URL, Events: []string{"*"}, Labels: []string{"a,b"}}); err != webhooks.ErrLabels {
		t.Fatalf("etiqueta con coma: %v", err)
	}
}

func TestEmitFiltraPorRuta(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "motor", URL: r.srv.URL, Events: []string{"*"}, Paths: []string{"motor/"}})
	if err != nil || len(h.Paths) != 1 || h.Paths[0] != "motor/**" {
		t.Fatalf("crear con rutas: %+v %v", h, err)
	}
	if got, err := e.s.Get(e.ctx, h.ID); err != nil || len(got.Paths) != 1 {
		t.Fatalf("las rutas se guardan: %+v %v", got, err)
	}
	ev := func(typ string, paths []string) {
		e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: typ, Data: map[string]any{"tx": 1}, Paths: paths})
	}
	ev(webhooks.LandCreated, []string{"web/a.go", "motor/b.rs"}) // toca lo suyo: llega
	ev(webhooks.LandCreated, []string{"web/a.go"})               // no lo toca: no llega
	ev(webhooks.LandCreated, nil)                                // no se sabe qué tocó: llega
	ev(webhooks.IssueOpened, nil)                                // no es un cambio: llega
	if n := r.count(); n != 3 {
		t.Fatalf("entregas: %d, quiero 3", n)
	}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "x", URL: r.srv.URL, Events: []string{"*"}, Paths: []string{"/a"}}); err != webhooks.ErrPaths {
		t.Fatalf("ruta con barra inicial: %v", err)
	}
}

func TestRetriesPauseAndRedeliver(t *testing.T) {
	e := setup(t)
	r := newRecv(500)
	defer r.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "roto", URL: r.srv.URL, Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	// Una entrega agota sus intentos: cada Deliver es un intento, igual que el trabajo de River.
	e.s.Inline = false
	for i := 0; i < webhooks.MaxFailures; i++ {
		d, err := e.q.InsertDelivery(e.ctx, store.InsertDeliveryParams{WebhookID: h.ID, EventID: mustUUID(), EventType: "land.created", Payload: []byte(`{"id":"x","type":"land.created","data":{}}`)})
		if err != nil {
			t.Fatal(err)
		}
		for a := 1; a <= webhooks.MaxAttempts; a++ {
			res, err := e.s.Deliver(e.ctx, d.ID, a, webhooks.MaxAttempts)
			if err != nil {
				t.Fatal(err)
			}
			if a < webhooks.MaxAttempts && !res.Retry {
				t.Fatalf("intento %d debía reintentar", a)
			}
			if a == webhooks.MaxAttempts && res.Retry {
				t.Fatal("el último intento no reintenta")
			}
		}
		got, _ := e.s.GetDelivery(e.ctx, d.ID)
		if got.State != "failed" || got.Attempts != webhooks.MaxAttempts || len(got.Log) != webhooks.MaxAttempts {
			t.Fatalf("entrega: %+v", got)
		}
	}
	cur, _ := e.s.Get(e.ctx, h.ID)
	if !cur.Paused() || cur.Failures < webhooks.MaxFailures || cur.PausedReason == "" {
		t.Fatalf("debía pausarse: %+v", cur)
	}
	// Pausado: un evento nuevo ya no crea entregas.
	before := r.count()
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.VerifyRed, Data: map[string]any{}})
	if r.count() != before {
		t.Fatal("un webhook pausado no recibe")
	}
	// Se arregla el destino, se reanuda y se reenvía la última entrega.
	r.mu.Lock()
	r.code = 200
	r.mu.Unlock()
	if cur, err = e.s.SetActive(e.ctx, h.ID, true); err != nil || cur.Paused() || cur.Failures != 0 {
		t.Fatalf("reanudar: %+v %v", cur, err)
	}
	list, _, _ := e.s.Deliveries(e.ctx, h.ID, webhooks.Cursor{}, 1)
	e.s.Inline = true
	nd, err := e.s.Redeliver(e.ctx, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := e.s.GetDelivery(e.ctx, nd.ID)
	if got.State != "delivered" || got.RedeliveryOf == nil || *got.RedeliveryOf != list[0].ID || got.EventID != list[0].EventID {
		t.Fatalf("reenvío: %+v", got)
	}
}

func TestGonePausesAtOnce(t *testing.T) {
	e := setup(t)
	r := newRecv(410)
	defer r.srv.Close()
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}, nil, webhooks.Input{Name: "gone", URL: r.srv.URL, Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Data: map[string]any{}})
	if cur, _ := e.s.Get(e.ctx, h.ID); !cur.Paused() {
		t.Fatal("410 pausa de inmediato")
	}
}

func TestPaginationAndPing(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	h, _, _ := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}, nil, webhooks.Input{Name: "p", URL: r.srv.URL, Events: []string{"*"}})
	for i := 0; i < 5; i++ {
		if _, err := e.s.SendPing(e.ctx, h.ID, e.org, &e.p, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	var cur webhooks.Cursor
	pages := 0
	for {
		list, next, err := e.s.Deliveries(e.ctx, h.ID, cur, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range list {
			if seen[d.ID.String()] {
				t.Fatal("entrega repetida entre páginas")
			}
			seen[d.ID.String()] = true
		}
		pages++
		if next == nil {
			break
		}
		cur = *next
	}
	if len(seen) != 5 || pages != 3 {
		t.Fatalf("vistas %d en %d páginas", len(seen), pages)
	}
}

func TestFormats(t *testing.T) {
	ev := webhooks.Envelope{Type: webhooks.VerifyRed, Org: "acme", CreatedAt: time.Now(), Project: &webhooks.ProjectRef{Slug: "abierto", Name: "Abierto", URL: "https://h/acme/abierto"},
		Data: map[string]any{"tip": 42, "url": "https://h/acme/abierto/verificacion"}}
	var sl map[string]any
	if err := json.Unmarshal(webhooks.SlackBody(ev), &sl); err != nil || !strings.Contains(sl["text"].(string), "rojo") || sl["blocks"] == nil {
		t.Fatalf("slack: %v %v", sl, err)
	}
	var dc map[string]any
	if err := json.Unmarshal(webhooks.DiscordBody(ev), &dc); err != nil {
		t.Fatal(err)
	}
	emb := dc["embeds"].([]any)[0].(map[string]any)
	if emb["url"] != "https://h/acme/abierto/verificacion" || int(emb["color"].(float64)) != 0xd29922 {
		t.Fatalf("discord: %v", emb)
	}
	if ex := webhooks.ExceptionTypes(); len(ex) < 4 || webhooks.Matches(ex, webhooks.LandCreated) {
		t.Fatalf("excepciones: %v", ex)
	}
}

func mustUUID() uuid.UUID { return uuid.New() }

// entregaCoja no puede registrar las primeras `fallos` entregas.
type entregaCoja struct {
	store.Querier
	fallos int
}

func (b *entregaCoja) InsertDelivery(ctx context.Context, p store.InsertDeliveryParams) (store.WebhookDelivery, error) {
	if b.fallos > 0 {
		b.fallos--
		return store.WebhookDelivery{}, errors.New("base caída")
	}
	return b.Querier.InsertDelivery(ctx, p)
}

func TestUnaEntregaSinRegistrarNoDejaSinEventoALosDemasWebhooks(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	for _, name := range []string{"uno", "dos"} {
		if _, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}, nil, webhooks.Input{Name: name, URL: r.srv.URL, Events: []string{webhooks.LandCreated}}); err != nil {
			t.Fatal(err)
		}
	}
	s := webhooks.New(&entregaCoja{Querier: e.q, fallos: 1}, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true})
	s.Inline = true
	s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Actor: "ana"})
	if r.count() != 1 {
		t.Fatalf("el segundo webhook recibe el evento: %d entregas", r.count())
	}
}

// Registrar otra vez un evento pendiente (el trabajo que reintenta) no repite la entrega.
func TestRegistrarDosVecesDejaUnaEntrega(t *testing.T) {
	e := setup(t)
	dest := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(dest.Close)
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID}, nil, webhooks.Input{Name: "h", URL: dest.URL, Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	p := webhooks.Pending{OrgID: e.org.ID, ProjectID: e.p.ID, EventID: uuid.New(), Type: webhooks.LandCreated, Payload: []byte(`{}`), At: time.Now()}
	for range 2 {
		if err := e.s.RegisterPending(e.ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	got, _, err := e.s.Deliveries(e.ctx, h.ID, webhooks.Cursor{}, 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("una entrega: %+v %v", got, err)
	}
}

// Un webhook que quedó apuntado a un tipo que ya no se emite se lee sin él y se deja editar.
func TestUnTipoRetiradoGuardadoNoImpideEditar(t *testing.T) {
	e := setup(t)
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	h, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "x", URL: "https://ejemplo.com/x", Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE webhooks SET events = '{board.published,*}' WHERE id = $1`, h.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.Get(e.ctx, h.ID)
	if err != nil || !slices.Equal(got.Events, []string{"*"}) {
		t.Fatalf("eventos: %v, %v", got.Events, err)
	}
	if _, err := e.s.Update(e.ctx, h.ID, webhooks.Input{Name: "y", Format: got.Format, Events: got.Events}); err != nil {
		t.Fatalf("editar: %v", err)
	}
}
