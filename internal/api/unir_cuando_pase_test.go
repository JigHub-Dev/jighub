package api_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// «Unir cuando pase» por la API: quién la pide y la cancela, qué la desactiva y que nunca haga lo que «unir» no haría ahora.

type apiTrunk struct {
	origin, tip uint64
	green       *uint64
	closed      bool
	files       map[string][]byte
}

// apiTrunkJig es apiJig con troncos cortos: lo justo para que una propuesta tenga verificación previa.
type apiTrunkJig struct {
	apiJig
	mu     sync.Mutex
	trunks map[string]*apiTrunk // «proyecto de jig»/tronco
	grafts []jigd.GraftInput
}

func (j *apiTrunkJig) Trunks(_ context.Context, project string) (jigd.TrunksResult, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out jigd.TrunksResult
	for key, t := range j.trunks {
		name, ours := strings.CutPrefix(key, project+"/")
		if !ours {
			continue
		}
		info := jigd.TrunkInfo{Name: name, State: "abierto", Tip: t.tip, Green: t.green,
			Origin: &jigd.Origin{Trunk: "principal", Tx: t.origin}, PendingGraft: &jigd.PendingGraft{To: "principal", Count: t.tip - 1}}
		if t.closed {
			info.State = "cerrado"
		}
		out.Trunks = append(out.Trunks, info)
	}
	return out, nil
}

func (j *apiTrunkJig) TrunkCreate(_ context.Context, project string, in jigd.TrunkCreateInput) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	var origin uint64
	if _, err := fmt.Sscanf(in.Origin, "principal@%d", &origin); err != nil {
		return &jigd.Error{Op: "trunk_create", Code: "InvalidArgument", Message: "origen mal escrito"}
	}
	if j.trunks[project+"/"+in.Name] != nil {
		return &jigd.Error{Op: "trunk_create", Code: "Conflict", Message: "el tronco ya existe"}
	}
	j.trunks[project+"/"+in.Name] = &apiTrunk{origin: origin, tip: 1, files: map[string][]byte{}}
	return nil
}

func (j *apiTrunkJig) TrunkClose(_ context.Context, project string, in jigd.TrunkCloseInput) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if t := j.trunks[project+"/"+in.Name]; t != nil {
		t.closed = true
	}
	return nil
}

func (j *apiTrunkJig) CloseRetiredTrunk(ctx context.Context, project string, in jigd.TrunkCloseInput) error {
	return j.TrunkClose(ctx, project, in)
}

func (j *apiTrunkJig) Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error) {
	j.mu.Lock()
	t := j.trunks[project+"/"+jigd.TrunkOf(ctx)]
	j.mu.Unlock()
	if t != nil {
		return jigd.LogResult{Tip: t.tip}, nil
	}
	return j.apiJig.Log(ctx, project, from, to, limit)
}

func (j *apiTrunkJig) ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if t := j.trunks[project+"/"+jigd.TrunkOf(ctx)]; t != nil {
		if b, ok := t.files[path]; ok {
			return b, jigd.CatInfo{}, nil
		}
	}
	return j.apiJig.ReadFile(ctx, project, tx, path, maxBytes)
}

func (j *apiTrunkJig) DiffAll(_ context.Context, project string, tx any) (jigd.Diff, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	spec, _ := tx.(string)
	name, _, _ := strings.Cut(spec, "@")
	var d jigd.Diff
	if t := j.trunks[project+"/"+name]; t != nil {
		for path := range t.files {
			d.Files = append(d.Files, jigd.FileDiff{Path: path, Op: "add"})
		}
	}
	d.Matching = len(d.Files)
	return d, nil
}

