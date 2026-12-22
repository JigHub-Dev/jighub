package auditstream_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auditstream"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

type hit struct {
	method, path string
	h            http.Header
	body         []byte
}

type recv struct {
	mu     sync.Mutex
	code   int
	hits   []hit
	during func() // lo que pasa mientras la petición está en vuelo
	srv    *httptest.Server
}

func newRecv(t *testing.T) *recv {
	r := &recv{code: http.StatusOK}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.hits = append(r.hits, hit{method: req.Method, path: req.URL.Path, h: req.Header.Clone(), body: b})
		code, during := r.code, r.during
		r.mu.Unlock()
		if during != nil {
			during()
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *recv) answer(code int) { r.mu.Lock(); defer r.mu.Unlock(); r.code = code }

func (r *recv) all() []hit { r.mu.Lock(); defer r.mu.Unlock(); return slices.Clone(r.hits) }

// actions son las acciones recibidas desde la petición `from`, en orden.
func (r *recv) actions(t *testing.T, from int) []string {
	t.Helper()
	var out []string
	for _, h := range r.all()[from:] {
		sc := bufio.NewScanner(bytes.NewReader(h.body))
		for sc.Scan() {
			var rec struct {
				UID    string `json:"uid"`
				Action string `json:"action"`
			}
			if err := json.Unmarshal(sc.Bytes(), &rec); err != nil || rec.UID == "" {
				t.Fatalf("línea %q: %v", sc.Text(), err)
			}
			out = append(out, rec.Action)
		}
	}
	return out
}

type env struct {
	ctx        context.Context
	admin, app *pgxpool.Pool
	q          *store.Queries // con el pool de la aplicación: bajo RLS
	s          *auditstream.Service
	a, b       store.Organization
	ana        authz.Actor
	now        time.Time
}

type keep struct{ since time.Time }

func (k *keep) AuditSince(context.Context, uuid.UUID, time.Time) (time.Time, error) {
	return k.since, nil
}

func setup(t *testing.T, retention auditstream.Retention) *env {
	t.Helper()
	ctx := context.Background()
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	aq := store.New(admin)
	e := &env{ctx: ctx, admin: admin, app: app, q: store.New(app), now: time.Now()}
	var err error
	if e.a, err = aq.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	if e.b, err = aq.CreateOrg(ctx, store.CreateOrgParams{Slug: "bravo", Name: "Bravo"}); err != nil {
		t.Fatal(err)
	}
	u, err := aq.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := aq.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.a.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	e.ana = authz.Actor{ID: u.ID, Kind: "person", Handle: u.Handle}
	e.s = auditstream.New(e.q, retention, auditstream.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true})
	e.s.Now = func() time.Time { return e.now }
	return e
}

func (e *env) write(t *testing.T, org *store.Organization, action string) {
	t.Helper()
	ctx, ev := rls.Maintenance(e.ctx, "prueba: hecho sin organización"), audit.Event{ActorKind: "system", Action: action}
	if org != nil {
		ctx, ev.OrgID = rls.WithOrg(e.ctx, org.ID), &org.ID
	}
	if err := audit.Write(ctx, e.q, ev); err != nil {
		t.Fatal(err)
	}
}

func (e *env) https(t *testing.T, sc auditstream.Scope, r *recv) (auditstream.Stream, string) {
	t.Helper()
	st, signing, err := e.s.Create(e.ctx, sc, e.ana, "203.0.113.7", auditstream.Input{Kind: auditstream.KindHTTPS, Format: auditstream.FormatJSONL, Name: "siem", URL: r.srv.URL, Token: "tok-de-prueba"})
	if err != nil {
		t.Fatal(err)
	}
	return st, signing
}

func (e *env) send(t *testing.T, id uuid.UUID, org *store.Organization) {
	t.Helper()
	var o *uuid.UUID
	if org != nil {
		o = &org.ID
	}
	if err := e.s.Send(e.ctx, id, o); err != nil {
		t.Fatal(err)
	}
}

