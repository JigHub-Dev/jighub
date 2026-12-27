package proposals_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

type pullEnv struct {
	ctx        context.Context
	pool       *pgxpool.Pool
	svc        *proposals.Service
	jig        *fakeJig
	orig, fork store.Project
	ana        store.User
}

// newPullEnv deja un derivado cortado en @1 y el original en @2: cambió «a» y añadió «nuevo».
func newPullEnv(t *testing.T) pullEnv {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	ensure := func(slug string) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	orig, fork := ensure("app"), ensure("app-ana")
	cut := int64(1)
	if err := q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: fork.ID, OriginProjectID: &orig.ID, OriginTx: &cut}); err != nil {
		t.Fatal(err)
	}
	fork.OriginProjectID, fork.OriginTx = &orig.ID, &cut
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	fj := newFake(t)
	fj.seed("app", map[string]string{"a": "1\n2\n3\n", "b": "x\n"})
	fj.seed("app", map[string]string{"a": "1\n2\ntres\n", "b": "x\n", "nuevo": "del original\n"})
	fj.seed("app-ana", map[string]string{"a": "1\n2\n3\n", "b": "x\n"})
	fj.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "nuevo", Op: "add"}}}
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, fj, cs, nil)
	cs.Register(svc.Kind())
	return pullEnv{ctx: ctx, pool: pool, svc: svc, jig: fj, orig: orig, fork: fork, ana: ana}
}

// request es la orden de traer @1..@2; allowed nil deja pasar siempre.
func request(allowed func() error) proposals.PullRequest {
	return proposals.PullRequest{From: 1, To: 2, Agent: "ana", Human: "ana", Motive: "Trae @1..@2 de equipo/app",
		Allowed: func(context.Context) error {
			if allowed == nil {
				return nil
			}
			return allowed()
		},
		Hold: func(context.Context, int64) (func(bool), error) { return func(bool) {}, nil },
	}
}

func (e pullEnv) synced(t *testing.T) proposals.PullState {
	t.Helper()
	st, err := e.svc.Synced(e.ctx, e.fork, e.orig)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestTraerDosVecesSoloEntraUna(t *testing.T) {
	e := newPullEnv(t)
	out, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(nil))
	if err != nil || out.Tx != 2 {
		t.Fatalf("traer: %+v %v", out, err)
	}
	if st := e.synced(t); st.Synced != 2 {
		t.Fatalf("al día: %+v", st)
	}
	_, err = e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(nil))
	if !proposals.IsUserError(err) || len(e.jig.lands) != 1 {
		t.Fatalf("repetir: %v, %d land", err, len(e.jig.lands))
	}
}

// El permiso se retira mientras se calcula: la comprobación de justo antes de entrar lo corta.
func TestTraerSeCortaSiElPermisoSeRetiraAMitad(t *testing.T) {
	e := newPullEnv(t)
	revoked := errors.New("ya no")
	calls := 0
	_, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(func() error {
		if calls++; calls > 1 {
			return revoked
		}
		return nil
	}))
	if !errors.Is(err, revoked) || len(e.jig.lands) != 0 {
		t.Fatalf("revocado: %v, %d land", err, len(e.jig.lands))
	}
	if st := e.synced(t); st.Synced != 1 {
		t.Fatalf("no debía avanzar: %+v", st)
	}
}

func TestTraerConChoqueDiceLosArchivos(t *testing.T) {
	e := newPullEnv(t)
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\nTRES\n", "b": "x\n"})
	plan, err := e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0)
	if err != nil || len(plan.Clashes) != 1 || plan.Clashes[0] != "a" || len(plan.Files) != 0 {
		t.Fatalf("ensayo: %+v %v", plan, err)
	}
	_, err = e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(nil))
	var clash *proposals.ClashError
	if !errors.As(err, &clash) || len(e.jig.lands) != 0 || !strings.Contains(err.Error(), "…/archivo/@2/RUTA") {
		t.Fatalf("choque: %v, %d land", err, len(e.jig.lands))
	}
}

