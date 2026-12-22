package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// idSink es un jig que dice cuándo creó cada proyecto; `down` falla tras esperar `delay`.
type idSink struct {
	created int64
	public  map[string]bool
	calls   int
	delay   time.Duration
	down    bool
	held    []string
	deaf    bool   // jig no dice qué tiene
	id      string // el identificador que da jig; vacío: no los da
	asked   int    // veces que se preguntó por un proyecto concreto
}

func (s *idSink) SetHeld(names []string) { s.held = names }

func (s *idSink) SetPublic(_ context.Context, _, project string, public bool) error {
	s.calls++
	if s.down {
		time.Sleep(s.delay)
		return errors.New("jigd no contesta")
	}
	s.public[project] = public
	return nil
}

func (s *idSink) Identify(context.Context, string) (accounts.JigPrint, error) {
	s.asked++
	if s.deaf {
		return accounts.JigPrint{}, fmt.Errorf("%w: sin respuesta", jigd.ErrUnavailable)
	}
	return accounts.JigPrint{ID: s.id, CreatedMs: s.created}, nil
}

func (s *idSink) ListProjects(context.Context) ([]string, map[string]string, error) {
	if s.deaf {
		return nil, nil, fmt.Errorf("%w: sin respuesta", jigd.ErrUnavailable)
	}
	if s.id == "" {
		return []string{"web"}, nil, nil
	}
	return []string{"web"}, map[string]string{"web": s.id}, nil
}

func TestMismoProyectoDeJig(t *testing.T) {
	row := time.Now()
	recorded := int64(1000)
	p := store.Project{CreatedAt: pgtype.Timestamptz{Time: row, Valid: true}}
	for name, c := range map[string]struct {
		recorded *int64
		created  int64
		same     bool
	}{
		"jig no lo dice":            {nil, 0, true},
		"anterior a la fila":        {nil, row.Add(-time.Hour).UnixMilli(), true},
		"reloj de jigd adelantado":  {nil, row.Add(5 * time.Second).UnixMilli(), true},
		"un minuto después":         {nil, row.Add(time.Minute).UnixMilli(), false},
		"creado después de la fila": {nil, row.Add(time.Hour).UnixMilli(), false},
		"el anotado":                {&recorded, 1000, true},
		"otro que el anotado":       {&recorded, 999, false},
	} {
		p.JigdCreatedMs = c.recorded
		if got := accounts.SameJigProject(p, c.created); got != c.same {
			t.Errorf("%s: %v", name, got)
		}
	}
	if !accounts.Replaced("reemplazado-"+uuid.NewString()) || accounts.Replaced("reemplazado-motor") || accounts.Replaced("motor") {
		t.Error("Replaced solo reconoce el nombre de una fila desligada")
	}
}

// recreated deja el proyecto "web" público y registrado, y después vuelto a crear en jig por fuera.
func recreated(t *testing.T) (*env, *idSink, store.Project) {
	t.Helper()
	e := newEnv(t)
	ctx := context.Background()
	sink := &idSink{created: time.Now().Add(-time.Hour).UnixMilli(), public: map[string]bool{}}
	e.svc.Sink = sink
	p, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisPublic)
	if err != nil || !sink.public["web"] {
		t.Fatalf("abrir: %v %v", sink.public, err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: p.ID, UserID: &e.reader.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	sink.created = time.Now().UnixMilli()
	if err := e.svc.CheckJigIdentity(ctx, "web"); err == nil {
		t.Fatal("el proyecto se volvió a crear y no se dijo")
	}
	if p, err = e.q.GetProjectByID(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	return e, sink, p
}

// En duda: privado, fuera de toda lista, solo lo abren sus dueños, no hereda la visibilidad ni los accesos, no se abre y no se borra ni renombra nada.
func TestProyectoRecreadoEnJigQuedaEnDuda(t *testing.T) {
	e, sink, p := recreated(t)
	ctx := context.Background()
	az := authz.New(e.q)
	if p.JigdProject != "web" || p.Visibility != authz.VisPrivate || p.JigdDoubtMs == nil || *p.JigdDoubtMs != sink.created ||
		p.JigdDoubtVisibility == nil || *p.JigdDoubtVisibility != authz.VisPublic {
		t.Fatalf("la fila: %+v", p)
	}
	if !slices.Equal(sink.held, []string{"web"}) {
		t.Errorf("nombres en espera: %v", sink.held)
	}
	for who, c := range map[string]struct {
		actor authz.Actor
		sees  bool
	}{
		"dueña del proyecto":        {authz.ActorOf(e.maint), true},
		"dueño de la organización":  {authz.ActorOf(e.owner), true},
		"contribuidor del proyecto": {authz.ActorOf(e.reader), false},
		"de fuera":                  {authz.ActorOf(e.outsider), false},
		"sin cuenta, antes público": {authz.Anonymous(), false},
	} {
		if got := az.Can(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p)); got != c.sees {
			t.Errorf("%s: ve=%v", who, got)
		}
		list, err := az.VisibleProjects(ctx, c.actor)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(list, func(x store.Project) bool { return x.ID == p.ID }) {
			t.Errorf("%s: en duda no sale en ninguna lista", who)
		}
	}
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), p, authz.VisPublic); err == nil {
		t.Error("se abrió un proyecto en duda")
	}
	if _, err := e.svc.RetryPendingCloses(ctx); err != nil || sink.public["web"] {
		t.Errorf("jig debía quedar cerrado: %v %v", sink.public, err)
	}
}

