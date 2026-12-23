package community_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/autoria"
	"jighub/internal/community"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/tope"
)

type env struct {
	ctx  context.Context
	pool *pgxpool.Pool
	q    *store.Queries
	svc  *community.Service
	org  store.Organization
	ana  store.User
	beto store.User
	bot  store.User // agente de ana
	proj store.Project
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	e := &env{ctx: ctx, pool: pool, q: q, svc: community.New(pool, q)}
	var err error
	if e.org, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.ana, e.beto = mk("ana"), mk("beto")
	if e.bot, err = q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot-ana", DisplayName: "robot-ana", ResponsibleUserID: &e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if e.proj, err = q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "herramientas", Name: "herramientas", JigdProject: "herramientas", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	return e
}

// land es un cambio que pasó por jighub: queda en el tronco y con la cuenta de quien lo escribió, si la hay.
func (e *env) land(t *testing.T, p store.Project, tx int64, agent, human, task string, ago time.Duration) {
	t.Helper()
	e.external(t, p, tx, agent, human, task, ago)
	for _, name := range []string{agent, human} {
		if u, err := e.q.GetUserByHandle(e.ctx, name); err == nil {
			if err := autoria.Registrar(e.ctx, e.q, p.ID, uint64(tx), u.ID, uuid.Nil); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
}

// external es un cambio que entró por fuera de jighub: solo lo que declara jig.
func (e *env) external(t *testing.T, p store.Project, tx int64, agent, human, task string, ago time.Duration) {
	t.Helper()
	h := human
	err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{
		ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent, Human: &h, Motive: "cambio " + task, Task: task, Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-ago), Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) revert(t *testing.T, p store.Project, tx, of int64) {
	t.Helper()
	o := of
	if err := e.q.UpsertTrunkRecord(e.ctx, store.UpsertTrunkRecordParams{
		ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "revert", OfTx: &o, Agent: "verificador", Motive: "revertido", Task: "", Folder: "",
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) run(t *testing.T, p store.Project, ago time.Duration, ok bool, tip int64) {
	t.Helper()
	if err := e.q.RecordVerifyRun(e.ctx, store.RecordVerifyRunParams{ProjectID: p.ID, RunMs: time.Now().Add(-ago).UnixMilli(), Ok: ok, Scope: "fast", Tip: tip, DurationMs: 1000}); err != nil {
		t.Fatal(err)
	}
}

func TestStarWatchFollow(t *testing.T) {
	e := newEnv(t)
	if err := e.svc.Star(e.ctx, e.beto, e.proj); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Star(e.ctx, e.beto, e.proj); err != nil { // idempotente
		t.Fatal(err)
	}
	if n, _ := e.q.CountStars(e.ctx, e.proj.ID); n != 1 {
		t.Fatalf("estrellas = %d, quiero 1", n)
	}
	if lv, _ := e.svc.WatchLevel(e.ctx, e.beto.ID, e.proj.ID); lv != community.WatchOff {
		t.Fatalf("sin observar debe ser vacío, es %q", lv)
	}
	// Una fila de avisos sin pulsar «Observar» no cuenta como observador.
	if err := e.q.SetSubscription(e.ctx, store.SetSubscriptionParams{UserID: e.ana.ID, ProjectID: e.proj.ID, Level: "todo"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.q.CountWatchers(e.ctx, e.proj.ID); n != 0 {
		t.Fatalf("observadores = %d, quiero 0", n)
	}
	if err := e.svc.Watch(e.ctx, e.beto, e.proj, community.WatchAll); err != nil {
		t.Fatal(err)
	}
	if lv, _ := e.svc.WatchLevel(e.ctx, e.beto.ID, e.proj.ID); lv != "todo" {
		t.Fatalf("nivel = %q", lv)
	}
	if err := e.svc.Watch(e.ctx, e.beto, e.proj, community.WatchNone); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.q.CountWatchers(e.ctx, e.proj.ID); n != 0 {
		t.Fatalf("quien pidió «nada» no cuenta como observador, hay %d", n)
	}
	if err := e.svc.Watch(e.ctx, e.bot, e.proj, community.WatchAll); err == nil {
		t.Fatal("un agente no observa: consume eventos por API")
	}
	if err := e.svc.FollowUser(e.ctx, e.beto, e.bot); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.q.CountFollowersOfUser(e.ctx, &e.bot.ID); n != 1 {
		t.Fatalf("seguidores del agente = %d", n)
	}
	if err := e.q.SetUserProfileFlags(e.ctx, store.SetUserProfileFlagsParams{ID: e.beto.ID, ProfileHidden: true}); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.q.CountFollowersOfUser(e.ctx, &e.bot.ID); n != 0 {
		t.Fatalf("un seguidor oculto no se cuenta, hay %d", n)
	}
	if err := e.svc.FollowUser(e.ctx, e.beto, e.beto); !errors.Is(err, community.ErrSelf) {
		t.Fatalf("seguirse a sí mismo debe fallar, dio %v", err)
	}
}

func TestBlocksApplyToResponsibleAndAgents(t *testing.T) {
	e := newEnv(t)
	// Beto bloquea al agente de Ana: el bloqueo es el de Ana y se extiende a todos sus agentes.
	if err := e.svc.BlockUser(e.ctx, e.beto, e.bot); err != nil {
		t.Fatal(err)
	}
	if b, _ := e.svc.Blocked(e.ctx, e.beto, e.ana); !b {
		t.Fatal("bloquear al agente debe bloquear a su responsable")
	}
	if b, _ := e.svc.Blocked(e.ctx, e.bot, e.beto); !b {
		t.Fatal("el bloqueo vale en los dos sentidos")
	}
	if err := e.svc.FollowUser(e.ctx, e.ana, e.beto); !errors.Is(err, community.ErrBlocked) {
		t.Fatalf("seguir a quien te bloqueó debe fallar, dio %v", err)
	}
	// Bloqueo en un proyecto: quien lo mantiene bloquea al responsable; el agente queda bloqueado y no puede estrellar.
	if err := e.svc.BlockInProject(e.ctx, e.beto, e.proj.ID, e.ana, "spam"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Star(e.ctx, e.bot, e.proj); !errors.Is(err, community.ErrBlocked) {
		t.Fatalf("el agente de un bloqueado no puede estrellar, dio %v", err)
	}
}

func TestReportResolveMovesReputation(t *testing.T) {
	e := newEnv(t)
	rep, err := e.svc.Reputation(e.ctx, e.ana.ID)
	if err != nil || rep.Level != community.LevelNew {
		t.Fatalf("una cuenta sin historia es nueva: %+v %v", rep, err)
	}
	in := community.ReportInput{Reporter: e.beto, Kind: "discussion", TargetID: "1", Label: "Oferta", Href: "/acme/herramientas/discusiones/1",
		TargetUser: &e.bot.ID, Project: &e.proj.ID, Reason: "spam", Detail: "publicidad"}
	r, err := e.svc.Report(e.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Report(e.ctx, in); !errors.Is(err, community.ErrDuplicate) {
		t.Fatalf("reportar dos veces lo mismo debe avisar, dio %v", err)
	}
	if _, err := e.svc.Report(e.ctx, community.ReportInput{Reporter: e.bot, Kind: "user", TargetID: "x", Reason: "spam"}); err == nil {
		t.Fatal("un agente no reporta")
	}
	// Quien resuelve no puede ser la persona sancionada: resuelve beto, el responsable del agente es ana.
	if _, err := e.svc.Resolve(e.ctx, r.ID, e.beto, community.ResBlock, "reincidente"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Resolve(e.ctx, r.ID, e.beto, community.ResBlock, ""); err == nil {
		t.Fatal("un reporte resuelto no se resuelve otra vez")
	}
	// La marca cae sobre el responsable del agente, no sobre el agente.
	rep, _ = e.svc.Reputation(e.ctx, e.ana.ID)
	if rep.MarksTo >= 0 || rep.Level != community.LevelNew {
		t.Fatalf("el bloqueo debe restar y dejarla en «nuevo»: %+v", rep)
	}
	if b, _ := e.svc.BlockedInProject(e.ctx, e.proj.ID, e.bot); !b {
		t.Fatal("resolver con bloqueo bloquea al responsable (y a su agente) en el proyecto")
	}
}

func TestReputationFromTrunkFacts(t *testing.T) {
	e := newEnv(t)
	for i := int64(1); i <= 60; i++ {
		e.land(t, e.proj, i, "robot-ana", "ana", "tarea", time.Hour)
	}
	rep, err := e.svc.RecomputeReputation(e.ctx, e.ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Level != community.LevelTrusted || rep.Kept != 60 {
		t.Fatalf("60 lands que siguen deben dar confianza: %+v", rep)
	}
	for i := int64(1); i <= 30; i++ {
		e.revert(t, e.proj, 100+i, i)
	}
	rep, _ = e.svc.RecomputeReputation(e.ctx, e.ana.ID)
	if rep.Reverted != 30 || rep.Level == community.LevelTrusted {
		t.Fatalf("30 revertidos como culpable bajan el nivel: %+v", rep)
	}
	q := community.QuotasFor(rep.Level)
	if q.DiscussionsPerDay <= 0 || community.QuotasFor(community.LevelTrusted).OpenProposals != 10 || community.QuotasFor(community.LevelNew).OpenProposals != 3 {
		t.Fatalf("cupos fuera de lo decidido: %+v", q)
	}
}

func TestStatsGroupByTaskAndGreen(t *testing.T) {
	e := newEnv(t)
	for i := int64(1); i <= 4; i++ {
		e.land(t, e.proj, i, "robot-ana", "ana", "migrar", time.Duration(i)*time.Hour)
	}
	e.land(t, e.proj, 5, "robot-ana", "ana", "otra", time.Hour)
	e.revert(t, e.proj, 6, 2)
	e.run(t, e.proj, 30*time.Minute, true, 4) // verde cubre hasta @4; el @5 sigue sin verificar
	fam, _ := e.svc.Family(e.ctx, e.ana.ID)
	st, err := e.svc.Stats(e.ctx, community.Handles(fam), []uuid.UUID{e.proj.ID})
	if err != nil {
		t.Fatal(err)
	}
	if st.Lands != 5 || st.Reverted != 1 || st.Judged != 4 || st.Green != 3 {
		t.Fatalf("cifras = %+v", st)
	}
	if pct, ok := st.GreenPct(); !ok || pct != 75 {
		t.Fatalf("verde = %d%% (%v), quiero 75%%", pct, ok)
	}
	work, err := e.svc.Recent(e.ctx, community.Handles(fam), []uuid.UUID{e.proj.ID}, 30, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(work) != 2 {
		t.Fatalf("5 lands de 2 tareas deben salir como 2 filas, salieron %d", len(work))
	}
	var migrar community.Work
	for _, w := range work {
		if w.Task == "migrar" {
			migrar = w
		}
	}
	if migrar.Lands != 4 || migrar.Reverted != 1 {
		t.Fatalf("grupo migrar = %+v", migrar)
	}
	// Sin proyectos visibles no se ve nada.
	if st, _ := e.svc.Stats(e.ctx, community.Handles(fam), nil); st.Lands != 0 {
		t.Fatal("sin proyectos visibles no hay cifras")
	}
	g, err := e.svc.GreenOf(e.ctx, e.proj.ID)
	if err != nil || !g.Known || !g.OK || g.Tip != 4 || !g.HasOK {
		t.Fatalf("verde = %+v %v", g, err)
	}
}

func TestExploreRanksHealthNotVolume(t *testing.T) {
	e := newEnv(t)
	mkp := func(slug string) store.Project {
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: p.ID, Description: "d " + slug, Topics: []string{"jig", slug}, Listed: true, DiscussionsOn: true}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	sano, ruidoso, oculto := mkp("sano"), mkp("ruidoso"), mkp("oculto")
	if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: oculto.ID, Topics: []string{}, Listed: false, DiscussionsOn: true}); err != nil {
		t.Fatal(err)
	}
	// «sano»: 12 lands, todos siguen, todos en verde. «ruidoso»: 40 lands y 25 revertidos, pruebas en rojo.
	for i := int64(1); i <= 12; i++ {
		e.land(t, sano, i, "a", "ana", "t", time.Hour)
	}
	for i := 0; i < 5; i++ {
		e.run(t, sano, time.Duration(i+1)*time.Hour, true, 12)
	}
	for i := int64(1); i <= 40; i++ {
		e.land(t, ruidoso, i, "b", "beto", "t", time.Hour)
	}
	for i := int64(1); i <= 25; i++ {
		e.revert(t, ruidoso, 100+i, i)
	}
	for i := 0; i < 5; i++ {
		e.run(t, ruidoso, time.Duration(i+1)*time.Hour, i%2 == 0, 40)
	}
	e.run(t, ruidoso, time.Minute, false, 40)
	for i := 0; i < 50; i++ { // las estrellas solo desempatan
		u, _ := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "fan" + string(rune('a'+i%26)) + string(rune('a'+i/26)), DisplayName: "fan"})
		_ = e.svc.Star(e.ctx, u, ruidoso)
	}
	cards, total, err := e.svc.Explore(e.ctx, community.ExploreQuery{Sort: community.SortMoving, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(cards) != 2 {
		t.Fatalf("solo los públicos listados salen: total=%d", total)
	}
	if cards[0].Project.Slug != "sano" {
		t.Fatalf("el tronco sano debe ir primero: %s (%.2f) antes que %s (%.2f)", cards[0].Project.Slug, cards[0].Rank, cards[1].Project.Slug, cards[1].Rank)
	}
	if cards[1].Stars != 50 || cards[0].Lands != 12 {
		t.Fatalf("cuentas mal: %+v / %+v", cards[0], cards[1])
	}
	if byStars, _, _ := e.svc.Explore(e.ctx, community.ExploreQuery{Sort: community.SortStars}); byStars[0].Project.Slug != "ruidoso" {
		t.Fatal("ordenar por estrellas debe poder poner primero al ruidoso")
	}
	if cards, total, _ := e.svc.Explore(e.ctx, community.ExploreQuery{Topic: "sano"}); total != 1 || cards[0].Project.Slug != "sano" {
		t.Fatalf("filtro por tema: %d", total)
	}
	if _, total, _ := e.svc.Explore(e.ctx, community.ExploreQuery{Text: "100%"}); total != 0 {
		t.Fatal("el % del texto no debe ser comodín")
	}
	topics, _ := e.svc.Topics(e.ctx, 10)
	if len(topics) == 0 || topics[0].Topic != "jig" || topics[0].N != 2 {
		t.Fatalf("temas = %+v", topics)
	}
}

// Con la misma salud, cuarenta cambios de una persona y sus agentes no pasan por encima de dos cambios de dos personas.
func TestExploreNoSubePorVolumen(t *testing.T) {
	uno := community.Card{Lands: 40, Reviewed: 0, Runs: 1, RunsOK: 1, People: 1}
	dos := community.Card{Lands: 2, Reviewed: 0, Runs: 1, RunsOK: 1, People: 2}
	_, av, rv := community.Rank(uno)
	_, ad, rd := community.Rank(dos)
	if ad <= av || rd <= rv {
		t.Fatalf("volumen %v/%v, gente %v/%v", av, rv, ad, rd)
	}
	uno.Lands = 1
	if _, a, _ := community.Rank(uno); a != av {
		t.Fatalf("un cambio que sigue vale como cuarenta: %v y %v", a, av)
	}
}

func TestDiscussionsNumberingQuotaAndBlock(t *testing.T) {
	e := newEnv(t)
	cats, err := e.svc.Categories(e.ctx, e.proj.ID)
	if err != nil || len(cats) != len(community.DefaultCategories) {
		t.Fatalf("categorías sembradas: %d %v", len(cats), err)
	}
	if cats2, _ := e.svc.Categories(e.ctx, e.proj.ID); len(cats2) != len(cats) {
		t.Fatal("sembrar dos veces no duplica")
	}
	d1, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.beto, Category: "ideas", Title: "¿Soportar Windows?"})
	if err != nil || d1.Number != 1 {
		t.Fatalf("primera discusión: %+v %v", d1, err)
	}
	if _, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.beto, Category: "anuncios", Title: "Versión 2"}); err == nil {
		t.Fatal("los anuncios los abre quien mantiene")
	}
	d2, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.ana, Category: "anuncios", Title: "Versión 2", IsMaintainer: true})
	if err != nil || d2.Number != 2 {
		t.Fatalf("segunda: %+v %v", d2, err)
	}
	// Cupo de un «nuevo»: 3 por día, sumando a sus agentes.
	for _, who := range []store.User{e.beto, e.beto} {
		if _, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: who, Category: "general", Title: "otra más"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.beto, Category: "general", Title: "y otra"}); !errors.Is(err, community.ErrQuota) || accounts.KindOf(err) != accounts.KindRate || tope.RetryIn(err) <= 0 {
		t.Fatalf("el cuarto del día debe toparse con el cupo y decir cuándo vuelve a caber, dio %v", err)
	}
	if err := e.svc.BlockInProject(e.ctx, e.ana, e.proj.ID, e.beto, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.beto, Category: "general", Title: "bloqueado"}); !errors.Is(err, community.ErrBlocked) {
		t.Fatalf("un bloqueado no abre discusiones, dio %v", err)
	}
}

// Una copia hecha fuera de jighub de algo privado, en otra organización: privada y sin poder publicarse.
func TestAdoptSealsAPrivateCopyFromAnotherOrg(t *testing.T) {
	e := newEnv(t)
	org2, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "lucia", Name: "Lucía"})
	if err != nil {
		t.Fatal(err)
	}
	origin, err := e.q.SetProjectVisibility(e.ctx, store.SetProjectVisibilityParams{ID: e.proj.ID, Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	cp, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: org2.ID, Slug: "sacada", Name: "sacada", JigdProject: "sacada", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AdoptOrigin(e.ctx, cp, origin, 3); !errors.Is(err, community.ErrSealed) {
		t.Fatalf("adoptar: %v", err)
	}
	got, err := e.q.GetProjectByID(e.ctx, cp.ID)
	if err != nil || got.Visibility != "private" || got.OriginProjectID != nil {
		t.Fatalf("copia: %+v %v", got, err)
	}
	pending := func(name string) {
		t.Helper()
		if ok, err := e.q.IsClosePending(e.ctx, name); err != nil || !ok {
			t.Fatalf("el cierre de %s en jig no quedó apuntado: %v", name, err)
		}
	}
	pending("sacada")
	// En la misma organización consta como copia, pero baja al nivel de su original: también se apunta, aunque quien pidió la
	// página ya no espere. Lo apunta la base.
	twin, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: origin.OrgID, Slug: "gemela", Name: "gemela", JigdProject: "gemela", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(e.ctx)
	cancel()
	if err := e.svc.AdoptOrigin(gone, twin, origin, 3); err != nil {
		t.Fatalf("adoptar en casa: %v", err)
	}
	if now, err := e.q.GetProjectByID(e.ctx, twin.ID); err != nil || now.Visibility != "private" || now.OriginProjectID == nil {
		t.Fatalf("gemela: %+v %v", now, err)
	}
	pending("gemela")
	if _, err := e.q.SetProjectVisibility(e.ctx, store.SetProjectVisibilityParams{ID: cp.ID, Visibility: "public"}); err == nil {
		t.Fatal("se pudo publicar")
	}
	if err := e.svc.AdoptOrigin(e.ctx, got, origin, 3); err != nil {
		t.Fatalf("la pasada siguiente no repite el aviso: %v", err)
	}
	// Las dos bajadas constan, cada una una vez, aunque quien pidió la página ya no esperara.
	var bajadas string
	if err := e.pool.QueryRow(e.ctx, `SELECT coalesce(string_agg(resource_id, ',' ORDER BY id), '') FROM audit_events
		WHERE action = 'project.visibility' AND actor_kind = 'system' AND detail->>'después' = 'private'`).Scan(&bajadas); err != nil || bajadas != "sacada,gemela" {
		t.Fatalf("auditoría de las bajadas: %q %v", bajadas, err)
	}
}

func TestDeriveRecordsOrigin(t *testing.T) {
	e := newEnv(t)
	org2, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "lucia", Name: "Lucía"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Derive(e.ctx, community.DeriveInput{Origin: e.proj, Target: org2, Slug: "Mal Nombre", JigdProjects: nil}); err == nil {
		t.Fatal("un nombre con espacios y mayúsculas no vale")
	}
	if _, err := e.svc.Derive(e.ctx, community.DeriveInput{Origin: e.proj, Target: org2, Slug: "herramientas", JigdProjects: []string{"herramientas"}}); err == nil {
		t.Fatal("el nombre del proyecto de jig es global")
	}
	// El título del formulario no imita (D56), y se mira antes de que jig copie nada: aquí no hay con qué copiar.
	in := community.DeriveInput{Origin: e.proj, Target: org2, Slug: "disfraz", Name: "\u0430\u0440\u0456"}
	if _, err := e.svc.Fork(e.ctx, nil, in, false, "ana"); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("derivar con un título que imita: %v", err)
	}
	d, err := e.svc.Derive(e.ctx, community.DeriveInput{Origin: e.proj, Target: org2, Slug: "herramientas-lucia", Name: "Herramientas", OriginTx: 7})
	if err != nil {
		t.Fatal(err)
	}
	if d.Visibility != "private" || d.OriginProjectID == nil || *d.OriginProjectID != e.proj.ID || d.ForkState == nil || *d.ForkState != community.ForkReady || *d.OriginTx != 7 {
		t.Fatalf("derivado mal registrado: %+v", d)
	}
	// Nace privado: no se cuenta ni se lista para quien no lo alcanza.
	if n, _ := e.q.CountPublicForksOf(e.ctx, e.proj.ID); n != 0 {
		t.Fatalf("derivados públicos = %d", n)
	}
	if forks, err := e.svc.ForksAcross(e.ctx, e.proj.ID, uuid.Nil); err != nil || len(forks) != 0 {
		t.Fatalf("un derivado privado no se lista para nadie: %v %v", forks, err)
	}
	o, org, err := e.svc.Origin(e.ctx, d)
	if err != nil || o == nil || org.Slug != "acme" {
		t.Fatalf("origen: %v %v", o, err)
	}
	if _, err := e.svc.Derive(e.ctx, community.DeriveInput{Origin: e.proj, Target: org2, Slug: "herramientas-lucia"}); err == nil {
		t.Fatal("no se deriva dos veces con el mismo nombre")
	}
	// Un proyecto copiado fuera de jighub se adopta una sola vez y nunca como origen de sí mismo.
	other, _ := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: org2.ID, Slug: "copiado", Name: "copiado", JigdProject: "copiado", Visibility: "private"})
	if err := e.svc.AdoptOrigin(e.ctx, other, other, 3); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AdoptOrigin(e.ctx, other, e.proj, 3); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.q.GetProjectByID(e.ctx, other.ID); got.OriginProjectID == nil || *got.OriginProjectID != e.proj.ID || *got.OriginTx != 3 {
		t.Fatalf("origen adoptado: %+v", got)
	}
	other, _ = e.q.GetProjectByID(e.ctx, other.ID) // lo que se lee de la base ya trae el origen
	if err := e.svc.AdoptOrigin(e.ctx, other, d, 9); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.q.GetProjectByID(e.ctx, other.ID); *got.OriginProjectID != e.proj.ID {
		t.Fatal("un origen ya registrado no se pisa")
	}
}