// La punta del derivado se mueve entre mirar y pulsar: al pulsar se calcula otra vez contra la de ese momento.
func TestTraerCalculaContraLaPuntaDelMomento(t *testing.T) {
	e := newPullEnv(t)
	plan, err := e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0)
	if err != nil || len(plan.Clashes) != 0 {
		t.Fatalf("ensayo: %+v %v", plan, err)
	}
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\n3\n", "b": "suyo\n"})
	if _, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(nil)); err != nil || len(e.jig.lands) != 1 || e.jig.lands[0].Base != 2 {
		t.Fatalf("punta movida: %v, %+v", err, e.jig.lands)
	}
}

func TestTraerNoEntraSiLaPuntaMovidaYaChoca(t *testing.T) {
	e := newPullEnv(t)
	plan, err := e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0)
	if err != nil || len(plan.Clashes) != 0 {
		t.Fatalf("ensayo: %+v %v", plan, err)
	}
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\nTRES\n", "b": "x\n"})
	_, err = e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(nil))
	var clash *proposals.ClashError
	if !errors.As(err, &clash) || len(e.jig.lands) != 0 {
		t.Fatalf("punta movida: %v, %d land", err, len(e.jig.lands))
	}
}

// Las rutas que una propuesta rechaza tampoco entran al traer: en macOS `Jig.toml` sería el jig.toml que decide qué se
// ejecuta, y `readme.md` junto a `README.md` serían el mismo archivo.
func TestTraerNoEntraRutasQueUnaPropuestaRechaza(t *testing.T) {
	for _, bad := range []string{"Jig.toml", "readme.md"} {
		t.Run(bad, func(t *testing.T) {
			e := newPullEnv(t)
			for _, tree := range []map[string]string{e.jig.trees["app"][1], e.jig.trees["app"][2], e.jig.trees["app-ana"][1]} {
				tree["README.md"] = "léeme\n"
			}
			e.jig.trees["app"][2][bad] = "del original\n"
			e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: bad, Op: "add"}}}
			refused := func(err error) {
				t.Helper()
				if !proposals.IsUserError(err) || !strings.Contains(err.Error(), "No se puede traer") || !strings.Contains(err.Error(), bad) || strings.Contains(err.Error(), "proponer") {
					t.Fatalf("debía rechazarse sin hablar de proponer: %v", err)
				}
			}
			_, err := e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0)
			refused(err)
			_, err = e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(nil))
			refused(err)
			if len(e.jig.lands) != 0 {
				t.Fatalf("no debía entrar nada: %+v", e.jig.lands)
			}
		})
	}
}

// foreignConfig hace que el original cambie además jig.toml y lo devuelve como de otra organización.
func (e pullEnv) foreignConfig() store.Project {
	e.jig.trees["app"][2]["jig.toml"] = "[check]\ncommand = \"sh x.sh\"\n"
	e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "jig.toml", Op: "add"}}}
	o := e.orig
	o.OrgID = uuid.New()
	return o
}

func landedPaths(in jigd.LandInput) []string {
	var out []string
	for _, f := range in.Files {
		out = append(out, f.Path)
	}
	return out
}