// «Es otro»: lo decide quien es dueño. La fila deja el nombre y lo recuerda; volver a enlazar es de la administración.
func TestEsOtroProyectoSeDesliga(t *testing.T) {
	e, sink, p := recreated(t)
	ctx := context.Background()
	if err := e.svc.UnlinkJigProject(ctx, e.caller(e.reader), p, sink.created); err == nil {
		t.Fatal("desligó quien no es dueño")
	}
	if err := e.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: 1, Touches: []byte(`[{"path":"secreto.go","op":"add","size":1}]`)}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.UnlinkJigProject(ctx, e.caller(e.maint), p, sink.created); err != nil {
		t.Fatal(err)
	}
	// Los nombres de archivo del proyecto de jig anterior dejan de salir en la búsqueda.
	if paths, err := e.q.PathsMatching(ctx, store.PathsMatchingParams{ProjectID: p.ID, Tx: 1, Patterns: []string{}, Lim: 10}); err != nil || len(paths) != 0 {
		t.Errorf("quedan rutas al desligar: %v %v", paths, err)
	}
	p, _ = e.q.GetProjectByID(ctx, p.ID)
	if !accounts.Replaced(p.JigdProject) || p.JigdUnlinkedName == nil || *p.JigdUnlinkedName != "web" || p.JigdDoubtMs != nil || p.Visibility != authz.VisPrivate {
		t.Fatalf("desligada: %+v", p)
	}
	if len(sink.held) != 0 {
		t.Errorf("el nombre sigue en espera: %v", sink.held)
	}
	if !slices.Contains(e.auditActions(t), "project.jig.unlinked:ok") {
		t.Error("sin auditoría")
	}
	if err := e.svc.RelinkJigProject(ctx, e.caller(e.admin), p, sink.created); err == nil {
		t.Fatal("se enlazó con un proyecto de jig que no es el suyo")
	}
	sink.created = *p.JigdCreatedMs // vuelve el original: la huella se conservó al desligar
	if err := e.svc.RelinkJigProject(ctx, e.caller(e.admin), p, sink.created); err != nil {
		t.Fatalf("deshacer: %v", err)
	}
	if p, _ = e.q.GetProjectByID(ctx, p.ID); p.JigdProject != "web" || p.JigdUnlinkedName != nil || p.Visibility != authz.VisPrivate {
		t.Fatalf("enlazada otra vez: %+v", p)
	}
}

