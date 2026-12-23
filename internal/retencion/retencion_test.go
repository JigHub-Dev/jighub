package retencion_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/retencion"
	"jighub/internal/store"
)

// Acortar espera el plazo; alargar rige ya; fuera de rango no entra.
func TestPonerYLeer(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	now := time.Date(2027, 3, 15, 12, 0, 0, 0, time.UTC)
	value := func(name string, at time.Time) int {
		t.Helper()
		n, err := retencion.Valor(ctx, q, name, at)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if value(retencion.Auditoria, now) != 0 || value(retencion.Webhooks, now) != 30 {
		t.Fatal("sin tocar nada rigen los plazos de siempre")
	}
	for name, bad := range map[string]int{retencion.Auditoria: 5, retencion.Webhooks: 0, "otra": 10} {
		if _, err := retencion.Poner(ctx, q, name, bad, now); err == nil {
			t.Errorf("%s %d debería rechazarse", name, bad)
		}
	}
	if _, err := retencion.Poner(ctx, q, retencion.Auditoria, 12, now); err != nil {
		t.Fatal(err)
	}
	if value(retencion.Auditoria, now) != 0 || value(retencion.Auditoria, now.Add(retencion.Plazo)) != 12 {
		t.Fatal("acortar rige pasado el plazo")
	}
	if _, err := retencion.Poner(ctx, q, retencion.Auditoria, 0, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if value(retencion.Auditoria, now.Add(30*24*time.Hour)) != 0 {
		t.Fatal("deshacerlo a tiempo no borra")
	}
	if _, err := retencion.Poner(ctx, q, retencion.Webhooks, 90, now); err != nil || value(retencion.Webhooks, now) != 90 {
		t.Fatalf("alargar rige ya: %v", err)
	}
}

// Sin un plazo puesto a mano no se borra nada, pase el tiempo que pase: actualizar no puede quitar auditoría.
func TestSinPlazoNoBorraAuditoria(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	for _, sql := range []string{
		`SELECT jighub_audit_ensure_partition('2020-01-15')`,
		`INSERT INTO audit_events (at, action) VALUES ('2020-01-10', 'vieja.una'), ('2020-01-11', 'vieja.dos')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, now := range []time.Time{time.Now(), time.Now().AddDate(60, 0, 0)} {
		if done, err := retencion.PurgarAuditoria(ctx, pool, now); err != nil || len(done) != 0 {
			t.Fatalf("sin plazo se tocó: %v %v", done, err)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action LIKE 'vieja.%'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("filas viejas: %d %v", n, err)
	}
}

// Los meses vencidos se borran, menos las acciones con las que jighub decide; repetir no toca nada.
func TestPurgarAuditoria(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	for _, sql := range []string{
		`SELECT jighub_audit_ensure_partition('2020-01-15')`,
		`SELECT jighub_audit_ensure_partition('2020-02-15')`,
		`INSERT INTO audit_events (at, action) VALUES ('2020-01-10', 'vieja.una'), ('2020-02-10', 'vieja.dos'), ('2020-02-11', 'project.visibility')`,
		`INSERT INTO audit_events (action) VALUES ('nueva')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	if _, err := retencion.Poner(ctx, q, retencion.Auditoria, 12, now.Add(-retencion.Plazo-time.Hour)); err != nil {
		t.Fatal(err)
	}
	done, err := retencion.PurgarAuditoria(ctx, pool, now)
	if err != nil || len(done) != 2 {
		t.Fatalf("meses: %v %v", done, err)
	}
	count := func(where string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE `+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(`action LIKE 'vieja.%'`) != 0 || count(`action = 'project.visibility'`) != 1 || count(`action = 'nueva'`) != 1 {
		t.Fatal("se borró de más o de menos")
	}
	if done, err = retencion.PurgarAuditoria(ctx, pool, now); err != nil || len(done) != 0 {
		t.Fatalf("repetido: %v %v", done, err)
	}
	// El mes que quedó sigue siendo de solo escritura.
	if _, err := pool.Exec(ctx, `DELETE FROM audit_events WHERE action = 'project.visibility'`); err == nil {
		t.Fatal("se pudo borrar una fila suelta")
	}
}