// De otra organización, un jig.toml no entra sin pedirlo: sin [approval], su check correría sin que nadie lo aprobara. Lo demás
// entra, se dice qué quedó fuera y proponer de vuelta no lo revierte en el original.
func TestTraerDeOtraOrganizacionDejaFueraJigToml(t *testing.T) {
	e := newPullEnv(t)
	foreign := e.foreignConfig()
	if plan, err := e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0); err != nil || len(plan.Excluded) != 0 || len(plan.Files) != 2 {
		t.Fatalf("de la misma organización entra: %+v %v", plan, err)
	}
	plan, err := e.svc.PreviewPull(e.ctx, e.fork, foreign, 0)
	if err != nil || !slices.Equal(plan.Excluded, []string{"jig.toml"}) || len(plan.Files) != 1 ||
		len(plan.Config) != 1 || !strings.Contains(plan.Config[0].After, "sh x.sh") {
		t.Fatalf("ensayo: %+v %v", plan, err)
	}
	out, err := e.svc.ApplyPull(e.ctx, e.fork, foreign, request(nil))
	if err != nil || !slices.Equal(out.Excluded, []string{"jig.toml"}) || len(e.jig.lands) != 1 {
		t.Fatalf("traer: %+v %v", out, err)
	}
	if in := e.jig.lands[0]; !slices.Equal(landedPaths(in), []string{"a"}) || !strings.HasSuffix(in.Motive, "(sin jig.toml)") {
		t.Fatalf("land: %v %q", landedPaths(in), in.Motive)
	}
	if plan, err = e.svc.PreviewPull(e.ctx, e.fork, foreign, 0); err != nil || !slices.Equal(plan.Left, []string{"jig.toml"}) {
		t.Fatalf("lo que quedó fuera se sigue diciendo: %+v %v", plan, err)
	}
	e.jig.seed("app-ana", map[string]string{"a": "uno\n2\ntres\n", "b": "x\n"})
	e.jig.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}}}
	back := proposals.Input{Title: "De vuelta", Source: &proposals.SourceInput{Project: e.fork, From: 1, To: 3}}
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, back)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := e.svc.Changes(e.ctx, pr, 0)
	if err != nil || len(changes) != 1 || changes[0].Path != "a" {
		t.Fatalf("no debía tocar jig.toml del original: %+v %v", changes, err)
	}
	// Con un jig.toml propio en el derivado, el del original no se da por traído: es un choque, no un reemplazo callado.
	e.jig.seed("app-ana", map[string]string{"a": "uno\n2\ntres\n", "b": "x\n", "jig.toml": "[check]\ncommand = \"mio\"\n"})
	e.jig.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "jig.toml", Op: "add"}}}
	back.Title, back.Source.To = "Otra", 4
	if _, err := e.svc.Create(e.ctx, e.orig, e.ana, back); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "jig.toml") {
		t.Fatalf("debía chocar: %v", err)
	}
}

func TestTraerJigTomlDeOtraOrganizacionSiSeMarca(t *testing.T) {
	e := newPullEnv(t)
	foreign := e.foreignConfig()
	in := request(nil)
	in.WithConfig = true
	out, err := e.svc.ApplyPull(e.ctx, e.fork, foreign, in)
	if err != nil || len(out.Excluded) != 0 || len(e.jig.lands) != 1 || !slices.Contains(landedPaths(e.jig.lands[0]), "jig.toml") {
		t.Fatalf("marcado: %+v %v", out, err)
	}
}

// Lo excluido antes del tramo que se propone ya está en su punto de partida: no puede convertir en choque lo que sí se trajo
// dentro del tramo.
func TestProponerDeVueltaNoChocaPorUnaExclusionAnterior(t *testing.T) {
	e := newPullEnv(t)
	config := func(check, test string) string {
		return "[check]\ncommand = \"" + check + "\"\n\n# uno\n# dos\n# tres\n\n[test]\ncommand = \"" + test + "\"\n"
	}
	origin := func(a, toml string) map[string]string {
		return map[string]string{"a": a, "b": "x\n", "nuevo": "del original\n", "jig.toml": toml}
	}
	e.jig.trees["app"][1]["jig.toml"] = config("v0", "v0")
	e.jig.trees["app"][2]["jig.toml"] = config("v1", "v0")
	e.jig.trees["app-ana"][1]["jig.toml"] = config("v0", "v0")
	e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "jig.toml", Op: "modify"}}}
	foreign := e.orig
	foreign.OrgID = uuid.New()
	if _, err := e.svc.ApplyPull(e.ctx, e.fork, foreign, request(nil)); err != nil {
		t.Fatal(err)
	}
	e.jig.seed("app", origin("1\n2\ntres\n", config("v1", "v2")))
	e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "jig.toml", Op: "modify"}}}
	in := request(nil)
	in.From, in.To, in.WithConfig = 2, 3, true
	if _, err := e.svc.ApplyPull(e.ctx, e.fork, foreign, in); err != nil {
		t.Fatal(err)
	}
	e.jig.seed("app", origin("1\n2\ntres\n", config("v1", "v3")))
	e.jig.seed("app-ana", map[string]string{"a": "uno\n2\ntres\n", "b": "x\n", "jig.toml": config("v0", "v2")})
	e.jig.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "jig.toml", Op: "modify"}}}
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "De vuelta", Source: &proposals.SourceInput{Project: e.fork, From: 2, To: 4}})
	if err != nil {
		t.Fatal(err)
	}
	changes, err := e.svc.Changes(e.ctx, pr, 0)
	if err != nil || len(changes) != 1 || changes[0].Path != "a" {
		t.Fatalf("solo lo propio: %+v %v", changes, err)
	}
}