func (j *apiTrunkJig) Land(_ context.Context, in jigd.LandInput) (jigd.Landed, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	t := j.trunks[in.Project+"/"+in.Trunk]
	if t == nil {
		return jigd.Landed{}, &jigd.Error{Op: "land", Code: "NotFound", Message: "esta prueba solo entra en troncos cortos"}
	}
	for _, f := range in.Files {
		if f.Delete {
			delete(t.files, f.Path)
		} else {
			t.files[f.Path] = f.Content
		}
	}
	t.tip++
	return jigd.Landed{Tx: t.tip}, nil
}

func (j *apiTrunkJig) Graft(_ context.Context, in jigd.GraftInput) (jigd.Grafted, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.grafts = append(j.grafts, in)
	return jigd.Grafted{Landed: true, Tx: 2}, nil
}

func (j *apiTrunkJig) GraftRehearsal(context.Context, jigd.GraftInput) (jigd.Rehearsal, error) {
	return jigd.Rehearsal{DryRun: true, Clean: true}, nil
}

const autoBase = "/api/v1/projects/acme/abierto/proposals"

// autoAPI: beto propone en el proyecto público y en él solo contribuye; diego mantiene los dos proyectos por un rol del propio
// proyecto (así se le puede quitar).
type autoAPI struct {
	*fixture
	t     *testing.T
	jd    *apiTrunkJig
	svc   *proposals.Service
	diego store.User
	// tokens: quien mantiene (ver y unir) y quien propone.
	landTok, betoTok string
	landID           uuid.UUID
}

