package jobs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/dbtest"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

func TestTurnosDeEntrega(t *testing.T) {
	ts := newTurns()
	ana, beto := uuid.New(), uuid.New()
	a, b := uuid.New(), uuid.New()
	h1 := uuid.New()
	ok := func(owner, org, hook uuid.UUID, viejo bool) func() {
		t.Helper()
		release, wait := ts.take(owner, org, hook, viejo)
		if release == nil {
			t.Fatalf("debía haber turno (aplazada %v)", wait)
		}
		return release
	}
	no := func(owner, org, hook uuid.UUID, viejo bool) time.Duration {
		t.Helper()
		release, wait := ts.take(owner, org, hook, viejo)
		if release != nil || wait <= 0 || wait > turnMaxDelay {
			t.Fatalf("no debía haber turno: %v", wait)
		}
		return wait
	}
	r1 := ok(ana, a, h1, false)
	ok(ana, a, h1, false)
	no(ana, a, h1, false) // tope del webhook
	ok(ana, a, uuid.New(), false)
	first := no(ana, a, uuid.New(), false) // tope de la organización
	if second := no(ana, a, uuid.New(), false); second <= first {
		t.Fatalf("las aplazadas se escalonan: %v y luego %v", first, second)
	}
	for range webhookPerOwner - webhookPerOrg {
		ok(ana, b, uuid.New(), false)
	}
	no(ana, uuid.New(), uuid.New(), false) // tope del dueño, aunque sea otra organización suya
	ok(beto, uuid.New(), uuid.New(), false)
	r1()
	ok(ana, a, uuid.New(), false)

	// Una cola muy larga no vuelve toda junta.
	seen := map[time.Duration]bool{}
	for range 5000 {
		seen[no(ana, a, uuid.New(), false)] = true
	}
	if len(seen) < 1000 {
		t.Fatalf("las aplazadas al máximo se reparten: %d esperas distintas", len(seen))
	}

	// Lo encolado en la cola por defecto deja sitio al correo.
	ts = newTurns()
	for range webhookInDefault {
		ok(uuid.New(), uuid.New(), uuid.New(), true)
	}
	no(uuid.New(), uuid.New(), uuid.New(), true)
	ok(uuid.New(), uuid.New(), uuid.New(), false)
}