// Si solo cambia jig.toml y no se marca, no entra nada y no queda apuntado como al día.
func TestTraerSoloJigTomlSinMarcarNoQuedaAlDia(t *testing.T) {
	e := newPullEnv(t)
	foreign := e.foreignConfig()
	e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "jig.toml", Op: "add"}}}
	_, err := e.svc.ApplyPull(e.ctx, e.fork, foreign, request(nil))
	if !proposals.IsUserError(err) || len(e.jig.lands) != 0 {
		t.Fatalf("solo jig.toml: %v, %d land", err, len(e.jig.lands))
	}
	if st := e.synced(t); st.Synced != 1 {
		t.Fatalf("no debía avanzar: %+v", st)
	}
}

// Lo apuntado antes del `land` solo se quita si consta que no entró nada.
func TestTraerSoloOlvidaLoApuntadoSiConstaQueNoEntro(t *testing.T) {
	for _, c := range []struct {
		err  error
		rows int
	}{{&jigd.Error{Op: "land", Code: "InvalidArgument", Message: "no"}, 0}, {errors.New("cortado a medias"), 1}} {
		e := newPullEnv(t)
		e.jig.landErr = c.err
		if _, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(nil)); err == nil {
			t.Fatal("debía fallar")
		}
		rows, err := store.New(e.pool).ListUpstreamContributorsByTx(e.ctx, store.ListUpstreamContributorsByTxParams{ProjectID: e.fork.ID, Tx: 2, Motive: request(nil).Motive})
		if err != nil || len(rows) != c.rows {
			t.Errorf("%v: %d filas, %v", c.err, len(rows), err)
		}
	}
}

// Retenido por una zona: no cuenta como traído hasta que entra, y quien escribió lo del original no lo aprueba.
func TestTraerRetenidoPorUnaZona(t *testing.T) {
	e := newPullEnv(t)
	e.jig.records = map[string][]jigd.Record{"app": {{Tx: 2, Agent: "autor-del-original"}}}
	e.jig.holdBy = "A1"
	out, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(nil))
	if err != nil || out.Approval != "A1" {
		t.Fatalf("retenido: %+v %v", out, err)
	}
	if st := e.synced(t); st.Synced != 1 || st.Waiting != "A1" {
		t.Fatalf("esperando: %+v", st)
	}
	rows, err := store.New(e.pool).ListProposalContributors(e.ctx, store.ListProposalContributorsParams{ProjectID: e.fork.ID, Approval: "A1", Numbers: []int32{}})
	if err != nil || len(rows) != 1 || len(rows[0].Contributors) == 0 {
		t.Fatalf("quienes pusieron algo: %+v %v", rows, err)
	}
	// Aprobado y sin apuntar aún su @N, ya consta por el motivo quién puso algo.
	byTx, err := store.New(e.pool).ListUpstreamContributorsByTx(e.ctx, store.ListUpstreamContributorsByTxParams{ProjectID: e.fork.ID, Tx: 2, Motive: request(nil).Motive})
	if err != nil || len(byTx) != 1 || len(byTx[0]) == 0 {
		t.Fatalf("sin @N apuntado: %+v %v", byTx, err)
	}
	tx := uint64(2)
	e.jig.approvals["A1"] = jigd.Approval{ID: "A1", State: "landed", Tx: &tx}
	if st := e.synced(t); st.Synced != 2 || st.Waiting != "" {
		t.Fatalf("aprobado: %+v", st)
	}
}

