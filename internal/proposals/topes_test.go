package proposals_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/udiff"
)

func isRate(err error) bool {
	var e *proposals.Error
	return errors.As(err, &e) && e.Retry > 0 && strings.Contains(e.Msg, "Vuelve a intentarlo dentro de")
}

// Ataque: actualizar en bucle una propuesta de un proyecto propio. Cada vuelta guarda otra copia entera en la base.
func TestAttackUpdateLoopHitsVersionCap(t *testing.T) {
	ctx, svc, p, _, ana, _, pool := newEnv(t)
	if err := store.New(pool).AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: p.OrgID, UserID: ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	pr, err := svc.Create(ctx, p, ana, readme("0"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= proposals.MaxRevisions+5 && err == nil; i++ {
		_, err = svc.AddRevision(ctx, p, ana, pr.Number, readme(strconv.Itoa(i)))
	}
	if !proposals.IsUserError(err) || !strings.Contains(err.Error(), "Ciérrala") {
		t.Fatalf("el bucle debía parar en el tope de versiones: %v", err)
	}
	if revs, err := svc.Revisions(ctx, pr); err != nil || len(revs) != proposals.MaxRevisions {
		t.Fatalf("versiones guardadas: %d %v", len(revs), err)
	}
}

// Ataque: repetir peticiones que se rechazan, que cuestan lecturas y diffs igual que las buenas. También cuentan, y pasado el
// ritmo no se lee nada más de jig.
func TestAttackRejectedRequestsCountAgainstRate(t *testing.T) {
	ctx, svc, p, fj, _, carmen, _ := newEnv(t)
	pr, err := svc.Create(ctx, p, carmen, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	same := proposals.Input{Title: "Nada", Files: []proposals.FileInput{{Path: "README.md", Content: []byte("# app\n")}}}
	for i := 1; i < proposals.OutsideAttempts; i++ {
		if _, err := svc.Create(ctx, p, carmen, same); !proposals.IsUserError(err) || isRate(err) {
			t.Fatalf("petición %d: %v", i, err)
		}
	}
	reads := fj.reads.Load()
	if _, err := svc.AddRevision(ctx, p, carmen, pr.Number, readme("dos")); !isRate(err) {
		t.Fatalf("debía pasar del ritmo: %v", err)
	}
	if fj.reads.Load() != reads {
		t.Fatalf("pasado el ritmo se siguió leyendo de jig (%d lecturas)", fj.reads.Load()-reads)
	}
}

// Una cuenta nueva sin rol crea como mucho las propuestas diarias de su reputación, aunque las cierre para abrir otras.
func TestAttackCreateAndCloseLoopHitsDailyQuota(t *testing.T) {
	ctx, svc, p, _, _, carmen, pool := newEnv(t)
	svc.SetCommunity(community.New(pool, store.New(pool)))
	day := community.QuotasFor(community.LevelNew).ProposalsPerDay
	for i := range day {
		pr, err := svc.Create(ctx, p, carmen, readme(strconv.Itoa(i)))
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Close(ctx, p, carmen, pr.Number, proposals.ReasonAuthor, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Create(ctx, p, carmen, readme("una más")); !isRate(err) {
		t.Fatalf("debía parar en el cupo diario: %v", err)
	}
}

// Ataque: meter megas en la nota de cada versión, que se guarda en la revisión y en la conversación.
func TestAttackHugeVersionNote(t *testing.T) {
	ctx, svc, p, _, _, carmen, _ := newEnv(t)
	pr, err := svc.Create(ctx, p, carmen, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	in := readme("dos")
	in.Note = strings.Repeat("n", proposals.MaxNote+1)
	if _, err := svc.AddRevision(ctx, p, carmen, pr.Number, in); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "nota") {
		t.Fatalf("la nota tiene tope: %v", err)
	}
	if revs, err := svc.Revisions(ctx, pr); err != nil || len(revs) != 1 {
		t.Fatalf("no debía guardarse nada: %d %v", len(revs), err)
	}
}

// Ataque: el mismo hueco en los demás textos de una propuesta. Nada de esto se guarda.
func TestAttackHugeProposalTexts(t *testing.T) {
	ctx, svc, p, fj, _, carmen, _ := newEnv(t)
	in := readme("descripción")
	in.Body = strings.Repeat("d", conv.MaxBody+1)
	if _, err := svc.Create(ctx, p, carmen, in); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "descripción") {
		t.Fatalf("descripción: %v", err)
	}
	if open, _, _, err := svc.Counts(ctx, p); err != nil || open != 0 {
		t.Fatalf("no debía crearse la propuesta: %d %v", open, err)
	}
	pr, err := svc.Create(ctx, p, carmen, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	reads := fj.reads.Load()
	long := readme("dos")
	long.Title = strings.Repeat("t", proposals.MaxTitle+1)
	if _, err := svc.AddRevision(ctx, p, carmen, pr.Number, long); !proposals.IsUserError(err) || fj.reads.Load() != reads {
		t.Fatalf("título: %v (%d lecturas)", err, fj.reads.Load()-reads)
	}
	if err := svc.Close(ctx, p, carmen, pr.Number, proposals.ReasonAuthor, strings.Repeat("n", proposals.MaxNote+1)); !proposals.IsUserError(err) {
		t.Fatalf("nota al cerrar: %v", err)
	}
}

// Ataque: comentar una y otra vez la línea de un archivo de una sola línea enorme; cada comentario guardaba la línea entera.
func TestAttackLineCommentKeepsNoHugeContext(t *testing.T) {
	ctx, svc, p, _, _, carmen, pool := newEnv(t)
	cs := conv.New(pool, store.New(pool))
	cs.Register(svc.Kind())
	pr, err := svc.Create(ctx, p, carmen, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	huge := strings.Repeat("x", 1<<20)
	c, err := cs.AddComment(ctx, proposals.Subject(svc.Project(ctx, p), pr.Number), conv.User(carmen.ID, carmen.Handle), conv.CommentInput{
		Body: "aquí", Anchor: &conv.Anchor{Tx: 1, Path: "README.md", Side: "new", Line: 2, Ctx: []conv.CtxLine{
			{Op: " ", New: 1, Text: huge}, {Op: "+", New: 2, Text: huge, Sel: true},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.AnchorCtx) > conv.MaxBody+4<<10 {
		t.Fatalf("el comentario guarda %d bytes de contexto", len(c.AnchorCtx))
	}
}

// Ataque: borrar, o traer de un derivado, muchos archivos grandes para que el servidor los lea y los difee todos antes de
// rechazar. Se corta en cuanto lo leído ya no cabe.
func TestAttackHugeRequestStopsReading(t *testing.T) {
	ctx, svc, p, fj, _, carmen, _ := newEnv(t)
	body := strings.Repeat("línea\n", 100_000) // unos 700 KiB
	tree := map[string]string{}
	in := proposals.Input{Title: "Borra todo"}
	for i := range 100 {
		path := fmt.Sprintf("f%03d.txt", i)
		tree[path] = body
		in.Files = append(in.Files, proposals.FileInput{Path: path, Delete: true})
	}
	fj.seed("app", tree)
	reads := fj.reads.Load()
	if _, err := svc.Create(ctx, p, carmen, in); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "MiB") {
		t.Fatalf("debía rechazarse por tamaño: %v", err)
	}
	if n := fj.reads.Load() - reads; n > 40 {
		t.Fatalf("leyó %d archivos antes de cortar", n)
	}
}

func TestAttackHugeSourceRangeStopsReading(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	ensure := func(slug string) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	orig, fork := ensure("app"), ensure("app-ana")
	if err := q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: fork.ID, OriginProjectID: &orig.ID}); err != nil {
		t.Fatal(err)
	}
	fork.OriginProjectID = &orig.ID
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	fj := newFake(t)
	fj.seed("app", map[string]string{"a.txt": "1\n"})
	fj.seed("app-ana", map[string]string{"a.txt": "1\n"})
	body := strings.Repeat("línea\n", 100_000)
	tree := map[string]string{"a.txt": "1\n"}
	var d jigd.Diff
	for i := range 100 {
		path := fmt.Sprintf("f%03d.txt", i)
		tree[path] = body
		d.Files = append(d.Files, jigd.FileDiff{Path: path, Op: "add"})
	}
	fj.seed("app-ana", tree)
	fj.diffs["app-ana"] = d
	cs := conv.New(pool, q)
	svc := proposals.New(pool, q, fj, cs, nil)
	cs.Register(svc.Kind())
	in := proposals.Input{Title: "Del derivado", Source: &proposals.SourceInput{Project: fork, From: 1, To: 2}}
	if _, err := svc.Create(ctx, orig, ana, in); !proposals.IsUserError(err) || !strings.Contains(err.Error(), "MiB") {
		t.Fatalf("debía rechazarse por tamaño: %v", err)
	}
	if fj.reads.Load() > 45 {
		t.Fatalf("leyó %d archivos antes de cortar", fj.reads.Load())
	}
}

// Ataque: rutas enormes, que se guardan con cada versión.
func TestAttackHugePath(t *testing.T) {
	ctx, svc, p, fj, _, carmen, _ := newEnv(t)
	in := proposals.Input{Title: "Ruta", Files: []proposals.FileInput{{Path: strings.Repeat("a/", udiff.MaxPath), Content: []byte("x")}}}
	reads := fj.reads.Load()
	_, err := svc.Create(ctx, p, carmen, in)
	if !proposals.IsUserError(err) || len(err.Error()) > 200 {
		t.Fatalf("debía rechazar la ruta sin repetirla: %.300v", err)
	}
	if fj.reads.Load() != reads {
		t.Fatal("se leyó de jig una ruta que no se admite")
	}
}

// Ataque: «Poner al día» en bucle. Lee de jig cada archivo de la propuesta, así que cuenta antes de leer.
func TestAttackRebaseLoopCountsBeforeReading(t *testing.T) {
	ctx, svc, p, fj, _, carmen, _ := newEnv(t)
	pr, err := svc.Create(ctx, p, carmen, readme("uno"))
	if err != nil {
		t.Fatal(err)
	}
	for range proposals.OutsideAttempts - 1 {
		_, _ = svc.AddRevision(ctx, p, carmen, pr.Number, proposals.Input{})
	}
	reads := fj.reads.Load()
	if _, err := svc.Rebase(ctx, p, carmen, pr.Number, pr.Rev); !isRate(err) {
		t.Fatalf("debía pasar del ritmo: %v", err)
	}
	if fj.reads.Load() != reads {
		t.Fatalf("pasado el ritmo se siguió leyendo de jig (%d lecturas)", fj.reads.Load()-reads)
	}
}

// Ataque: varias propuestas a la vez con el cupo de abiertas casi lleno. El cupo se cuenta otra vez al guardar, con candado.
func TestAttackConcurrentCreatesKeepOpenCap(t *testing.T) {
	ctx, svc, p, _, _, carmen, pool := newEnv(t)
	svc.SetCommunity(community.New(pool, store.New(pool)))
	most := community.QuotasFor(community.LevelNew).OpenProposals
	for i := range most - 1 {
		if _, err := svc.Create(ctx, p, carmen, readme(strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}
	const atOnce = 3
	done := make(chan error, atOnce)
	for i := range atOnce {
		go func() {
			_, err := svc.Create(ctx, p, carmen, readme("a la vez "+strconv.Itoa(i)))
			done <- err
		}()
	}
	opened := 0
	for range atOnce {
		if err := <-done; err == nil {
			opened++
		} else if !proposals.IsUserError(err) {
			t.Fatal(err)
		}
	}
	if opened != 1 {
		t.Fatalf("quedaba hueco para una y entraron %d", opened)
	}
}
