package community_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
)

func TestEncuestaDeOchoOpciones(t *testing.T) {
	e := newEnv(t)
	d := e.openDisc(t, e.ana, community.PollCategorySlug, "¿Cuál de las ocho?", "a", "b", "c", "d", "e", "f", "g", "h")
	p, err := e.svc.PollOf(e.ctx, e.discOf(t, d.Number), nil)
	if err != nil || len(p.Options) != community.MaxPollOptions || p.Options[7].Label != "h" {
		t.Fatalf("ocho opciones: %+v %v", p, err)
	}
}

func TestEncuestaDeVariasRespuestas(t *testing.T) {
	e := newEnv(t)
	d, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: e.proj, Author: e.ana, Category: community.PollCategorySlug, Title: "¿Cuáles?",
		IsMaintainer: true, PollOptions: []string{"Linux", "macOS", "Windows"}, PollMultiple: true})
	if err != nil || !d.PollMultiple {
		t.Fatalf("abrir: %+v %v", d, err)
	}
	d = e.discOf(t, d.Number)
	p, err := e.svc.PollOf(e.ctx, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	linux, mac, win := p.Options[0].ID, p.Options[1].ID, p.Options[2].ID
	if err := e.svc.VotePollMany(e.ctx, e.ana, d, []uuid.UUID{linux, mac, mac}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.VotePoll(e.ctx, e.beto, d, mac); err != nil {
		t.Fatal(err)
	}
	p, err = e.svc.PollOf(e.ctx, d, &e.ana.ID)
	if err != nil || p.Total != 3 || p.Voters != 2 || p.Options[1].Votes != 2 || p.Options[1].Percent != 100 || p.Options[0].Percent != 50 || !p.Options[0].Mine || !p.Options[1].Mine || p.Options[2].Mine {
		t.Fatalf("dos personas, tres votos: %+v %v", p, err)
	}
	// Votar otra vez sustituye la selección entera.
	if err := e.svc.VotePollMany(e.ctx, e.ana, d, []uuid.UUID{win}); err != nil {
		t.Fatal(err)
	}
	if p, _ = e.svc.PollOf(e.ctx, d, &e.ana.ID); p.Total != 2 || p.Voters != 2 || p.Options[0].Votes != 0 || !p.Options[2].Mine {
		t.Fatalf("tras cambiar: %+v", p)
	}
	if err := e.svc.UnvotePoll(e.ctx, e.ana, d); err != nil {
		t.Fatal(err)
	}
	if p, _ = e.svc.PollOf(e.ctx, d, &e.ana.ID); p.Total != 1 || p.Voters != 1 || p.Voted {
		t.Fatalf("tras quitar: %+v", p)
	}
	one := e.openDisc(t, e.ana, community.PollCategorySlug, "¿Una sola?", "Sí", "No")
	one = e.discOf(t, one.Number)
	q, _ := e.svc.PollOf(e.ctx, one, nil)
	if err := e.svc.VotePollMany(e.ctx, e.beto, one, []uuid.UUID{q.Options[0].ID, q.Options[1].ID}); err == nil || !community.IsUser(err) {
		t.Errorf("una de una respuesta no admite dos, dio %v", err)
	}
}

func TestEncuestaConFechaDeCierre(t *testing.T) {
	e := newEnv(t)
	in := community.NewDiscussion{Project: e.proj, Author: e.ana, Category: community.PollCategorySlug, Title: "¿Qué día?", IsMaintainer: true,
		PollOptions: []string{"Lunes", "Martes"}, PollCloses: "2000-01-01"}
	if _, err := e.svc.OpenDiscussion(e.ctx, in); err == nil || !community.IsUser(err) {
		t.Fatalf("una fecha pasada no vale, dio %v", err)
	}
	in.PollCloses = time.Now().UTC().AddDate(0, 0, 3).Format(time.DateOnly)
	d, err := e.svc.OpenDiscussion(e.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	d = e.discOf(t, d.Number)
	p, err := e.svc.PollOf(e.ctx, d, nil)
	if err != nil || p.Closed || p.ClosesAt == nil {
		t.Fatalf("antes de la fecha: %+v %v", p, err)
	}
	if err := e.svc.VotePoll(e.ctx, e.beto, d, p.Options[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE discussions SET poll_closes_at = now() - interval '1 minute' WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}
	d = e.discOf(t, d.Number)
	if p, err = e.svc.PollOf(e.ctx, d, nil); err != nil || !p.Closed || p.Total != 1 {
		t.Fatalf("pasada la fecha: %+v %v", p, err)
	}
	if err := e.svc.VotePoll(e.ctx, e.ana, d, p.Options[1].ID); !errors.Is(err, community.ErrPollClosed) {
		t.Errorf("votar fuera de plazo, dio %v", err)
	}
	if err := e.svc.UnvotePoll(e.ctx, e.beto, d); !errors.Is(err, community.ErrPollClosed) {
		t.Errorf("quitar el voto fuera de plazo, dio %v", err)
	}
	if err := e.svc.SetPollClosed(e.ctx, d, false); err != nil {
		t.Fatal(err)
	}
	d = e.discOf(t, d.Number)
	if community.PollEnded(d, time.Now()) || d.PollClosesAt.Valid {
		t.Errorf("reabrir quita la fecha pasada: %+v", d.PollClosesAt)
	}
}
