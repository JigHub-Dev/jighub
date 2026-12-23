package issues

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/diferido"
	"jighub/internal/store"
)

// El aviso de un filtro corre sin petición: el que se encendió con un token guarda lo que este alcanzaba y en cada pasada vale
// lo más estrecho entre eso, el token de hoy y la cuenta (internal/diferido).

// AlertLimit es el límite con el que se encendió el aviso de user en ese filtro; vacío si fue con una sesión o no lo tiene.
func AlertLimit(ctx context.Context, db store.DBTX, filter, user uuid.UUID) (diferido.Limit, error) {
	var l diferido.Limit
	err := db.QueryRow(ctx, `SELECT token_kind, token_ref, token_perms, token_projects, token_orgs FROM issue_filter_alerts
WHERE filter_id = $1 AND user_id = $2`, filter, user).Scan(&l.Kind, &l.Ref, &l.Perms, &l.Projects, &l.Orgs)
	if errors.Is(err, pgx.ErrNoRows) {
		return diferido.Limit{}, nil
	}
	return l, err
}

// writeAlertLimit es la sentencia que guarda el límite en un aviso: de los proyectos del token, solo los de la organización del
// aviso (la base no admite otros). Si no queda ninguno, el del aviso: vacío querría decir «todos». El token de hoy sigue mandando.
const writeAlertLimit = `UPDATE issue_filter_alerts a SET token_kind = $3, token_ref = $4, token_perms = $5,
    token_projects = CASE WHEN $6::uuid[] IS NULL THEN NULL ELSE coalesce(nullif(ARRAY(SELECT p.id FROM projects p
        WHERE p.id = ANY ($6::uuid[]) AND p.org_id = a.org_id ORDER BY p.id), '{}'::uuid[]), ARRAY[a.project_id]) END,
    token_orgs = $7`

// setAlertLimit cambia el límite de un aviso ya encendido y vuelve a apuntar sin avisar: lo que alcanza es otra cosa.
func (s *Service) setAlertLimit(ctx context.Context, filter, user uuid.UUID, l diferido.Limit) error {
	_, err := s.pool.Exec(ctx, writeAlertLimit+`, ready = false, round = round + 1 WHERE a.filter_id = $1 AND a.user_id = $2`,
		filter, user, l.Kind, l.Ref, l.Perms, l.Projects, l.Orgs)
	return err
}

// takeFilterAlert es encender un aviso que ya lo estaba. Con un límite sano no cambia nada: un token no lo ensancha. Una sesión
// le quita el límite, y si el token del límite ya no vale pasa al de quien lo enciende ahora.
func (s *Service) takeFilterAlert(ctx context.Context, u FilterUser, filter uuid.UUID, mine diferido.Limit) error {
	old, err := AlertLimit(ctx, s.pool, filter, u.ID)
	if err != nil || old.Kind == "" {
		return err
	}
	if mine.Kind != "" {
		_, alive, err := diferido.Actors(ctx, s.pool, s.Now(), authz.Actor{ID: u.ID}, old)
		if err != nil || alive {
			return err
		}
	}
	return s.setAlertLimit(ctx, filter, u.ID, mine)
}

// narrowFilterAlert es cambiar con un token la búsqueda de un filtro con el aviso propio encendido. El que no tenía límite toma
// el de ese token; el de otro token se apaga: no hay un límite que valga por los dos.
func (s *Service) narrowFilterAlert(ctx context.Context, u FilterUser, filter uuid.UUID) error {
	old, err := AlertLimit(ctx, s.pool, filter, u.ID)
	if err != nil {
		return err
	}
	mine, err := diferido.Of(ctx, s.pool, u.ID, u.Token)
	if err != nil && !errors.Is(err, diferido.ErrNoLimit) {
		return err
	}
	switch {
	case err == nil && old.Kind == "":
		return s.setAlertLimit(ctx, filter, u.ID, mine)
	case err == nil && old.Ref != nil && mine.Ref != nil && *old.Ref == *mine.Ref:
		return nil
	}
	return s.q.DeleteIssueFilterAlert(ctx, store.DeleteIssueFilterAlertParams{FilterID: filter, UserID: u.ID})
}