func TestLanguagesAndTopics(t *testing.T) {
	e := newEnv(t)
	for _, f := range []struct {
		p string
		n int64
	}{{"main.go", 3000}, {"util.go", 1000}, {"web/app.ts", 1000}, {"README.md", 9000}, {"internal/x_templ.go", 50000}} {
		if _, err := e.pool.Exec(e.ctx, `INSERT INTO path_touch (project_id, path, tx, op, size) VALUES ($1, $2, 1, 'add', $3)`, e.proj.ID, f.p, f.n); err != nil {
			t.Fatal(err)
		}
	}
	langs, err := e.svc.Languages(e.ctx, e.proj.ID)
	if err != nil || len(langs) != 2 || langs[0].Name != "Go" || int(langs[0].Pct) != 80 {
		t.Fatalf("lenguajes = %+v %v", langs, err)
	}
	files, _ := e.svc.RootFiles(e.ctx, e.proj.ID)
	if files["readme.md"] != "README.md" {
		t.Fatalf("archivos de la raíz = %v", files)
	}
	got, err := community.NormalizeTopics("Jig, agentes  jig; #rust-lang")
	if err != nil || len(got) != 3 || got[2] != "rust-lang" {
		t.Fatalf("temas = %v %v", got, err)
	}
	if _, err := community.NormalizeTopics("a"); err == nil {
		t.Fatal("un tema de una letra no vale")
	}
	if _, err := community.NormalizeTopics("con ñ"); err == nil {
		t.Fatal("solo letras ASCII, números y guiones")
	}
}