func (e *env) get(t *testing.T, sc auditstream.Scope, id uuid.UUID) auditstream.Stream {
	t.Helper()
	st, err := e.s.Get(e.ctx, sc, id)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// Un destino de organización recibe lo suyo y solo lo suyo, firmado, y la cola queda vacía.
func TestEnviaSoloLoDeSuOrganizacion(t *testing.T) {
	e := setup(t, nil)
	r := newRecv(t)
	sc := auditstream.Scope{Org: e.a.ID}
	st, signing := e.https(t, sc, r)
	e.write(t, &e.a, "prueba.uno")
	e.write(t, &e.b, "prueba.ajeno")
	e.write(t, nil, "prueba.de_nadie")
	e.write(t, &e.a, "prueba.dos")
	e.send(t, st.ID, &e.a)

	if got := r.actions(t, 0); !slices.Equal(got, []string{auditstream.ActionCreated, "prueba.uno", "prueba.dos"}) {
		t.Fatalf("llegó %v", got)
	}
	h := r.all()[0]
	if err := webhooks.Verify(signing, h.h.Get(webhooks.HeaderSignature), h.body, e.now, time.Minute); err != nil {
		t.Errorf("firma: %v", err)
	}
	if h.h.Get("Authorization") != "Bearer tok-de-prueba" || strings.Contains(string(h.body), "tok-de-prueba") || strings.Contains(string(h.body), signing) {
		t.Errorf("claves: %v", h.h)
	}
	if got := e.get(t, sc, st.ID); got.Pending != 0 || got.Sent != 3 || got.LastSentAt == nil {
		t.Errorf("estado: %+v", got)
	}

	// Desde otra organización no existe, ni para verlo ni para mandarlo.
	if _, err := e.s.Get(e.ctx, auditstream.Scope{Org: e.b.ID}, st.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("otra organización lo ve: %v", err)
	}
	if _, err := e.s.Get(e.ctx, auditstream.Scope{}, st.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Errorf("no es de la instalación: %v", err)
	}
	e.write(t, &e.a, "prueba.tres")
	e.send(t, st.ID, &e.b)
	if len(r.all()) != 1 {
		t.Error("un trabajo de otra organización envió")
	}
}

// Una transacción que confirma tarde, con un id anterior a lo ya enviado, no queda saltada.
func TestNoSeSaltaUnaTransaccionLenta(t *testing.T) {
	e := setup(t, nil)
	r := newRecv(t)
	st, _ := e.https(t, auditstream.Scope{Org: e.a.ID}, r)

	ctx := rls.WithOrg(e.ctx, e.a.ID)
	tx, err := e.app.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := audit.Write(ctx, store.New(tx), audit.Event{OrgID: &e.a.ID, ActorKind: "system", Action: "prueba.lenta"}); err != nil {
		t.Fatal(err)
	}
	e.write(t, &e.a, "prueba.rapida")
	e.send(t, st.ID, &e.a)
	if got := r.actions(t, 0); slices.Contains(got, "prueba.lenta") || !slices.Contains(got, "prueba.rapida") {
		t.Fatalf("antes de confirmar: %v", got)
	}
	n := len(r.all())
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	e.send(t, st.ID, &e.a)
	if got := r.actions(t, n); !slices.Equal(got, []string{"prueba.lenta"}) {
		t.Fatalf("después de confirmar: %v", got)
	}
}

// Un fallo reintenta el mismo lote con espera; tras un día se pausa y avisa; al reanudar sigue desde donde quedó.
func TestFalloReintentoPausaYReanudacion(t *testing.T) {
	e := setup(t, nil)
	r := newRecv(t)
	sc := auditstream.Scope{Org: e.a.ID}
	st, _ := e.https(t, sc, r)
	e.write(t, &e.a, "prueba.uno")
	r.answer(http.StatusInternalServerError)

	e.send(t, st.ID, &e.a)
	got := e.get(t, sc, st.ID)
	if got.Failures != 1 || got.LastError != "respondió 500" || got.Pending != 2 || got.State() != auditstream.StateFailing {
		t.Fatalf("tras el primer fallo: %+v", got)
	}
	e.send(t, st.ID, &e.a)
	if len(r.all()) != 1 {
		t.Fatal("reintentó antes de tiempo")
	}

	e.now = e.now.Add(time.Minute)
	e.write(t, &e.a, "prueba.despues")
	e.send(t, st.ID, &e.a)
	hits := r.all()
	if len(hits) != 2 || !bytes.Equal(hits[0].body, hits[1].body) || hits[0].h.Get("Jighub-Batch-Id") != hits[1].h.Get("Jighub-Batch-Id") {
		t.Fatalf("el reintento no es el mismo lote: %d peticiones", len(hits))
	}

	e.now = e.now.Add(25 * time.Hour)
	e.send(t, st.ID, &e.a)
	got = e.get(t, sc, st.ID)
	if got.State() != auditstream.StatePaused || !strings.Contains(got.PausedReason, "24 horas") {
		t.Fatalf("no se pausó: %+v", got)
	}
	var avisos int
	if err := e.admin.QueryRow(e.ctx, `SELECT count(*) FROM notifications WHERE kind = 'auditoria-pausada' AND user_id = $1`, e.ana.ID).Scan(&avisos); err != nil || avisos != 1 {
		t.Fatalf("avisos: %d %v", avisos, err)
	}

	r.answer(http.StatusOK)
	n := len(r.all())
	e.now = e.now.Add(7 * time.Hour)
	e.send(t, st.ID, &e.a)
	if len(r.all()) != n {
		t.Fatal("un destino en pausa envió")
	}
	res, err := e.s.Resume(e.ctx, sc, st.ID, e.ana, "")
	if err != nil || res.Expired != 0 || res.Pending < 3 {
		t.Fatalf("reanudar: %+v %v", res, err)
	}
	e.send(t, st.ID, &e.a)
	all := r.actions(t, n)
	for _, want := range []string{"prueba.uno", "prueba.despues", auditstream.ActionPaused, auditstream.ActionResumed} {
		if !slices.Contains(all, want) {
			t.Errorf("falta %s en %v", want, all)
		}
	}
	if got = e.get(t, sc, st.ID); got.Pending != 0 || got.Failures != 0 {
		t.Errorf("al final: %+v", got)
	}
}

func TestUnDestinoQueYaNoExisteSePausaEnseguida(t *testing.T) {
	e := setup(t, nil)
	r := newRecv(t)
	sc := auditstream.Scope{Org: e.a.ID}
	st, _ := e.https(t, sc, r)
	r.answer(http.StatusGone)
	e.send(t, st.ID, &e.a)
	if got := e.get(t, sc, st.ID); got.State() != auditstream.StatePaused || got.Pending == 0 {
		t.Fatalf("410: %+v", got)
	}
}

func TestLoQueElPlanYaNoDejaConsultarSeCuenta(t *testing.T) {
	plan := &keep{}
	e := setup(t, plan)
	r := newRecv(t)
	sc := auditstream.Scope{Org: e.a.ID}
	st, _ := e.https(t, sc, r)
	e.write(t, &e.a, "prueba.vieja")
	plan.since = time.Now().Add(time.Hour)
	e.send(t, st.ID, &e.a)
	got := e.get(t, sc, st.ID)
	if len(r.all()) != 0 || got.Skipped != 2 || got.SkippedBefore == nil || got.Pending != 0 {
		t.Fatalf("omitidos: %d peticiones, %+v", len(r.all()), got)
	}
}

func TestElDeLaInstalacionRecibeTodo(t *testing.T) {
	e := setup(t, nil)
	r := newRecv(t)
	st, _ := e.https(t, auditstream.Scope{}, r)
	e.write(t, &e.a, "prueba.a")
	e.write(t, &e.b, "prueba.b")
	e.write(t, nil, "prueba.de_nadie")
	due, err := e.s.Due(e.ctx)
	if err != nil || len(due) != 1 || due[0] != nil {
		t.Fatalf("pendientes: %+v %v", due, err)
	}
	if err := e.s.SendScope(e.ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := r.actions(t, 0); !slices.Equal(got, []string{auditstream.ActionCreated, "prueba.a", "prueba.b", "prueba.de_nadie"}) {
		t.Fatalf("llegó %v", got)
	}
	if err := e.s.Delete(e.ctx, auditstream.Scope{}, st.ID, e.ana, ""); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := e.admin.QueryRow(e.ctx, `SELECT count(*) FROM audit_stream_queue`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("quedaron %d en la cola: %v", left, err)
	}
}

// Un destino parado no crece sin límite: se descarta lo más antiguo, se cuenta con sus fechas y se avisa una sola vez.
func TestElMaximoDescartaLoMasAntiguo(t *testing.T) {
	e := setup(t, nil)
	e.s.QueueCap = 3
	r := newRecv(t)
	sc := auditstream.Scope{Org: e.a.ID}
	st, _ := e.https(t, sc, r)
	if err := e.s.SetActive(e.ctx, sc, st.ID, e.ana, "", false); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"prueba.uno", "prueba.dos", "prueba.tres", "prueba.cuatro", "prueba.cinco"} {
		e.write(t, &e.a, a)
	}
	avisos := func() (n int) {
		if err := e.admin.QueryRow(e.ctx, `SELECT count(*) FROM notifications WHERE kind = 'auditoria-descartada' AND user_id = $1`, e.ana.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	tick := func() {
		if _, err := e.s.Due(e.ctx); err != nil {
			t.Fatal(err)
		}
	}

	tick() // siete pendientes: alta, apagado y cinco
	got := e.get(t, sc, st.ID)
	if got.Dropped != 4 || got.DroppedFrom == nil || got.DroppedTo == nil || avisos() != 1 {
		t.Fatalf("tras el primer recorte: %+v, %d avisos", got, avisos())
	}
	tick() // el hecho que anota el descarte empuja fuera otro, sin volver a avisar
	if got = e.get(t, sc, st.ID); got.Dropped != 5 || got.Pending != 3 || avisos() != 1 {
		t.Fatalf("tras el segundo: %+v, %d avisos", got, avisos())
	}

	if err := e.s.SetActive(e.ctx, sc, st.ID, e.ana, "", true); err != nil {
		t.Fatal(err)
	}
	e.send(t, st.ID, &e.a)
	if got := r.actions(t, 0); slices.Contains(got, "prueba.tres") || !slices.Contains(got, "prueba.cuatro") || !slices.Contains(got, auditstream.ActionDropped) {
		t.Fatalf("llegó %v", got)
	}
}

// Un trabajo atiende todos los destinos de su organización, pero pasado su tiempo deja el resto para el siguiente, que
// empieza por el que no se intentó.
func TestUnTrabajoPorOrganizacionConPresupuesto(t *testing.T) {
	e := setup(t, nil)
	e.s.Budget = 0 // ya pasado: un solo destino por trabajo
	uno, dos := newRecv(t), newRecv(t)
	sc := auditstream.Scope{Org: e.a.ID}
	e.https(t, sc, uno)
	e.https(t, sc, dos)
	due, err := e.s.Due(e.ctx)
	if err != nil || len(due) != 1 || due[0] == nil || *due[0] != e.a.ID {
		t.Fatalf("un ámbito aunque tenga dos destinos: %+v %v", due, err)
	}
	for i := range 2 {
		if err := e.s.SendScope(e.ctx, &e.a.ID); err != nil {
			t.Fatal(err)
		}
		if n := len(uno.all()) + len(dos.all()); n != i+1 {
			t.Fatalf("trabajo %d: %d peticiones", i+1, n)
		}
		e.write(t, &e.a, "prueba.entre") // los dos vuelven a tener pendiente
	}
	if len(uno.all()) != 1 || len(dos.all()) != 1 {
		t.Fatalf("no alternó: %d y %d", len(uno.all()), len(dos.all()))
	}
}

// El cupo aguanta altas a la vez.
func TestAltasALaVezNoPasanDelCupo(t *testing.T) {
	e := setup(t, nil)
	r := newRecv(t)
	for _, sc := range []auditstream.Scope{{Org: e.a.ID}, {}} {
		var wg sync.WaitGroup
		errs := make([]error, 8)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _, errs[i] = e.s.Create(e.ctx, sc, e.ana, "", auditstream.Input{Kind: auditstream.KindHTTPS, Format: auditstream.FormatJSONL, Name: "siem", URL: r.srv.URL})
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case accounts.KindOf(err) != accounts.KindConflict:
				t.Fatal(err)
			}
		}
		list, err := e.s.List(e.ctx, sc)
		if err != nil || ok != auditstream.MaxPerScope || len(list) != auditstream.MaxPerScope {
			t.Fatalf("%d altas, %d destinos, %v", ok, len(list), err)
		}
	}
}

// Crear, cambiar, apagar y quitar avisa a los demás dueños, no a quien lo hizo.
func TestCambiarUnDestinoAvisaALosDemasDuenos(t *testing.T) {
	e := setup(t, nil)
	aq := store.New(e.admin)
	beto, err := aq.CreateUser(e.ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := aq.UpsertOrgMember(e.ctx, store.UpsertOrgMemberParams{OrgID: e.a.ID, UserID: beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	r := newRecv(t)
	sc := auditstream.Scope{Org: e.a.ID}
	st, _ := e.https(t, sc, r)
	if _, err := e.s.Update(e.ctx, sc, st.ID, e.ana, "", auditstream.Input{Kind: auditstream.KindHTTPS, Format: auditstream.FormatJSONL, Name: "siem", URL: r.srv.URL}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.SetActive(e.ctx, sc, st.ID, e.ana, "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.s.Delete(e.ctx, sc, st.ID, e.ana, ""); err != nil {
		t.Fatal(err)
	}
	count := func(user uuid.UUID, extra string) (n int) {
		if err := e.admin.QueryRow(e.ctx, `SELECT count(*) FROM notifications WHERE kind = 'auditoria-cambiada' AND user_id = $1`+extra, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(beto.ID, "") != 4 || count(beto.ID, ` AND title LIKE '@ana creó%'`) != 1 || count(e.ana.ID, "") != 0 {
		t.Fatalf("avisos: beto %d, ana %d", count(beto.ID, ""), count(e.ana.ID, ""))
	}
	if n := count(beto.ID, ` AND title LIKE '@ana quitó%' AND href = '/orgs/acme/auditoria/envio'`); n != 1 {
		t.Errorf("el de quitar lleva a la lista: %d", n)
	}
}

// breakStream hace que la base rechace los cambios de un destino que cumplan `when`.
func (e *env) breakStream(t *testing.T, id, when string) {
	t.Helper()
	_, err := e.admin.Exec(e.ctx, `CREATE FUNCTION prueba_rompe() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'roto a propósito'; END $$;
CREATE TRIGGER prueba_rompe BEFORE UPDATE ON audit_streams FOR EACH ROW WHEN (NEW.id = '`+id+`' AND `+when+`) EXECUTE FUNCTION prueba_rompe()`)
	if err != nil {
		t.Fatal(err)
	}
}

// Un destino que no se puede preparar no deja sin envío a los demás de su organización, se ve y espera su reintento.
func TestElFalloDeUnDestinoNoCortaLosDemas(t *testing.T) {
	e := setup(t, nil)
	sc := auditstream.Scope{Org: e.a.ID}
	uno, dos := newRecv(t), newRecv(t)
	a, _ := e.https(t, sc, uno)
	b, _ := e.https(t, sc, dos)
	// Sin intentos previos el reparto va por identificador: se rompe el primero.
	roto, sano, llega := a, b, dos
	if b.ID.String() < a.ID.String() {
		roto, sano, llega = b, a, uno
	}
	e.breakStream(t, roto.ID.String(), `NEW.inflight IS DISTINCT FROM OLD.inflight`)
	if err := e.s.SendScope(e.ctx, &e.a.ID); err == nil {
		t.Fatal("el fallo tiene que quedar en el trabajo")
	}
	if len(llega.all()) != 1 || e.get(t, sc, sano.ID).Pending != 0 {
		t.Fatalf("el sano no se envió: %d peticiones", len(llega.all()))
	}
	if got := e.get(t, sc, roto.ID); got.LastError == "" || got.NextAttemptAt == nil {
		t.Fatalf("el roto no quedó aplazado: %+v", got)
	}
	if err := e.s.SendScope(e.ctx, &e.a.ID); err != nil {
		t.Fatalf("el aplazado no se vuelve a intentar enseguida: %v", err)
	}
}

// Una cola que no se puede recortar no frena el recorte de las demás ni el reparto.
func TestUnRecorteFallidoNoFrenaElReparto(t *testing.T) {
	e := setup(t, nil)
	e.s.QueueCap = 2
	sc := auditstream.Scope{Org: e.a.ID}
	r := newRecv(t)
	a, _ := e.https(t, sc, r)
	b, _ := e.https(t, sc, r)
	roto, sano := a, b
	if b.ID.String() < a.ID.String() {
		roto, sano = b, a
	}
	e.breakStream(t, roto.ID.String(), `NEW.dropped <> OLD.dropped`)
	for _, action := range []string{"prueba.uno", "prueba.dos", "prueba.tres"} {
		e.write(t, &e.a, action)
	}
	due, err := e.s.Due(e.ctx)
	if err == nil || len(due) != 1 {
		t.Fatalf("reparto %v, error %v", due, err)
	}
	if got := e.get(t, sc, sano.ID); got.Dropped == 0 {
		t.Fatalf("la otra cola no se recortó: %+v", got)
	}
}

// Si un recorte no llega a ver la reserva y cuenta como descartado algo que se envió, la confirmación lo corrige.
func TestLoEnviadoNoQuedaComoDescartado(t *testing.T) {
	e := setup(t, nil)
	sc := auditstream.Scope{Org: e.a.ID}
	r := newRecv(t)
	st, _ := e.https(t, sc, r)
	e.write(t, &e.a, "prueba.uno")
	pending := e.get(t, sc, st.ID).Pending
	r.during = func() {
		if _, err := e.admin.Exec(e.ctx, `WITH fuera AS (
    DELETE FROM audit_stream_queue WHERE stream_id = $1 AND event_id = (SELECT min(event_id) FROM audit_stream_queue WHERE stream_id = $1) RETURNING event_at
)
UPDATE audit_streams SET dropped = 1, dropped_at = now(), dropped_from = fuera.event_at, dropped_to = fuera.event_at FROM fuera WHERE id = $1`, st.ID); err != nil {
			t.Error(err)
		}
	}
	e.send(t, st.ID, &e.a)
	if got := e.get(t, sc, st.ID); got.Dropped != 0 || got.DroppedFrom != nil || got.Sent != pending {
		t.Fatalf("enviados %d de %d, descartados %d", got.Sent, pending, got.Dropped)
	}
}

func TestCuboS3PruebaYTopes(t *testing.T) {
	e := setup(t, nil)
	r := newRecv(t)
	sc := auditstream.Scope{Org: e.a.ID}
	in := auditstream.Input{Kind: auditstream.KindS3, Name: "cubo", URL: r.srv.URL, Bucket: "auditoria", Prefix: "jighub",
		AccessKeyID: "AKIAIOSFODNN7EXAMPLE", SecretKey: "clave-secreta-de-prueba"}
	st, signing, err := e.s.Create(e.ctx, sc, e.ana, "", in)
	if err != nil || signing != "" {
		t.Fatal(signing, err)
	}
	var sealed []byte
	if err := e.admin.QueryRow(e.ctx, `SELECT secret_sealed FROM audit_streams WHERE id = $1`, st.ID).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte(in.SecretKey)) {
		t.Fatalf("la clave no está cifrada: %v", err)
	}
	e.send(t, st.ID, &e.a)
	h := r.all()[0]
	if h.method != http.MethodPut || !strings.HasPrefix(h.path, "/auditoria/jighub/audit/") ||
		!strings.HasPrefix(h.h.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/") {
		t.Fatalf("%s %s %v", h.method, h.path, h.h)
	}

	// Cambiar a dónde va exige volver a escribir la clave.
	moved := in
	moved.Bucket, moved.SecretKey = "otro", ""
	if _, err := e.s.Update(e.ctx, sc, st.ID, e.ana, "", moved); accounts.KindOf(err) != accounts.KindInvalid {
		t.Errorf("cambiar de cubo sin la clave: %v", err)
	}

	for range auditstream.TestsPerMinute {
		if _, err := e.s.Test(e.ctx, sc, st.ID, e.ana, "acme", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.s.Test(e.ctx, sc, st.ID, e.ana, "acme", ""); accounts.KindOf(err) != accounts.KindRate {
		t.Errorf("tope de pruebas: %v", err)
	}
	if last := r.all(); !strings.HasPrefix(last[len(last)-1].path, "/auditoria/jighub/jighub-prueba/") {
		t.Errorf("la prueba fue a %s", last[len(last)-1].path)
	}

	for range auditstream.MaxPerScope - 1 {
		if _, _, err := e.s.Create(e.ctx, sc, e.ana, "", in); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := e.s.Create(e.ctx, sc, e.ana, "", in); accounts.KindOf(err) != accounts.KindConflict {
		t.Errorf("tope de destinos: %v", err)
	}
}
