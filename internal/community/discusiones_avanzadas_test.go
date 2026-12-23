package community_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

func (e *env) openDisc(t *testing.T, author store.User, cat, title string, options ...string) store.Discussion {
	t.Helper()
	d, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: author, Category: cat, Title: title, IsMaintainer: author.ID == e.ana.ID, PollOptions: options})
	if err != nil {
		t.Fatalf("abrir %q: %v", title, err)
	}
	return d
}

func (e *env) discOf(t *testing.T, n int32) store.Discussion {
	t.Helper()
	d, err := e.q.GetDiscussion(e.ctx, store.GetDiscussionParams{ProjectID: e.proj.ID, Number: n})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (e *env) reply(t *testing.T, d store.Discussion, by store.User, body string) store.ConvComment {
	t.Helper()
	c, err := e.q.InsertComment(e.ctx, store.InsertCommentParams{ProjectID: d.ProjectID, SubjectKind: "discussion", SubjectKey: strconv.Itoa(int(d.Number)),
		Role: "comment", AuthorKind: "user", AuthorID: &by.ID, AuthorName: by.Handle, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDiscussionVotesOnePerPersonAndNoAgents(t *testing.T) {
	e := newEnv(t)
	d := e.openDisc(t, e.beto, "ideas", "¿Soportar Windows?")
	other := e.openDisc(t, e.ana, "general", "Otra cosa")
	cm := e.reply(t, d, e.ana, "Sí, con WSL primero.")
	foreign := e.reply(t, other, e.ana, "Esto es de otra discusión.")

	counts := func(d store.Discussion) map[uuid.UUID]int {
		v, err := e.svc.VotesOf(e.ctx, d, &e.ana.ID)
		if err != nil {
			t.Fatal(err)
		}
		return v.Counts
	}
	for i := 0; i < 2; i++ { // votar dos veces es votar una
		if err := e.svc.VoteDiscussion(e.ctx, e.ana, d, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.VoteDiscussion(e.ctx, e.beto, d, true); err != nil {
		t.Fatal(err)
	}
	if got := counts(d)[d.ID]; got != 2 {
		t.Fatalf("votos a la discusión = %d, quería 2", got)
	}
	v, _ := e.svc.VotesOf(e.ctx, d, &e.ana.ID)
	if !v.Mine[d.ID] || v.Mine[cm.ID] {
		t.Errorf("mis votos = %v", v.Mine)
	}
	if err := e.svc.VoteDiscussion(e.ctx, e.beto, d, false); err != nil {
		t.Fatal(err)
	}
	if got := counts(d)[d.ID]; got != 1 {
		t.Fatalf("tras quitar un voto = %d, quería 1", got)
	}

	// Un agente no vota, ni a la discusión ni a una respuesta; tampoco lo hace su responsable por él.
	if err := e.svc.VoteDiscussion(e.ctx, e.bot, d, true); !errors.Is(err, community.ErrAgentVote) {
		t.Fatalf("un agente no vota, dio %v", err)
	}
	if err := e.svc.VoteComment(e.ctx, e.bot, d, cm.ID, true); !errors.Is(err, community.ErrAgentVote) {
		t.Fatalf("un agente no vota una respuesta, dio %v", err)
	}

	// Respuestas: solo las de esta discusión.
	if err := e.svc.VoteComment(e.ctx, e.beto, d, cm.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := counts(d)[cm.ID]; got != 1 {
		t.Fatalf("votos a la respuesta = %d", got)
	}
	for name, id := range map[string]uuid.UUID{"de otra discusión": foreign.ID, "inexistente": uuid.New(), "la propia discusión": d.ID} {
		if err := e.svc.VoteComment(e.ctx, e.beto, d, id, true); !errors.Is(err, community.ErrNotInThread) {
			t.Errorf("votar un comentario %s debe rechazarse, dio %v", name, err)
		}
	}

	// Bloqueada: no admite votos nuevos, pero quitar el propio sigue valiendo.
	if err := e.q.SetDiscussionLocked(e.ctx, store.SetDiscussionLockedParams{ProjectID: e.proj.ID, Number: d.Number, Locked: true}); err != nil {
		t.Fatal(err)
	}
	locked := e.discOf(t, d.Number)
	if err := e.svc.VoteDiscussion(e.ctx, e.beto, locked, true); !errors.Is(err, community.ErrVoteLocked) {
		t.Fatalf("una discusión bloqueada no admite votos, dio %v", err)
	}
	if err := e.svc.VoteDiscussion(e.ctx, e.ana, locked, false); err != nil {
		t.Fatal(err)
	}
	if got := counts(d)[d.ID]; got != 0 {
		t.Fatalf("quitar el voto en una bloqueada = %d", got)
	}

	// Bloqueo de proyecto: quien está bloqueado no vota.
	if err := e.svc.BlockInProject(e.ctx, e.ana, e.proj.ID, e.beto, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.VoteDiscussion(e.ctx, e.beto, other, true); !errors.Is(err, community.ErrBlocked) {
		t.Fatalf("un bloqueado no vota, dio %v", err)
	}
}

func TestPollOptionsAndVotes(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("x", 101)
	for name, opts := range map[string][]string{
		"una sola opción":        {"Solo esta"},
		"nueve opciones":         {"a", "b", "c", "d", "e", "f", "g", "h", "i"},
		"repetidas":              {"Sí", " sí "},
		"opción demasiado larga": {"ok", long},
	} {
		_, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.ana, Category: "ideas", Title: "Encuesta mala", IsMaintainer: true, PollOptions: opts})
		if err == nil || !community.IsUser(err) {
			t.Errorf("%s: debe rechazarse con un mensaje para la persona, dio %v", name, err)
		}
	}
	// La categoría de encuestas no se abre sin opciones; otra sí, y entonces no es encuesta.
	if _, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.ana, Category: community.PollCategorySlug, Title: "Sin opciones", IsMaintainer: true}); err == nil {
		t.Error("una discusión de Encuestas sin opciones no se abre")
	}
	plain := e.openDisc(t, e.ana, "ideas", "Una idea")
	if plain.Poll {
		t.Error("sin opciones no es encuesta")
	}
	if err := e.svc.VotePoll(e.ctx, e.beto, plain, uuid.New()); !errors.Is(err, community.ErrNotAPoll) {
		t.Errorf("votar donde no hay encuesta, dio %v", err)
	}

	d := e.openDisc(t, e.ana, community.PollCategorySlug, "¿Qué sistema primero?", " Linux ", "", "macOS", "Windows")
	if !d.Poll {
		t.Fatal("con opciones es encuesta")
	}
	d = e.discOf(t, d.Number)
	p, err := e.svc.PollOf(e.ctx, d, &e.ana.ID)
	if err != nil || len(p.Options) != 3 || p.Options[0].Label != "Linux" || p.Options[1].Label != "macOS" || p.Options[2].Label != "Windows" || p.Total != 0 {
		t.Fatalf("encuesta recién abierta: %+v %v", p, err)
	}
	linux, mac := p.Options[0].ID, p.Options[1].ID

	// Un voto por persona: votar otra opción cambia el voto, no lo suma.
	if err := e.svc.VotePoll(e.ctx, e.ana, d, linux); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.VotePoll(e.ctx, e.ana, d, mac); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.VotePoll(e.ctx, e.beto, d, mac); err != nil {
		t.Fatal(err)
	}
	p, _ = e.svc.PollOf(e.ctx, d, &e.ana.ID)
	if p.Total != 2 || p.Options[0].Votes != 0 || p.Options[1].Votes != 2 || p.Options[1].Percent != 100 || !p.Options[1].Mine || !p.Options[1].Leads || !p.Voted {
		t.Fatalf("resultados tras votar: %+v", p)
	}
	if err := e.svc.VotePoll(e.ctx, e.bot, d, linux); !errors.Is(err, community.ErrAgentVote) {
		t.Errorf("un agente no vota en la encuesta, dio %v", err)
	}
	if err := e.svc.UnvotePoll(e.ctx, e.bot, d); !errors.Is(err, community.ErrAgentVote) {
		t.Errorf("un agente no quita votos, dio %v", err)
	}
	if err := e.svc.VotePoll(e.ctx, e.beto, d, uuid.New()); err == nil || !community.IsUser(err) {
		t.Errorf("una opción ajena debe rechazarse, dio %v", err)
	}
	if err := e.svc.UnvotePoll(e.ctx, e.ana, d); err != nil {
		t.Fatal(err)
	}
	p, _ = e.svc.PollOf(e.ctx, d, &e.ana.ID)
	if p.Total != 1 || p.Voted {
		t.Fatalf("tras quitar el voto: %+v", p)
	}

	// Cerrada: ni votos nuevos ni cambios, y los resultados quedan.
	if err := e.svc.SetPollClosed(e.ctx, d, true); err != nil {
		t.Fatal(err)
	}
	closed := e.discOf(t, d.Number)
	if err := e.svc.VotePoll(e.ctx, e.ana, closed, linux); !errors.Is(err, community.ErrPollClosed) {
		t.Errorf("encuesta cerrada, dio %v", err)
	}
	if err := e.svc.UnvotePoll(e.ctx, e.beto, closed); !errors.Is(err, community.ErrPollClosed) {
		t.Errorf("encuesta cerrada no quita votos, dio %v", err)
	}
	if p, _ = e.svc.PollOf(e.ctx, closed, nil); !p.Closed || p.Total != 1 {
		t.Errorf("cerrada conserva resultados: %+v", p)
	}
	if err := e.svc.SetPollClosed(e.ctx, closed, false); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.VotePoll(e.ctx, e.ana, e.discOf(t, d.Number), linux); err != nil {
		t.Errorf("reabierta admite votos: %v", err)
	}
}

func TestConvertToIssueOnceAndAtomic(t *testing.T) {
	e := newEnv(t)
	d := e.openDisc(t, e.beto, "ideas", "Falta un modo offline")
	calls := 0
	n, err := e.svc.ConvertToIssue(e.ctx, e.proj.ID, d.Number, func(ctx context.Context, got store.Discussion, claim func(context.Context, store.Querier, int32) error) (int32, error) {
		calls++
		if got.Title != d.Title {
			t.Errorf("create recibe la discusión: %q", got.Title)
		}
		return 7, claim(ctx, e.q, 7)
	})
	if err != nil || n != 7 || calls != 1 {
		t.Fatalf("convertir: %d %v (llamadas %d)", n, err, calls)
	}
	after := e.discOf(t, d.Number)
	if after.ConvertedIssue == nil || *after.ConvertedIssue != 7 || after.State != "cerrada" {
		t.Fatalf("la discusión queda cerrada y enlazada: %+v", after)
	}
	if _, err := e.svc.ConvertToIssue(e.ctx, e.proj.ID, d.Number, func(context.Context, store.Discussion, func(context.Context, store.Querier, int32) error) (int32, error) {
		calls++
		return 8, nil
	}); err == nil || !community.IsUser(err) || calls != 1 {
		t.Fatalf("convertir otra vez debe rechazarse sin abrir otro issue: %v (llamadas %d)", err, calls)
	}

	// Si abrir el issue falla, la discusión no cambia.
	d2 := e.openDisc(t, e.ana, "ideas", "Otra idea")
	boom := errors.New("sin base")
	if _, err := e.svc.ConvertToIssue(e.ctx, e.proj.ID, d2.Number, func(context.Context, store.Discussion, func(context.Context, store.Querier, int32) error) (int32, error) {
		return 0, boom
	}); !errors.Is(err, boom) {
		t.Fatalf("el error de create se devuelve tal cual: %v", err)
	}
	if got := e.discOf(t, d2.Number); got.ConvertedIssue != nil || got.State != "abierta" {
		t.Fatalf("un fallo no deja la discusión a medias: %+v", got)
	}
	if _, err := e.svc.ConvertToIssue(e.ctx, e.proj.ID, 99, func(context.Context, store.Discussion, func(context.Context, store.Querier, int32) error) (int32, error) {
		return 1, nil
	}); !errors.Is(err, community.ErrNotFound) {
		t.Errorf("discusión que no existe, dio %v", err)
	}
}

// Dos réplicas convierten la misma discusión a la vez: las dos pasan la primera lectura antes de crear y solo queda un issue.
func TestDosReplicasNoCreanDosIssues(t *testing.T) {
	e := newEnv(t)
	d := e.openDisc(t, e.beto, "ideas", "Falta un modo offline")
	var read, done sync.WaitGroup
	read.Add(2)
	errs := make([]error, 2)
	for i := range errs {
		cs := conv.New(e.pool, e.q)
		svc, is := community.New(e.pool, e.q), issues.New(e.pool, e.q, cs, labels.New(e.q, cs))
		done.Add(1)
		go func() {
			defer done.Done()
			_, errs[i] = svc.ConvertToIssue(e.ctx, e.proj.ID, d.Number, func(ctx context.Context, d store.Discussion, claim func(context.Context, store.Querier, int32) error) (int32, error) {
				read.Done()
				read.Wait()
				out, err := is.Create(ctx, conv.Project{ID: e.proj.ID}, conv.User(e.ana.ID, e.ana.Handle), issues.CreateInput{Title: d.Title,
					InTx: func(ctx context.Context, q store.Querier, n int) error { return claim(ctx, q, int32(n)) }})
				return int32(out.Number), err
			})
		}()
	}
	done.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("una convierte y la otra no: %v / %v", errs[0], errs[1])
	}
	if lost := errors.Join(errs...); !community.IsUser(lost) {
		t.Errorf("quien pierde recibe el motivo: %v", lost)
	}
	var n int
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM issues WHERE project_id = $1", e.proj.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("issues: %d %v", n, err)
	}
}

// Una categoría propia con formato encuesta solo admite discusiones con opciones, al abrir y al cambiar de categoría.
func TestCategoriaConFormatoEncuesta(t *testing.T) {
	e := newEnv(t)
	c, err := e.svc.CreateCategory(e.ctx, e.proj.ID, "Votaciones", "Lo que se decide votando.", community.CatPoll)
	if err != nil || c.Kind != community.CatPoll || !community.RequiresPoll(c) {
		t.Fatalf("crear: %+v %v", c, err)
	}
	if _, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.ana, Category: c.Slug, Title: "Sin opciones", IsMaintainer: true}); err == nil || !community.IsUser(err) {
		t.Fatalf("sin opciones debe rechazarse, dio %v", err)
	}
	if d := e.openDisc(t, e.ana, c.Slug, "Con opciones", "Sí", "No"); !d.Poll {
		t.Fatal("la discusión no quedó como encuesta")
	}
	suelta := e.openDisc(t, e.ana, "general", "Charla suelta")
	if _, _, err := e.svc.ChangeCategory(e.ctx, e.proj.ID, suelta.Number, c.Slug, true); err == nil || !community.IsUser(err) {
		t.Fatalf("una sin opciones no entra en una categoría de encuestas, dio %v", err)
	}
}

