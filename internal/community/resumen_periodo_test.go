package community_test

import (
	"errors"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

func TestVentanaDelResumen(t *testing.T) {
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	from, to, err := community.PeriodWindow("", "", "", now)
	if err != nil || !from.Equal(now.AddDate(0, 0, -7)) || !to.After(now) {
		t.Fatalf("por defecto: %v %v %v", from, to, err)
	}
	from, to, err = community.PeriodWindow("", "2026-12-01", "2026-12-15", now)
	if err != nil || from.Day() != 1 || to.Day() != 16 {
		t.Fatalf("fechas: %v %v %v", from, to, err)
	}
	for _, malo := range [][3]string{{"0", "", ""}, {"400", "", ""}, {"", "ayer", ""}, {"", "", "2026-12-01"}, {"", "2026-12-10", "2026-12-01"}, {"", "2024-01-01", ""}} {
		if _, _, err := community.PeriodWindow(malo[0], malo[1], malo[2], now); !errors.Is(err, community.ErrPeriod) {
			t.Errorf("%v debe rechazarse: %v", malo, err)
		}
	}
}

// El resumen cuenta como verificado solo lo que un verde cubre y sigue, fecha el cierre de una discusión y no nombra lo que la
// sección apagada esconde.
func TestResumenDelPeriodo(t *testing.T) {
	e := newEnv(t)
	p := e.publico(t, "resumen")
	p.DiscussionsOn = true // publico lo enciende en la base, no en lo que devuelve
	e.land(t, p, 1, "ana", "ana", "t", time.Hour)
	e.land(t, p, 2, "beto", "beto", "t", time.Hour)
	e.revert(t, p, 3, 2)
	e.land(t, p, 4, "ana", "ana", "t", time.Hour)
	e.run(t, p, time.Minute, true, 3)
	if _, err := e.pool.Exec(e.ctx, `WITH c AS (INSERT INTO discussion_categories (project_id, slug, name) VALUES ($1, 'g', 'General') RETURNING id)
		INSERT INTO discussions (project_id, number, category_id, title, author_id, author_name)
		SELECT $1, 1, c.id, 'Una idea', $2, 'ana' FROM c`, p.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE discussions SET state = 'cerrada' WHERE project_id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	from, to, err := community.PeriodWindow("7", "", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.PeriodSummary(e.ctx, authz.Anonymous(), p, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if got.Landed != 3 || got.Verified != 1 || got.Pending != 1 || got.Reverted != 1 || len(got.Changes) != 1 || got.Changes[0].Tx != 1 {
		t.Fatalf("cambios: %+v", got)
	}
	if got.DiscussionsOpened == nil || got.DiscussionsOpened.Total != 1 || got.DiscussionsClosed.Total != 1 {
		t.Fatalf("discusiones: %+v %+v", got.DiscussionsOpened, got.DiscussionsClosed)
	}
	if len(got.Newcomers) == 0 {
		t.Fatalf("nadie nuevo: %+v", got)
	}
	p.DiscussionsOn, p.IssuesOff = false, true
	got, err = e.svc.PeriodSummary(e.ctx, authz.Anonymous(), p, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if got.IssuesOpened != nil || got.DiscussionsOpened != nil {
		t.Fatalf("secciones apagadas: %+v", got)
	}
}

// Importar no es actividad del periodo: los issues traídos de fuera no cuentan como abiertos en él, ni en el resumen del
// proyecto, ni en el de la organización, ni en la salud de respuesta.
func TestImportadosNoCuentanComoAbiertosEnElPeriodo(t *testing.T) {
	e := newEnv(t)
	p := e.publico(t, "importados")
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name, imported_at)
		VALUES ($1, 1, 'de aquí', 'user', $2, 'ana', NULL), ($1, 2, 'de fuera', 'user', $2, 'ana', now())`, p.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	from, to, err := community.PeriodWindow("7", "", "", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	one, err := e.svc.PeriodSummary(e.ctx, authz.Anonymous(), p, from, to)
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.svc.OrgPeriodSummary(e.ctx, "acme", []store.Project{p}, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if one.IssuesOpened == nil || one.IssuesOpened.Total != 1 || org.Totals.IssuesOpened != 1 || one.Responses.Current.Total.Opened != 1 {
		t.Fatalf("abiertos: proyecto %+v, organización %d, salud %+v", one.IssuesOpened, org.Totals.IssuesOpened, one.Responses.Current.Total)
	}
}