// «Es el mismo»: solo la administración de la instalación, sobre lo que vio, solo con el proyecto original, y sigue privado.
func TestEsElMismoSoloLaAdministracion(t *testing.T) {
	e, sink, p := recreated(t)
	ctx := context.Background()
	for _, u := range []store.User{e.maint, e.owner} {
		if err := e.svc.RelinkJigProject(ctx, e.caller(u), p, sink.created); err == nil {
			t.Fatalf("%s enlazó un proyecto que puede ser de otra organización", u.Handle)
		}
	}
	if err := e.svc.RelinkJigProject(ctx, e.caller(e.admin), p, sink.created-1); err == nil {
		t.Fatal("se enlazó algo distinto de lo que se vio")
	}
	rv, err := e.q.InsertReview(ctx, store.InsertReviewParams{ProjectID: p.ID, Tx: 1, State: "concern", ReviewerKind: "user", ReviewerName: "ana", Body: "ojo"})
	if err != nil {
		t.Fatal(err)
	}
	note := "N1"
	if err := e.q.MarkReviewSynced(ctx, store.MarkReviewSyncedParams{ID: rv.ID, JigNoteID: &note}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RelinkJigProject(ctx, e.caller(e.admin), p, sink.created); err == nil {
		t.Fatal("se enlazó con un proyecto de jig que no es el suyo")
	}
	sink.created = *p.JigdCreatedMs // vuelve el original
	if err := e.svc.RelinkJigProject(ctx, e.caller(e.admin), p, sink.created); err != nil {
		t.Fatal(err)
	}
	if rv, err = e.q.GetReview(ctx, rv.ID); err != nil || rv.JigNoteID != nil {
		t.Errorf("la revisión sigue apuntando a una nota que puede ser otra: %v %v", rv.JigNoteID, err)
	}
	p, _ = e.q.GetProjectByID(ctx, p.ID)
	if p.JigdDoubtMs != nil || p.JigdCreatedMs == nil || *p.JigdCreatedMs != sink.created || p.Visibility != authz.VisPrivate || sink.public["web"] {
		t.Fatalf("enlazada: %+v %v", p, sink.public)
	}
	if err := e.svc.CheckJigIdentity(ctx, "web"); err != nil || len(sink.held) != 0 {
		t.Errorf("volvió a la duda: %v %v", sink.held, err)
	}
}

// Abrir comprueba antes: si el nombre es hoy otro proyecto, no se abre y queda en duda.
func TestAbrirUnProyectoRecreadoSeRechaza(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &idSink{created: time.Now().Add(time.Hour).UnixMilli(), public: map[string]bool{}}
	e.svc.Sink = sink
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisPublic); err == nil {
		t.Fatal("se hizo público un proyecto que no es el registrado")
	}
	p, _ := e.q.GetProjectByID(ctx, e.proj.ID)
	if sink.public["web"] || p.JigdDoubtMs == nil || p.Visibility != authz.VisPrivate {
		t.Fatalf("jig abierto o sin duda: %v %+v", sink.public, p)
	}
}

// Con jig colgado, suspender espera una vez y apunta el resto, no una por proyecto público.
func TestSuspenderConJigColgadoEsperaUnaVez(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &idSink{public: map[string]bool{}, delay: 2100 * time.Millisecond}
	e.svc.Sink = sink
	org, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "suya", "Suya", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), org, e.outsider.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(e.outsider), org, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.admin), org, e.admin.ID); err != nil {
		t.Fatal(err)
	}
	names := []string{"uno", "dos", "tres"}
	for _, name := range names {
		if _, err := e.svc.CreateProject(ctx, e.alta(e.outsider), org, name, name, "", name, authz.VisPublic); err != nil {
			t.Fatal(err)
		}
	}

	sink.down, sink.calls = true, 0
	if _, err := e.svc.Suspend(ctx, e.caller(e.admin), e.outsider.Handle, "abuso"); err != nil {
		t.Fatal(err)
	}
	if sink.calls != 1 {
		t.Errorf("llamadas a un jig colgado: %d", sink.calls)
	}
	for _, name := range names {
		if !e.svc.ClosePending(ctx, name) {
			t.Errorf("%s debía quedar pendiente de cerrar", name)
		}
	}
}