// Lo traído son cientos de archivos, más de los que admite una propuesta: proponer de vuelta, sin decir desde dónde, lleva solo
// lo propio de antes y de después de traer, y no los cuenta para el tope.
func TestProponerDeVueltaTrasTraerCientosDeArchivos(t *testing.T) {
	e := newPullEnv(t)
	tree := map[string]string{"a": "1\n2\ntres\n", "b": "x\n", "nuevo": "del original\n"}
	batch := func(dir string) []jigd.FileDiff {
		var out []jigd.FileDiff
		for i := range 150 {
			path := dir + "/" + strconv.Itoa(i)
			tree[path] = dir + "\n"
			out = append(out, jigd.FileDiff{Path: path, Op: "add"})
		}
		e.jig.seed("app", tree)
		return out
	}
	first := append([]jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "nuevo", Op: "add"}}, batch("uno")...) // @3
	second := batch("dos")                                                                                   // @4
	e.jig.seed("app-ana", map[string]string{"a": "uno\n2\n3\n", "b": "x\n"})                                 // propio, antes de traer
	e.jig.diffs["app"] = jigd.Diff{Files: first}
	in := request(nil)
	in.To = 3
	if _, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, in); err != nil {
		t.Fatal(err)
	}
	e.jig.diffs["app"] = jigd.Diff{Files: second}
	in = request(nil)
	in.From, in.To = 3, 4
	if _, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, in); err != nil {
		t.Fatal(err)
	}
	after := maps.Clone(e.jig.trees["app-ana"][e.jig.tips["app-ana"]])
	after["mio"] = "mío\n" // propio, después de traer
	e.jig.seed("app-ana", after)
	mine := append(append([]jigd.FileDiff{{Path: "mio", Op: "add"}}, first...), second...)
	e.jig.diffs["app-ana"] = jigd.Diff{Files: mine}
	src, err := e.svc.ResolveSource(e.ctx, e.orig, e.ana, proposals.SourceAsk{Project: e.fork}, nil)
	if err != nil || src.From != 1 {
		t.Fatalf("desde el corte: %+v %v", src, err)
	}
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "De vuelta", Source: src})
	if err != nil {
		t.Fatal(err)
	}
	got := hashes(t, e, pr)
	if len(got) != 2 || got["a"] != proposals.ContentHash([]byte("uno\n2\ntres\n")) || got["mio"] != proposals.ContentHash([]byte("mío\n")) {
		t.Fatalf("solo lo propio: %v", got)
	}
}

// El original avanza sobre lo mismo que propone la copia: a quien puede traer se le dice; a los demás, nada.
func TestAvisaSiElOriginalAvanzoYChoca(t *testing.T) {
	e := newPullEnv(t)
	e.jig.seed("app-ana", map[string]string{"a": "1\n2\n3\n", "b": "mío\n"})
	e.jig.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "b", Op: "modify"}}}
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "De vuelta", Source: &proposals.SourceInput{Project: e.fork, From: 1, To: 2}})
	if err != nil {
		t.Fatal(err)
	}
	e.jig.seed("app", map[string]string{"a": "1\n2\ntres\n", "b": "suyo\n", "nuevo": "del original\n"})
	checks, err := e.svc.Checks(e.ctx, e.orig, pr)
	if err != nil {
		t.Fatal(err)
	}
	all := func(context.Context, authz.Action, store.Project) bool { return true }
	m := e.svc.OriginMoved(e.ctx, e.orig, pr, checks, all)
	if m == nil || m.Path() != "equipo/app-ana" || m.Behind != 2 || !slices.Equal(m.Paths, []string{"b"}) {
		t.Fatalf("aviso: %+v (comprobaciones %+v)", m, checks)
	}
	noWrite := func(_ context.Context, act authz.Action, _ store.Project) bool { return act == authz.ProjectRead }
	if m := e.svc.OriginMoved(e.ctx, e.orig, pr, checks, noWrite); m != nil {
		t.Fatalf("sin poder traer no se dice nada: %+v", m)
	}
}

