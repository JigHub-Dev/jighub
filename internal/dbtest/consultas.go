package dbtest

// Lecturas que solo piden las pruebas: van por las consultas de producción y, donde no hay ninguna, con SQL propio.

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/store"
)

// SinLeer es cuántos avisos de la conversación tiene la cuenta sin leer ni posponer, como los cuenta la cabecera.
func SinLeer(t testing.TB, q store.Querier, user uuid.UUID) int64 {
	t.Helper()
	rows, err := q.PendingForBadge(context.Background(), store.PendingForBadgeParams{UserID: user, Tope: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	for _, r := range rows {
		if r.DeConv {
			n += r.Total
		}
	}
	return n
}

// Avisos es cuántos avisos de la bandeja (no de la conversación) tiene la cuenta sin ver ni posponer, como los cuenta la cabecera.
func Avisos(t testing.TB, q store.Querier, user uuid.UUID) int64 {
	t.Helper()
	rows, err := q.PendingForBadge(context.Background(), store.PendingForBadgeParams{UserID: user, Tope: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	for _, r := range rows {
		if !r.DeConv {
			n += r.Total
		}
	}
	return n
}

// PatrociniosVivos es cuántos compromisos en pie tiene el perfil.
func PatrociniosVivos(t testing.TB, pool *pgxpool.Pool, profile uuid.UUID) int64 {
	t.Helper()
	var n int64
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM sponsorships WHERE profile_id = $1 AND state = 'simulado'`, profile).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// AvisoDeAgente es un aviso guardado a nombre de un agente de jig.
type AvisoDeAgente struct {
	Kind, SubjectKey, Excerpt string
	ReadAt                    pgtype.Timestamptz
}

// AvisosDeAgente son los avisos de un proyecto a ese nombre de agente, lo último primero.
func AvisosDeAgente(t testing.TB, pool *pgxpool.Pool, project uuid.UUID, agent string) []AvisoDeAgente {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, `SELECT kind, subject_key, excerpt, read_at FROM conv_notices
		WHERE project_id = $1 AND recipient_agent = $2 ORDER BY created_at DESC`, project, agent)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []AvisoDeAgente
	for rows.Next() {
		var a AvisoDeAgente
		if err := rows.Scan(&a.Kind, &a.SubjectKey, &a.Excerpt, &a.ReadAt); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Auditoria lee la auditoría como su pantalla, lo último primero. Sin org o sin actor, no filtra por ello.
func Auditoria(t testing.TB, q store.Querier, org, actor *uuid.UUID) []store.SearchAuditRow {
	t.Helper()
	ctx := context.Background()
	p := store.SearchAuditParams{Since: pgtype.Timestamptz{Time: time.Unix(0, 0), Valid: true},
		Until: pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true}, Before: math.MaxInt64, OrgID: org, Lim: 1000}
	if actor != nil {
		u, err := q.GetUser(ctx, *actor)
		if err != nil {
			t.Fatal(err)
		}
		p.Actor = &u.Handle
	}
	rows, err := q.SearchAudit(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// ReportesAbiertos es cuántos reportes abiertos hay en la cola del proyecto.
func ReportesAbiertos(t testing.TB, q store.Querier, project uuid.UUID) int {
	t.Helper()
	rows, err := q.ListReportsOfProject(context.Background(), store.ListReportsOfProjectParams{ProjectID: &project, OnlyOpen: true, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}