func TestDetectLicenseAndCommunityFiles(t *testing.T) {
	cases := map[string]string{
		"MIT License\n\nCopyright (c) 2026 X\n\nPermission is hereby granted, free of charge, to any person obtaining a copy of this software": "MIT",
		"                                 Apache License\n                           Version 2.0, January 2004":                                "Apache-2.0",
		"GNU GENERAL PUBLIC LICENSE\nVersion 3, 29 June 2007":                                                                                  "GPL-3.0",
		"GNU AFFERO GENERAL PUBLIC LICENSE Version 3":                                                                                          "AGPL-3.0",
		"Todos los derechos reservados.":                                                                                                       "Licencia propia",
		"   \n":                                                                                                                                "",
	}
	for text, want := range cases {
		if got := community.DetectLicense(text); got != want {
			t.Errorf("DetectLicense(%.30q) = %q, quiero %q", text, got, want)
		}
	}
	found := community.FindCommunityFiles(map[string]string{"readme.md": "README.md", "docs/security.md": "docs/SECURITY.md", ".jighub/contributing.md": ".jighub/CONTRIBUTING.md"})
	got := map[string]string{}
	for _, f := range found {
		if f.Present {
			got[f.Key] = f.Path
		}
	}
	if len(got) != 3 || got["seguridad"] != "docs/SECURITY.md" || got["guia"] != ".jighub/CONTRIBUTING.md" || got["conducta"] != "" {
		t.Fatalf("archivos de comunidad = %v", got)
	}
}