// Dos organizaciones con el mismo proyecto de jig: en jig solo es público si lo es en las dos, y se puede saber para decirlo.
func TestPublicoEnUnaOrganizacionYCerradoEnJig(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &idSink{public: map[string]bool{}}
	e.svc.Sink = sink
	org, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateProject(ctx, e.alta(e.admin), org, "web", "Web", "", "web", authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	if public, err := e.svc.JigPublic(ctx, "web"); err != nil || public || sink.public["web"] {
		t.Fatalf("con la otra fila privada: %v %v %v", public, sink.public, err)
	}
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	if public, err := e.svc.JigPublic(ctx, "web"); err != nil || !public || !sink.public["web"] {
		t.Fatalf("con las dos públicas: %v %v %v", public, sink.public, err)
	}
}

// El nombre lo registra después otra organización: la fila vieja queda en duda sin bloquear a la nueva, pierde lo que jighub
// leyó de jig desde entonces y no sale en la lista de nadie.
func TestNombreReutilizadoNoBloqueaALaFilaNueva(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &idSink{created: time.Now().Add(-time.Hour).UnixMilli(), public: map[string]bool{}}
	e.svc.Sink = sink
	if err := e.svc.CheckJigIdentity(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	sink.created = time.Now().UnixMilli()
	if err := e.q.RecordVerifyRun(ctx, store.RecordVerifyRunParams{ProjectID: e.proj.ID, RunMs: sink.created + 1, Ok: true, Scope: "full", Tip: 3}); err != nil {
		t.Fatal(err)
	}
	org, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.svc.CreateProject(ctx, e.alta(e.admin), org, "web", "Web", "", "web", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	_ = e.svc.CheckJigIdentity(ctx, "web") // puede que el alta ya la haya dejado en duda
	a, _ := e.q.GetProjectByID(ctx, e.proj.ID)
	b, _ = e.q.GetProjectByID(ctx, b.ID)
	if a.JigdDoubtMs == nil || !a.JigdDoubtTaken || b.JigdDoubtMs != nil || b.JigdCreatedMs == nil || *b.JigdCreatedMs != sink.created {
		t.Fatalf("vieja %+v\nnueva %+v", a, b)
	}
	if len(sink.held) != 0 {
		t.Errorf("el nombre quedó bloqueado para la nueva: %v", sink.held)
	}
	runs := func() int {
		r, err := e.q.ListVerifyRuns(ctx, store.ListVerifyRunsParams{ProjectID: a.ID, Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		return len(r)
	}
	if runs() != 1 {
		t.Errorf("quedar en duda no borra historial: %d", runs())
	}
	az := authz.New(e.q)
	for _, u := range []store.User{e.owner, e.maint, e.reader} {
		list, err := az.VisibleProjects(ctx, authz.ActorOf(u))
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(list, func(x store.Project) bool { return x.ID == a.ID || x.ID == b.ID }) {
			t.Errorf("%s ve en su lista alguna de las dos", u.Handle)
		}
		if az.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(b)) {
			t.Errorf("%s hereda acceso al proyecto nuevo", u.Handle)
		}
	}
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.admin), b, authz.VisPublic); err != nil || !sink.public["web"] {
		t.Errorf("la fila nueva no se puede abrir: %v %v", sink.public, err)
	}
	if err := e.svc.CheckJigIdentity(ctx, "web"); err != nil { // la retenida es la vieja: el nombre no está en duda
		t.Errorf("errInDoubt con el nombre ya de otra fila: %v", err)
	}
	if err := e.svc.UnlinkJigProject(ctx, e.caller(e.maint), a, sink.created); err != nil {
		t.Fatal(err)
	}
	if runs() != 0 {
		t.Errorf("al desligar se purga lo leído desde que cambió: %d", runs())
	}
}

// Con jig sin contestar, la comparación no cambia nada: ni pone en duda ni saca de ella.
func TestLaComparacionConJigCaidoConservaLoAnterior(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &idSink{created: time.Now().Add(-time.Hour).UnixMilli(), public: map[string]bool{}}
	e.svc.Sink = sink
	row := func() store.Project {
		p, err := e.q.GetProjectByID(ctx, e.proj.ID)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := e.svc.CompareWithJig(ctx); err != nil || row().JigdCreatedMs == nil {
		t.Fatalf("primera: %v", err)
	}
	sink.deaf = true
	if _, err := e.svc.CompareWithJig(ctx); err == nil || row().JigdDoubtMs != nil {
		t.Fatalf("con jig caído: %v %+v", err, row())
	}
	sink.deaf, sink.created = false, time.Now().UnixMilli()
	if _, err := e.svc.CompareWithJig(ctx); err != nil || row().JigdDoubtMs == nil {
		t.Fatalf("recreado: %v %+v", err, row())
	}
	sink.deaf = true
	if _, err := e.svc.CompareWithJig(ctx); err == nil || row().JigdDoubtMs == nil {
		t.Fatalf("en duda con jig caído: %v %+v", err, row())
	}
}

// Cerrar se escribe en jig aunque no se pueda comprobar qué proyecto es: lo que no se hace en la duda es abrir.
func TestCerrarSeEscribeEnJigAunqueNoSePuedaComprobar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &idSink{public: map[string]bool{}}
	e.svc.Sink = sink
	org, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.svc.CreateProject(ctx, e.alta(e.admin), org, "web", "Web", "", "web", authz.VisPublic)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.maint), e.proj, authz.VisPublic); err != nil || !sink.public["web"] {
		t.Fatalf("abrir: %v %v", sink.public, err)
	}
	sink.deaf = true
	if _, err := e.svc.SetVisibility(ctx, e.caller(e.admin), other, authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	if sink.public["web"] {
		t.Error("una fila sigue pública y el cierre de la otra no llegó a jig")
	}
}

// Con identificadores de jig basta la lista: no se pregunta proyecto por proyecto, y uno recreado se reconoce por su
// identificador aunque la fecha sea la misma.
func TestConProjectIDSeComparaPorIdentificador(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sink := &idSink{created: time.Now().Add(-time.Hour).UnixMilli(), id: "uno", public: map[string]bool{}}
	e.svc.Sink = sink
	compare := func() store.Project {
		t.Helper()
		if _, err := e.svc.CompareWithJig(ctx); err != nil {
			t.Fatal(err)
		}
		p, err := e.q.GetProjectByID(ctx, e.proj.ID)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := compare(); p.JigdProjectID == nil || *p.JigdProjectID != "uno" || p.JigdCreatedMs == nil {
		t.Fatalf("sin anotar: %+v", p)
	}
	sink.asked = 0
	if p := compare(); p.JigdDoubtMs != nil || sink.asked != 0 {
		t.Fatalf("bastaba la lista: %d preguntas %+v", sink.asked, p)
	}
	sink.id = "dos"
	if p := compare(); p.JigdDoubtMs == nil || p.Visibility != authz.VisPrivate {
		t.Fatalf("otro identificador, misma fecha: %+v", p)
	}
	sink.id = "uno" // volvió el registrado (restaurado)
	if p := compare(); p.JigdDoubtMs != nil {
		t.Fatalf("sigue en duda: %+v", p)
	}
}

// Un proyecto que no contesta a tiempo se queda como estaba; los demás se comparan igual.
func TestUnPlazoAgotadoNoCortaLaRonda(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, name := range []string{"atascado", "otro"} {
		if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: e.org.ID, Slug: name, Name: name, JigdProject: name, Visibility: authz.VisPrivate}); err != nil {
			t.Fatal(err)
		}
	}
	e.svc.Sink = stuckSink{created: time.Now().Add(time.Hour).UnixMilli()}
	for range 5 { // el orden es al azar
		if _, err := e.svc.CompareWithJig(ctx); err == nil {
			t.Fatal("no dijo que uno quedó sin comparar")
		}
	}
	rows, err := e.q.ListAllProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range rows {
		if p.JigdProject == "otro" && p.JigdDoubtMs == nil {
			t.Fatal("el que sí contestaba no se comparó")
		}
		if p.JigdProject == "atascado" && p.JigdDoubtMs != nil {
			t.Fatal("se juzgó sin respuesta")
		}
	}
}