// En la nube cada trabajo ve solo su organización: aun así sabe quién la creó, que es a quien se cuentan los turnos.
func TestTurnoDeEntregaEnLaNube(t *testing.T) {
	ctx := context.Background()
	admin := dbtest.Pool(t)
	aq := store.New(admin)
	ana, err := aq.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := aq.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if err := aq.AddOrgOrigin(ctx, store.AddOrgOriginParams{OrganizationID: org.ID, CreatedBy: ana.ID}); err != nil {
		t.Fatal(err)
	}
	cfg := webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true}
	h, _, err := webhooks.New(aq, cfg).Create(ctx, webhooks.Scope{OrgID: org.ID}, nil, webhooks.Input{Name: "h", URL: "https://example.com/x", Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	d, err := aq.InsertDelivery(ctx, store.InsertDeliveryParams{WebhookID: h.ID, EventID: uuid.New(), EventType: webhooks.Ping, Payload: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	q := store.New(dbtest.CloudPool(t, admin))
	args, _ := json.Marshal(DeliverWebhookArgs{DeliveryID: d.ID})
	scoped, err := jobContext(ctx, q, DeliverWebhookArgs{}.Kind(), args)
	if err != nil {
		t.Fatal(err)
	}
	turn, found, err := webhooks.New(q, cfg).TurnOf(scoped, d.ID)
	if err != nil || !found || turn.Owner != ana.ID || turn.Org != org.ID {
		t.Fatalf("turno en la nube: %+v %v %v", turn, found, err)
	}
	n, err := q.CountPendingDeliveries(scoped, h.ID)
	if err != nil || n.OfHook != 1 || n.OfOrg != 1 {
		t.Fatalf("pendientes en la nube: %+v %v", n, err)
	}
}

// En la cola de webhooks se espera con puestos libres: solo hay atasco si no se intenta nada de ella. Reiniciar River por
// error cancelaría importaciones, espejos y correo.
func TestAtascoDeLaColaDeWebhooks(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	probe := StallProbe(pool, QueueLimits(false, 0), 3*time.Minute)
	stalled := func() bool {
		t.Helper()
		got, err := probe(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	add := func(state, attempted string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO river_job (args, kind, max_attempts, queue, state, scheduled_at, attempted_at)
VALUES ('{}', 'deliver_webhook', 6, 'webhooks', $1::river_job_state, now() - interval '10 minutes', `+attempted+`)`, state); err != nil {
			t.Fatal(err)
		}
	}
	for range 20 {
		add("available", "now() - interval '8 minutes'")
	}
	add("available", "NULL")
	if !stalled() {
		t.Fatal("cola larga y nada intentado en 3 minutos: está parada")
	}
	add("available", "now() - interval '5 seconds'") // una aplazada que se acaba de intentar
	if stalled() {
		t.Fatal("la cola avanza: no se reinicia River")
	}
}

// Una organización con cinco webhooks a un servidor que tarda 9,9 s y muchas entregas encoladas no retrasa ni el correo de
// seguridad ni el webhook de otra, no pasa de sus turnos, no retiene conexiones a la base y no pierde ni gasta intentos.
func TestUnWebhookLentoNoAtascaElCorreoNiALosDemas(t *testing.T) {
	// La primera tanda tarda casi todo el plazo de una entrega; las siguientes, lo justo para que se vea cuántas van a la vez.
	const slowTakes, laterTakes = 9900 * time.Millisecond, 2 * time.Second
	ctx := context.Background()
	admin := dbtest.Pool(t)
	cfg := admin.Config()
	cfg.MaxConns = 5 // como en producción
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	q := store.New(pool)

	var mu sync.Mutex
	running, peak := map[string]int{}, map[string]int{}
	slowStarted, slowDone, fastHits, mails := 0, 0, 0, 0
	read := func(p *int) int { mu.Lock(); defer mu.Unlock(); return *p }
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys := []string{"", r.URL.Path}
		mu.Lock()
		for _, k := range keys {
			running[k]++
			peak[k] = max(peak[k], running[k])
		}
		takes := laterTakes
		if slowStarted++; slowStarted <= webhookPerOrg {
			takes = slowTakes
		}
		mu.Unlock()
		finished := false
		select {
		case <-time.After(takes):
			finished = true
		case <-r.Context().Done():
		}
		mu.Lock()
		defer mu.Unlock()
		for _, k := range keys {
			running[k]--
		}
		if finished {
			slowDone++
		}
	}))
	t.Cleanup(slow.Close)
	fast := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fastHits++
	}))
	t.Cleanup(fast.Close)

	svc := webhooks.New(q, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true})
	mailer := &notify.Mailer{Q: q, Cfg: notify.MailConfig{Addr: "x:25", From: "jighub <j@ejemplo.test>"}, Transport: func(string, string, string, string, string) error {
		mu.Lock()
		defer mu.Unlock()
		mails++
		return nil
	}}
	rc, err := New(pool, q, nil, WithMailer(mailer), WithWebhooks(svc))
	if err != nil {
		t.Fatal(err)
	}
	svc.SetEnqueuer(WebhookQueue{Client: rc})

	org := func(slug string) store.Organization {
		o, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	lenta, otra := org("lenta"), org("otra")
	hook := func(o store.Organization, url string) webhooks.Hook {
		h, _, err := svc.Create(ctx, webhooks.Scope{OrgID: o.ID}, nil, webhooks.Input{Name: "h", URL: url, Events: []string{"*"}})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	for _, path := range []string{"/1", "/2", "/3", "/4", "/5"} {
		hook(lenta, slow.URL+path)
	}
	other := hook(otra, fast.URL)
	emit := func(o store.Organization) {
		svc.Emit(ctx, webhooks.Event{Org: o, Project: store.Project{ID: uuid.New(), Slug: "p", Name: "P"}, Type: webhooks.LandCreated, Actor: "ana"})
	}
	const queued = 40
	for range queued / 5 {
		emit(lenta)
	}
	if err := rc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = rc.StopAndCancel(c)
	})
	until := func(what string, limit time.Duration, done func() bool) {
		t.Helper()
		for end := time.Now().Add(limit); !done(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no llegó a tiempo: %s", what)
			}
		}
	}
	until("tres entregas lentas en vuelo", 5*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return running[""] == webhookPerOrg })
	time.Sleep(500 * time.Millisecond)

	// Con esas en vuelo: aviso de seguridad, el webhook de otra organización y una entrega encolada en la cola por defecto.
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO security_mails (user_id, address, subject, body, href) VALUES ($1, 'ana@ejemplo.test', 'Cambió tu correo', 'Fue hace un momento.', '/ajustes')", u.ID); err != nil {
		t.Fatal(err)
	}
	asked := time.Now()
	if _, err := rc.Insert(ctx, FlushMailArgs{}, nil); err != nil {
		t.Fatal(err)
	}
	emit(otra)
	old, err := q.InsertDelivery(ctx, store.InsertDeliveryParams{WebhookID: other.ID, EventID: uuid.New(), EventType: webhooks.Ping, Payload: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Insert(ctx, DeliverWebhookArgs{DeliveryID: old.ID}, &river.InsertOpts{Queue: river.QueueDefault, MaxAttempts: webhooks.MaxAttempts}); err != nil {
		t.Fatal(err)
	}
	until("correo y webhooks de otra organización", 4*time.Second, func() bool { return read(&mails) == 1 && read(&fastHits) == 2 })
	t.Logf("correo y webhooks ajenos en %v", time.Since(asked))
	if n := read(&slowDone); n != 0 {
		t.Fatalf("esperaron a que acabaran %d entregas lentas", n)
	}
	held := int32(99)
	for range 50 {
		held = min(held, pool.Stat().AcquiredConns())
		time.Sleep(10 * time.Millisecond)
	}
	if held > 1 { // la única fija es la escucha de River
		t.Fatalf("con %d peticiones en vuelo hay %d conexiones retenidas", webhookPerOrg, held)
	}

	// Las aplazadas vuelven cuando hay turno.
	until("la segunda tanda", 30*time.Second, func() bool { return read(&slowDone) >= webhookPerOrg+1 })
	mu.Lock()
	for k, n := range peak {
		limit := webhookPerHook
		if k == "" {
			limit = webhookPerOrg
		}
		if n > limit {
			t.Errorf("%q llegó a %d entregas a la vez (tope %d)", k, n, limit)
		}
	}
	mu.Unlock()
	count := func(sql string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const ofSlow = ` FROM webhook_deliveries d JOIN webhooks w ON w.id = d.webhook_id JOIN organizations o ON o.id = w.org_id WHERE o.slug = 'lenta'`
	if n := count(`SELECT count(*)` + ofSlow + ` AND (d.state = 'failed' OR d.attempts > 1)`); n != 0 {
		t.Errorf("%d entregas fallidas o con intentos de más: 9,9 s caben en el plazo", n)
	}
	if n := count(`SELECT count(*)` + ofSlow); n != queued {
		t.Errorf("entregas: %d", n)
	}
	alive := count(`SELECT count(*) FROM river_job WHERE queue = 'webhooks' AND state IN ('available','scheduled','running','retryable')`)
	if pending := count(`SELECT count(*)` + ofSlow + ` AND d.state = 'pending'`); alive < pending {
		t.Errorf("%d entregas pendientes y solo %d trabajos vivos", pending, alive)
	}
	if n := count(`SELECT count(*) FROM river_job WHERE queue = 'webhooks' AND state IN ('discarded','cancelled') OR (kind = 'deliver_webhook' AND attempt > 1)`); n != 0 {
		t.Errorf("%d trabajos descartados o con intentos gastados al aplazar", n)
	}
}
