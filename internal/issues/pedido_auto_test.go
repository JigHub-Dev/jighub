package issues_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Qué cambios van juntos sin que nadie cree nada: lo de una conversación y sus subagentes; un nombre elegido se corta tras unas
// horas y el de un arnés no; dos personas con el mismo nombre no se mezclan.
func TestPedidoAutomaticoAgrupaPorQuienDirige(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	ana, beto, caro := "ana", "beto", "caro"
	for _, l := range []struct {
		tx    int64
		human *string
		agent string
		task  string
		hour  int
	}{
		{1, &ana, "ana/web", "el subagente va primero", 0},
		{2, &ana, "claude-a1b2c3", "conversación", 0},
		{3, &ana, "web", "la web", 1},
		{4, &ana, "web/general-000001", "una pieza", 2},
		{5, &beto, "web", "la de beto", 2},
		{6, &ana, "web", "otro día", 9},
		{7, &ana, "claude-a1b2c3", "más tarde", 30},
		{8, &caro, "bot", "Escribir 2 archivos por la API", 40},  // la tarea de relleno de la API no titula: se dice el motivo
		{9, &caro, "otro", "injerto", 41},                        // ni la de una unión: se dice qué propuesta fue
		{10, &caro, "nuevo", "Write 1 file through the API", 50}, // ni la de quien usa inglés
	} {
		motive := "m"
		if l.task == "injerto" {
			motive = "Unir [jh-0123abcd] (propuesta #4 de @bot, unida por @caro) (injerto de propuesta/4@2)"
		}
		if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: e.proj.ID, Tx: l.tx, Parent: l.tx - 1, Kind: "land", Human: l.human, Agent: l.agent,
			Task: l.task, Motive: motive, Files: 1, LandedAt: pgtype.Timestamptz{Time: start.Add(time.Duration(l.hour) * time.Hour), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := e.svc.AutoRequests(ctx, e.cp, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	var groups [][]uint64
	var titles []string
	for _, r := range got.Requests {
		var txs []uint64
		for _, c := range r.Changes {
			txs = append(txs, c.Tx)
		}
		groups, titles = append(groups, txs), append(titles, r.Title)
	}
	want := [][]uint64{{10}, {9}, {8}, {2, 7}, {6}, {1, 3, 4}, {5}}
	if !slices.EqualFunc(groups, want, slices.Equal) || !slices.Equal(titles, []string{"m", "Propuesta #4 de @bot", "m", "conversación", "otro día", "el subagente va primero", "la de beto"}) {
		t.Fatalf("grupos %v, títulos %q", groups, titles)
	}
}