func newAutoAPI(t *testing.T) *autoAPI {
	t.Helper()
	f := setup(t)
	ctx := context.Background()
	jd := &apiTrunkJig{trunks: map[string]*apiTrunk{}}
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, jd, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	svc.SetCommunity(community.New(f.pool, f.q))
	svc.SetTrunkSyncInline(true)
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	a := &autoAPI{fixture: f, t: t, jd: jd, svc: svc}
	diego, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "diego", DisplayName: "Diego"})
	if err != nil {
		t.Fatal(err)
	}
	a.diego = diego
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: diego.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	a.role(f.pub, diego, "maintainer")
	a.role(f.priv, diego, "maintainer")
	raw, row, err := f.tok.Create(ctx, f.caller(diego), tokens.CreateInput{Owner: diego, Name: "unir", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}
	a.landTok, a.landID = raw, row.ID
	a.betoTok = f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	code, o, _ := f.send("POST", autoBase, a.betoTok, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`)
	if code != 201 {
		t.Fatalf("proponer: %d %v", code, o)
	}
	return a
}

func (a *autoAPI) role(p store.Project, u store.User, role string) {
	a.t.Helper()
	if err := a.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: a.org.ID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
		a.t.Fatal(err)
	}
}

func (a *autoAPI) ask(base, token string) (int, map[string]any) {
	code, o, _ := a.send("POST", base+"/1/auto-merge", token, `{"version":1,"title":"Una guía"}`)
	return code, o
}

func (a *autoAPI) mustAsk() {
	a.t.Helper()
	if code, o := a.ask(autoBase, a.landTok); code != 200 || !a.asked() {
		a.t.Fatalf("pedirla: %d %v", code, o)
	}
}

func (a *autoAPI) pr(p store.Project) proposals.Proposal {
	a.t.Helper()
	pr, err := a.svc.Get(context.Background(), p, 1)
	if err != nil {
		a.t.Fatal(err)
	}
	return pr
}

func (a *autoAPI) askedIn(p store.Project) bool {
	a.t.Helper()
	got, err := a.svc.AutoMergeOf(context.Background(), a.pr(p))
	if err != nil {
		a.t.Fatal(err)
	}
	return got != nil
}

func (a *autoAPI) asked() bool { return a.askedIn(a.pub) }

// green deja en verde la punta de todos los troncos.
func (a *autoAPI) green() {
	a.jd.mu.Lock()
	defer a.jd.mu.Unlock()
	for _, t := range a.jd.trunks {
		g := t.tip
		t.green = &g
	}
}

// run es lo que hace el trabajo de la cola, con el proyecto leído de nuevo como allí.
func (a *autoAPI) run() {
	a.t.Helper()
	ctx := context.Background()
	p, err := a.q.GetProjectByID(ctx, a.pub.ID)
	if err != nil {
		a.t.Fatal(err)
	}
	if err := a.svc.RunAutoMerge(ctx, p, "/acme/abierto", a.pr(p).ID, false); err != nil {
		a.t.Fatal(err)
	}
}

func (a *autoAPI) grafted() []jigd.GraftInput {
	a.jd.mu.Lock()
	defer a.jd.mu.Unlock()
	return append([]jigd.GraftInput(nil), a.jd.grafts...)
}

func (a *autoAPI) unmerged(why string) {
	a.t.Helper()
	if a.asked() {
		a.t.Fatalf("%s: la unión sigue pedida", why)
	}
	if pr, g := a.pr(a.pub), a.grafted(); pr.State == proposals.StateMerged || len(g) != 0 {
		a.t.Fatalf("%s: estado %s, %d injertos", why, pr.State, len(g))
	}
}

func TestUnirCuandoPaseAPIQuienPuedePedirla(t *testing.T) {
	a := newAutoAPI(t)
	if code, o := a.ask(autoBase, ""); code != 401 {
		t.Fatalf("sin sesión: %d %v", code, o)
	}
	read := a.token(t, a.diego, a.diego, authz.ProjectRead)
	if code, o := a.ask(autoBase, read); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("token de solo lectura: %d %v", code, o)
	}
	// El token deja unir, pero la cuenta solo lee. Con contribuidor ya se une: project.land lo pide ese rol (CUENTAS-Y-PERMISOS).
	rita, err := a.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "rita", DisplayName: "Rita"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: rita.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	ritaTok := a.token(t, rita, rita, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	if code, o := a.ask(autoBase, ritaTok); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("quien no puede unir: %d %v", code, o)
	}
	// El proyecto privado no tiene propuesta #1: la de otro proyecto no se alcanza desde allí.
	if code, o := a.ask("/api/v1/projects/acme/cerrado/proposals", a.landTok); code != 404 {
		t.Fatalf("propuesta de otro proyecto: %d %v", code, o)
	}
	if code, o, _ := a.send("POST", autoBase+"/1/auto-merge", a.landTok, `{}`); code != 422 || errCode(o) != "version_required" {
		t.Fatalf("sin versión: %d %v", code, o)
	}
	if code, o, _ := a.send("POST", autoBase+"/1/auto-merge", a.landTok, `{"version":2}`); code != 409 || errCode(o) != "version_changed" {
		t.Fatalf("otra versión: %d %v", code, o)
	}
	if a.asked() {
		t.Fatal("nada de lo anterior la deja pedida")
	}
	code, o := a.ask(autoBase, a.landTok)
	if code != 200 || !a.asked() {
		t.Fatalf("quien mantiene: %d %v", code, o)
	}
	got, _ := o["proposal"].(map[string]any)["auto_merge"].(map[string]any)
	if got["version"] != float64(1) || got["requested_by"] != "diego" {
		t.Fatalf("lo pedido: %v", o)
	}
}

func TestUnirCuandoPaseAPIBloqueadaOArchivado(t *testing.T) {
	t.Run("bloqueada", func(t *testing.T) {
		a := newAutoAPI(t)
		if err := a.q.BlockProjectUser(context.Background(), store.BlockProjectUserParams{ProjectID: a.pub.ID, UserID: a.diego.ID, Reason: "spam", CreatedBy: &a.ana.ID}); err != nil {
			t.Fatal(err)
		}
		if code, o := a.ask(autoBase, a.landTok); code != 422 || !strings.Contains(fmt.Sprint(o), "bloqueada") || a.asked() {
			t.Fatalf("%d %v", code, o)
		}
	})
	t.Run("archivado", func(t *testing.T) {
		a := newAutoAPI(t)
		if _, err := a.pool.Exec(context.Background(), "UPDATE projects SET archived_at = now() WHERE id = $1", a.pub.ID); err != nil {
			t.Fatal(err)
		}
		if code, o := a.ask(autoBase, a.landTok); code != 403 || errCode(o) != "project_archived" || a.asked() {
			t.Fatalf("%d %v", code, o)
		}
	})
}

func TestUnirCuandoPaseAPIUneLaVersionPedidaUnaVez(t *testing.T) {
	a := newAutoAPI(t)
	a.mustAsk()
	a.run()
	if !a.asked() || len(a.grafted()) != 0 {
		t.Fatalf("sin verde ni se une ni se quita: %v", a.grafted())
	}
	a.green()
	a.run()
	a.run()
	if g := a.grafted(); len(g) != 1 || g[0].Source != "propuesta/1@2..propuesta/1@2" || g[0].Agent != "diego" || g[0].Author != "beto" {
		t.Fatalf("la versión pedida, una vez y a nombre de quien la pidió: %+v", g)
	}
	code, o, _, _ := a.get(autoBase+"/1", a.landTok)
	if code != 200 || o["state"] != "merged" || o["auto_merge"] != nil || a.asked() {
		t.Fatalf("tras unir: %d %v", code, o)
	}
}

func TestUnirCuandoPaseAPIPierdeElPermisoAntesDelVerde(t *testing.T) {
	ctx := context.Background()
	for name, lose := range map[string]func(*autoAPI){
		// Bajarle solo el rol del proyecto no basta: el de contribuidor de la organización ya deja unir (project.land).
		"le quitan el rol": func(a *autoAPI) {
			a.role(a.pub, a.diego, "reader")
			if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: a.diego.ID, Role: "reader"}); err != nil {
				a.t.Fatal(err)
			}
		},
		"le desactivan la cuenta": func(a *autoAPI) {
			if err := a.q.SetUserDisabled(ctx, store.SetUserDisabledParams{ID: a.diego.ID, DisabledAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
				a.t.Fatal(err)
			}
		},
		"revocan el token": func(a *autoAPI) {
			if err := a.tok.Revoke(ctx, a.caller(a.diego), a.landID); err != nil {
				a.t.Fatal(err)
			}
		},
		"le bloquean en el proyecto": func(a *autoAPI) {
			if err := a.q.BlockProjectUser(ctx, store.BlockProjectUserParams{ProjectID: a.pub.ID, UserID: a.diego.ID, Reason: "spam", CreatedBy: &a.ana.ID}); err != nil {
				a.t.Fatal(err)
			}
		},
		"archivan el proyecto": func(a *autoAPI) {
			if _, err := a.pool.Exec(ctx, "UPDATE projects SET archived_at = now() WHERE id = $1", a.pub.ID); err != nil {
				a.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAutoAPI(t)
			a.mustAsk()
			lose(a)
			a.green()
			a.run()
			a.unmerged(name)
		})
	}
}

func TestUnirCuandoPaseAPISeDesactiva(t *testing.T) {
	for name, happen := range map[string]func(*autoAPI){
		"versión nueva": func(a *autoAPI) {
			if code, o, _ := a.send("POST", autoBase+"/1/versions", a.betoTok, `{"version":1,"files":[{"path":"docs/guia.md","content":"# Otra\n"}]}`); code != 200 {
				a.t.Fatalf("versión nueva: %d %v", code, o)
			}
		},
		"pasa a borrador": func(a *autoAPI) {
			if err := a.svc.MarkDraft(context.Background(), a.pub, a.fixture.beto, 1); err != nil {
				a.t.Fatal(err)
			}
		},
		"se cierra y se reabre": func(a *autoAPI) {
			for _, action := range []string{"close", "reopen"} {
				if code, o, _ := a.send("POST", autoBase+"/1/"+action, a.betoTok, `{}`); code != 200 {
					a.t.Fatalf("%s: %d %v", action, code, o)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAutoAPI(t)
			a.mustAsk()
			happen(a)
			a.green() // el verde que llegue después no la une
			a.run()
			a.unmerged(name)
		})
	}
}

func TestUnirCuandoPaseAPIQuienLaCancela(t *testing.T) {
	a := newAutoAPI(t)
	carla, err := a.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: a.org.ID, UserID: carla.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	a.role(a.pub, a.ana, "maintainer")
	other := a.token(t, carla, carla, authz.ProjectRead, authz.ProjectPropose)
	read := a.token(t, a.diego, a.diego, authz.ProjectRead)
	ana := a.token(t, a.ana, a.ana, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	a.mustAsk()
	path := autoBase + "/1/auto-merge"
	for who, c := range map[string]struct {
		token string
		code  int
	}{"sin sesión": {"", 401}, "token de solo lectura": {read, 403}, "otra que solo contribuye": {other, 422}} {
		if code, o, _ := a.send("DELETE", path, c.token, ""); code != c.code || !a.asked() {
			t.Fatalf("%s: %d %v", who, code, o)
		}
	}
	for _, c := range []struct{ who, token string }{{"quien propuso", a.betoTok}, {"otra que puede unir", ana}, {"quien la pidió", a.landTok}} {
		if !a.asked() {
			a.mustAsk()
		}
		if code, o, _ := a.send("DELETE", path, c.token, ""); code != 200 || a.asked() {
			t.Fatalf("%s: %d %v", c.who, code, o)
		}
	}
	if code, o, _ := a.send("DELETE", path, a.landTok, ""); code != 422 {
		t.Fatalf("sin nada pedido: %d %v", code, o)
	}
	a.green()
	a.run()
	a.unmerged("cancelada")
}

func TestUnirCuandoPaseAPINoRevelaNadaAQuienNoLaVe(t *testing.T) {
	a := newAutoAPI(t)
	a.mustAsk()
	// Pública: sin sesión, el detalle dice que espera, sin quién; la lista no trae la petición.
	code, o, _, _ := a.get(autoBase+"/1", "")
	got, _ := o["auto_merge"].(map[string]any)
	if code != 200 || got == nil || got["requested_by"] != nil || strings.Contains(fmt.Sprint(o), "diego") {
		t.Fatalf("detalle sin sesión: %d %v", code, o)
	}
	code, _, arr, _ := a.get(autoBase, "")
	if code != 200 || len(arr) != 1 || arr[0].(map[string]any)["auto_merge"] != nil || strings.Contains(fmt.Sprint(arr), "diego") {
		t.Fatalf("lista sin sesión: %d %v", code, arr)
	}

	// Privada: quien no la ve recibe 404 en todo, y la petición sigue.
	const private = "/api/v1/projects/acme/cerrado/proposals"
	ana := a.token(t, a.ana, a.ana, authz.ProjectRead, authz.ProjectPropose)
	if code, o, _ := a.send("POST", private, ana, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`); code != 201 {
		t.Fatalf("proponer en el privado: %d %v", code, o)
	}
	if code, o := a.ask(private, a.landTok); code != 200 || !a.askedIn(a.priv) {
		t.Fatalf("pedirla en el privado: %d %v", code, o)
	}
	for who, token := range map[string]string{"sin sesión": "", "sin acceso": a.betoTok} {
		for _, path := range []string{private, private + "/1"} {
			if code, o, _, _ := a.get(path, token); code != 404 || strings.Contains(fmt.Sprint(o), "auto_merge") {
				t.Fatalf("%s en %s: %d %v", who, path, code, o)
			}
		}
	}
	if code, o, _ := a.send("DELETE", private+"/1/auto-merge", a.betoTok, ""); code != 404 || !a.askedIn(a.priv) {
		t.Fatalf("cancelar sin verla: %d %v", code, o)
	}
}