// Proponer de vuelta después de traer: solo va lo propio, aunque el original haya vuelto a cambiar lo que se trajo.
func TestProponerDeVueltaNoIncluyeLoTraido(t *testing.T) {
	e := newPullEnv(t)
	if _, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, request(nil)); err != nil {
		t.Fatal(err)
	}
	e.jig.seed("app-ana", map[string]string{"a": "uno\n2\ntres\n", "b": "x\n", "nuevo": "del original\n"})
	e.jig.seed("app", map[string]string{"a": "1\n2\ntres\n", "b": "x\n", "nuevo": "cambiado después\n"})
	e.jig.diffs["app-ana"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "nuevo", Op: "add"}}}
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "De vuelta", Source: &proposals.SourceInput{Project: e.fork, From: 1, To: 3}})
	if err != nil {
		t.Fatal(err)
	}
	changes, err := e.svc.Changes(e.ctx, pr, 0)
	if err != nil || len(changes) != 1 || changes[0].Path != "a" {
		t.Fatalf("solo lo propio: %+v %v", changes, err)
	}
}

// Repartida, la propuesta que traía el original no lo da por traído con una sola de sus partes: hacen falta todas, y las partes
// siguen diciendo de dónde vienen.
func TestAlDiaDeUnaRepartidaEsperaATodasLasPartes(t *testing.T) {
	e := newPullEnv(t)
	e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "nuevo", Op: "add"}}}
	pr, err := e.svc.Create(e.ctx, e.fork, e.ana, proposals.Input{Title: "Del original", Source: &proposals.SourceInput{Project: e.orig, From: 1, To: 2}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Split(e.ctx, e.fork, e.ana, pr.Number, proposals.SplitInput{Version: 1,
		Groups: []proposals.SplitGroup{{Title: "Solo nuevo", Paths: []string{"nuevo"}}}})
	if err != nil {
		t.Fatal(err)
	}
	part := res.Into[0]
	if part.Source == nil || part.Source.ProjectID != e.orig.ID || part.Source.To != 2 || !part.SplitPart || !res.Original.SplitPart {
		t.Fatalf("origen de las partes: %+v %+v", part, res.Original)
	}
	if _, err := e.svc.Merge(e.ctx, e.fork, "/equipo/app-ana", e.ana, part.Number, 1); err != nil {
		t.Fatal(err)
	}
	if st := e.synced(t); st.Synced != 1 {
		t.Fatalf("con una parte no está traído: %+v", st)
	}
	if _, err := e.svc.Merge(e.ctx, e.fork, "/equipo/app-ana", e.ana, pr.Number, res.Original.Rev); err != nil {
		t.Fatal(err)
	}
	if st := e.synced(t); st.Synced != 2 {
		t.Fatalf("con todas sí: %+v", st)
	}
}

// Traer a un derivado que lee alguien sin acceso al original pide confirmar las claves nuevas; si nadie ve más, nada.
func TestTraerPideConfirmarClavesSiLoVeMasGente(t *testing.T) {
	e := newPullEnv(t)
	q := store.New(e.pool)
	key := "AKIA" + "Q7RXM2PL9KD4WZTN"
	e.jig.seed("app", map[string]string{"a": "1\n2\ntres\n", "b": "x\n", "nuevo": "k = \"" + key + "\"\n"})
	e.jig.diffs["app"] = jigd.Diff{Files: []jigd.FileDiff{{Path: "a", Op: "modify"}, {Path: "nuevo", Op: "add"}}}
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET visibility = 'private'`); err != nil {
		t.Fatal(err)
	}
	e.orig.Visibility, e.fork.Visibility = authz.VisPrivate, authz.VisPrivate
	luis, err := q.CreateUser(e.ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.fork.OrgID, ProjectID: e.fork.ID, UserID: &luis.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	plan, err := e.svc.PreviewPull(e.ctx, e.fork, e.orig, 0)
	if err != nil {
		t.Fatal(err)
	}
	in := request(nil)
	in.To = plan.To
	_, err = e.svc.ApplyPull(e.ctx, e.fork, e.orig, in)
	var stop *claves.Stop
	if !errors.As(err, &stop) || len(e.jig.lands) != 0 {
		t.Fatalf("sin confirmar: %v", err)
	}
	if !strings.Contains(err.Error(), "nuevo, línea 1") || strings.Contains(err.Error(), key) {
		t.Errorf("aviso: %v", err)
	}
	in.AllowSecrets = stop.Paths()
	out, err := e.svc.ApplyPull(e.ctx, e.fork, e.orig, in)
	if err != nil || out.Confirmed == nil || len(e.jig.lands) != 1 {
		t.Fatalf("confirmado: %+v %v", out, err)
	}
}

// Subir otra versión desde el derivado no borra lo que se cambió en la propuesta (una sugerencia aplicada, una edición); si
// choca con lo nuevo del derivado, no se sube nada y se dice dónde.
func TestOtraVersionDesdeElDerivadoConservaLoCambiadoEnLaPropuesta(t *testing.T) {
	e := newPullEnv(t)
	n := 1
	fork := func(files map[string]string) {
		t.Helper()
		n++
		e.jig.seed("app-ana", files)
		var diff []jigd.FileDiff
		for path := range files {
			diff = append(diff, jigd.FileDiff{Path: path, Op: "modify"})
		}
		slices.SortFunc(diff, func(a, b jigd.FileDiff) int { return strings.Compare(a.Path, b.Path) })
		e.jig.diffs["app-ana"] = jigd.Diff{Files: diff}
	}
	from := func() *proposals.SourceInput {
		return &proposals.SourceInput{Project: e.fork, From: 1, To: uint64(n)}
	}
	fork(map[string]string{"a": "1\n2\n3\n", "b": "mío\n"})
	pr, err := e.svc.Create(e.ctx, e.orig, e.ana, proposals.Input{Title: "De vuelta", Source: from()})
	if err != nil {
		t.Fatal(err)
	}
	update := func(in proposals.Input) error {
		out, err := e.svc.AddRevision(e.ctx, e.orig, e.ana, pr.Number, in)
		if err == nil {
			pr = out
		}
		return err
	}
	const fixed = "corregido en la propuesta\n"
	if err := update(proposals.Input{BaseTx: pr.BaseTx, Files: []proposals.FileInput{{Path: "b", Content: []byte(fixed)}}}); err != nil {
		t.Fatal(err)
	}
	// Dos veces seguidas: la segunda parte de una versión que ya traía lo conservado.
	for _, extra := range []string{"c", "d"} {
		files := map[string]string{"a": "1\n2\n3\n", "b": "mío\n", "c": "otro\n"}
		files[extra] = "otro\n"
		fork(files)
		if err := update(proposals.Input{Source: from()}); err != nil {
			t.Fatal(err)
		}
		got := hashes(t, e, pr)
		if got["b"] != proposals.ContentHash([]byte(fixed)) || got[extra] != proposals.ContentHash([]byte("otro\n")) {
			t.Fatalf("tras subir %s: %v", extra, got)
		}
	}
	fork(map[string]string{"a": "1\n2\n3\n", "b": "otra cosa\n"})
	rev := pr.Rev
	if err := update(proposals.Input{Source: from()}); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "chocan") || pr.Rev != rev {
		t.Fatalf("debía chocar en b: %v", err)
	}
	// Con lo de la propuesta llevado al derivado, entra.
	fork(map[string]string{"a": "1\n2\n3\n", "b": fixed})
	if err := update(proposals.Input{Source: from()}); err != nil {
		t.Fatal(err)
	}
	if got := hashes(t, e, pr); got["b"] != proposals.ContentHash([]byte(fixed)) {
		t.Fatalf("con lo llevado al derivado: %v", got)
	}
}