func TestEditableCategories(t *testing.T) {
	e := newEnv(t)
	pid := e.proj.ID
	cats, err := e.svc.Categories(e.ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if !community.IsDefaultCategory("general") || community.IsDefaultCategory("diseno-y-ux") {
		t.Fatal("IsDefaultCategory")
	}

	// Crear: slug sin acentos, único aunque el nombre se parezca; el nombre no se repite.
	c, err := e.svc.CreateCategory(e.ctx, pid, "  Diseño y UX ", "Pantallas y flujos", community.CatGeneral)
	if err != nil || c.Slug != "diseno-y-ux" || c.Name != "Diseño y UX" || int(c.Position) != len(cats) {
		t.Fatalf("crear: %+v %v", c, err)
	}
	if _, err := e.svc.CreateCategory(e.ctx, pid, "diseño y ux", "", community.CatGeneral); err == nil {
		t.Error("el nombre no se repite (sin distinguir mayúsculas)")
	}
	c2, err := e.svc.CreateCategory(e.ctx, pid, "Diseno y UX!", "", community.CatQuestion)
	if err != nil || c2.Slug != "diseno-y-ux-2" || c2.Kind != community.CatQuestion {
		t.Fatalf("slug repetido lleva sufijo: %+v %v", c2, err)
	}
	for name, args := range map[string][3]string{
		"nombre vacío":     {"  ", "", community.CatGeneral},
		"sin letras":       {"¡¡¡", "", community.CatGeneral},
		"tipo desconocido": {"Raro", "", "otro"},
	} {
		if _, err := e.svc.CreateCategory(e.ctx, pid, args[0], args[1], args[2]); err == nil || !community.IsUser(err) {
			t.Errorf("%s: debe rechazarse con un mensaje, dio %v", name, err)
		}
	}

	// Renombrar: el slug no cambia; no se puede tomar el nombre de otra.
	if err := e.svc.RenameCategory(e.ctx, pid, "general", "Todo lo demás", "Lo que no cabe en otro lado."); err != nil {
		t.Fatal(err)
	}
	if g, err := e.q.GetDiscussionCategory(e.ctx, store.GetDiscussionCategoryParams{ProjectID: pid, Slug: "general"}); err != nil || g.Name != "Todo lo demás" {
		t.Fatalf("renombrar: %+v %v", g, err)
	}
	if err := e.svc.RenameCategory(e.ctx, pid, "general", "ideas", ""); err == nil {
		t.Error("no se puede tomar el nombre de otra categoría")
	}
	if err := e.svc.RenameCategory(e.ctx, pid, "no-existe", "Algo", ""); !errors.Is(err, community.ErrNotFound) {
		t.Errorf("renombrar lo que no existe, dio %v", err)
	}

	// Ordenar: subir intercambia con la de arriba; en el borde no hace nada.
	order := func() []string {
		cs, err := e.svc.Categories(e.ctx, pid)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range cs {
			out = append(out, c.Slug)
		}
		return out
	}
	before := order()
	if err := e.svc.MoveCategory(e.ctx, pid, "diseno-y-ux-2", -1); err != nil {
		t.Fatal(err)
	}
	after := order()
	n := len(before)
	if after[n-1] != before[n-2] || after[n-2] != before[n-1] {
		t.Fatalf("subir: antes %v, después %v", before, after)
	}
	if err := e.svc.MoveCategory(e.ctx, pid, after[0], -1); err != nil {
		t.Fatal(err)
	}
	if again := order(); again[0] != after[0] {
		t.Errorf("subir la primera no cambia nada: %v", again)
	}
	if err := e.svc.MoveCategory(e.ctx, pid, after[n-1], 1); err != nil {
		t.Fatal(err)
	}

	// Archivar: no admite discusiones nuevas, restaurar vuelve a admitirlas, y queda siempre una activa.
	if err := e.svc.ArchiveCategory(e.ctx, pid, "ideas", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.ana, Category: "ideas", Title: "En archivada", IsMaintainer: true}); err == nil {
		t.Error("una categoría archivada no admite discusiones nuevas")
	}
	if err := e.svc.ArchiveCategory(e.ctx, pid, "ideas", false); err != nil {
		t.Fatal(err)
	}
	e.openDisc(t, e.ana, "ideas", "En restaurada")
	all, _ := e.svc.Categories(e.ctx, pid)
	for _, c := range all {
		if c.Slug == "general" {
			continue
		}
		if err := e.svc.ArchiveCategory(e.ctx, pid, c.Slug, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.ArchiveCategory(e.ctx, pid, "general", true); err == nil || !community.IsUser(err) {
		t.Errorf("la última activa no se archiva, dio %v", err)
	}
	for _, c := range all {
		if err := e.svc.ArchiveCategory(e.ctx, pid, c.Slug, false); err != nil {
			t.Fatal(err)
		}
	}

	// Borrar: las de origen nunca; las propias solo vacías.
	if err := e.svc.DeleteCategory(e.ctx, pid, authz.Actor{ID: uuid.New(), Kind: "person"}, "general"); err == nil || !community.IsUser(err) {
		t.Errorf("las de origen no se borran, dio %v", err)
	}
	e.openDisc(t, e.ana, "diseno-y-ux", "Paleta")
	if err := e.svc.DeleteCategory(e.ctx, pid, authz.Actor{ID: uuid.New(), Kind: "person"}, "diseno-y-ux"); err == nil || !community.IsUser(err) {
		t.Errorf("una categoría con discusiones no se borra, dio %v", err)
	}
	if err := e.svc.DeleteCategory(e.ctx, pid, authz.Actor{ID: uuid.New(), Kind: "person"}, "diseno-y-ux-2"); err != nil {
		t.Fatal(err)
	}
	for _, s := range order() {
		if s == "diseno-y-ux-2" {
			t.Error("la categoría borrada sigue en la lista")
		}
	}
	if err := e.svc.DeleteCategory(e.ctx, pid, authz.Actor{ID: uuid.New(), Kind: "person"}, "diseno-y-ux-2"); !errors.Is(err, community.ErrNotFound) {
		t.Errorf("borrar dos veces, dio %v", err)
	}
}
