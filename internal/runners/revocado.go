package runners

// Un runner puede quedar revocado en el servidor de jig (`jig runner revoke`) sin que jighub se entere. Por eso se le pregunta a
// jigd antes de dar o renovar su token, y al enseñar las máquinas. Ante la duda no se da nada.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// RevokedInJig es el motivo anotado en un runner que se revocó en el servidor de jig. Las listas que lo enseñan como
// «Revocado» lo buscan por este texto (store/queries/maquinas.sql).
const RevokedInJig = "revocado en el servidor de jig" // idioma: no, se guarda y se busca por él; interno

// Signer firma el token con el que se pregunta por un runner (tokens.Exchanger.ProbeRunnerToken).
type Signer func(ctx context.Context, r store.Runner, jkt string) (string, error)

// Asker pregunta a jigd si tiene revocado a un runner, por su `sub` y su `iss`. *jigd.Client lo cumple.
type Asker interface {
	RunnerDenied(ctx context.Context, id, issuer string, sign func(ctx context.Context, jkt string) (string, error)) (bool, error)
}

// Denied pregunta a jigd si tiene revocado a r; no anota nada. Con error no se sabe. Si es un jigd al que no se le puede
// preguntar (jigd.ErrCannotAsk), decide lo que jighub tiene anotado.
func (s *Service) Denied(ctx context.Context, r store.Runner) (bool, error) {
	a, ok := s.Jigd.(Asker)
	if !ok || s.Probe == nil {
		return false, nil
	}
	denied, err := a.RunnerDenied(ctx, tokens.RunnerSubject(r.ID), s.Issuer, func(ctx context.Context, jkt string) (string, error) { return s.Probe(ctx, r, jkt) })
	if errors.Is(err, jigd.ErrCannotAsk) {
		return false, nil
	}
	return denied, err
}

// RecordDenied revoca en jighub, con la transacción de q, a un runner que jigd tiene revocado.
func (s *Service) RecordDenied(ctx context.Context, q *store.Queries, r store.Runner) error {
	ctx = rls.Maintenance(ctx, "anotar un runner revocado en jig") // idioma: no, se guarda y se busca por él; interno
	n, err := q.RevokeRunner(ctx, store.RevokeRunnerParams{ID: r.ID, RevokedReason: RevokedInJig})
	if err != nil || n == 0 {
		return err
	}
	if err := q.RevokeRunnerGrants(ctx, store.RevokeRunnerGrantsParams{RunnerID: &r.ID, RevokedReason: RevokedInJig}); err != nil {
		return err
	}
	org := r.OrgID
	return audit.Write(ctx, q, audit.Event{OrgID: &org, ActorKind: "system", Action: audit.RunnerRevoked, ResourceKind: "runner",
		ResourceID: r.ID.String(), Detail: map[string]any{"nombre": r.Name, "motivo": RevokedInJig}})
}

// Check dice si el runner está revocado, en jighub o en jigd. Si lo dice jigd, queda además revocado en jighub. Con error no
// se sabe.
func (s *Service) Check(ctx context.Context, r store.Runner) (bool, error) {
	if r.RevokedAt.Valid {
		return true, nil
	}
	denied, err := s.Denied(ctx, r)
	if err != nil || !denied {
		return false, err
	}
	return true, s.tx(ctx, func(q *store.Queries) error { return s.RecordDenied(ctx, q, r) })
}

// Topes de Sync: cuántas máquinas pregunta una sola lista y cuánto espera en total.
const (
	maxSync     = 32
	syncTimeout = 5 * time.Second
)

// Sync pone al día, antes de enseñarlas, las máquinas de ids que jigd haya revocado. Una máquina revocada deja de pedir token,
// así que sin esto seguiría saliendo como activa. Al primer fallo lo deja: la lista sale con lo anotado.
func (s *Service) Sync(ctx context.Context, ids []uuid.UUID) {
	if _, ok := s.Jigd.(Asker); !ok || s.Probe == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	all := rls.Maintenance(ctx, "¿jig revocó alguna de estas máquinas?") // idioma: no, se guarda y se busca por él; interno
	for _, id := range ids[:min(len(ids), maxSync)] {
		r, err := s.q.GetRunner(all, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err == nil {
			_, err = s.Check(all, r)
		}
		if err != nil {
			slog.WarnContext(ctx, "runners: no se pudo preguntar a jigd si sigue admitido", "runner", id, "error", err)
			return
		}
	}
}