type stuckSink struct{ created int64 }

func (stuckSink) SetPublic(context.Context, string, string, bool) error { return nil }

func (s stuckSink) Identify(_ context.Context, name string) (accounts.JigPrint, error) {
	if name == "atascado" {
		return accounts.JigPrint{}, fmt.Errorf("%w: %w", jigd.ErrUnavailable, context.DeadlineExceeded)
	}
	return accounts.JigPrint{CreatedMs: s.created}, nil
}

// La huella del proyecto de jig es para siempre: ni la consulta de la versión anterior la cambia.
func TestLaHuellaDeJigNoCambia(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	set := func(id string, ms int64) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, "UPDATE projects SET jigd_project_id = NULLIF($2, ''), jigd_created_ms = NULLIF($3::bigint, 0) WHERE id = $1", e.proj.ID, id, ms); err != nil {
			t.Fatal(err)
		}
	}
	set("uno", 1000)
	set("dos", 2000)
	set("", 0)
	p, err := e.q.GetProjectByID(ctx, e.proj.ID)
	if err != nil || p.JigdProjectID == nil || *p.JigdProjectID != "uno" || p.JigdCreatedMs == nil || *p.JigdCreatedMs != 1000 {
		t.Fatalf("la huella cambió: %+v %v", p, err)
	}
}

// Quedar en duda y desligar pausan el espejo; volver a enlazar no lo reanuda.
func TestSinEnlaceElEspejoQuedaPausado(t *testing.T) {
	e, sink, p := recreated(t)
	ctx := context.Background()
	m, err := e.q.CreateMirror(ctx, store.CreateMirrorParams{ID: uuid.New(), OrgID: p.OrgID, ProjectID: p.ID, Url: "https://git.example/a.git", Branch: "main", IntervalSecs: 900})
	if err != nil {
		t.Fatal(err)
	}
	paused := func(when string) {
		t.Helper()
		got, err := e.q.GetMirror(ctx, m.ID)
		if err != nil || got.Status != "pausado" || got.PauseReason != "enlace" {
			t.Fatalf("%s: %s %q %v", when, got.Status, got.PauseReason, err)
		}
	}
	// El espejo se creó ya en duda: se pausa al desligar.
	if err := e.svc.UnlinkJigProject(ctx, e.caller(e.maint), p, sink.created); err != nil {
		t.Fatal(err)
	}
	paused("desligado")
	p, _ = e.q.GetProjectByID(ctx, p.ID)
	sink.created = *p.JigdCreatedMs
	if err := e.svc.RelinkJigProject(ctx, e.caller(e.admin), p, sink.created); err != nil {
		t.Fatal(err)
	}
	paused("enlazado otra vez")
}
