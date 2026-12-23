package tokens

// Un token cambia su propio secreto (POST /api/v1/user/token/rotate). Es la misma credencial con otra cadena: conserva
// permisos, proyectos, quién la emitió, cuándo se emitió y cuándo vence, así que no gana nada ni vive más. Por eso no pide
// permiso ni vuelve a pasar por lo que exige cada organización: lo que hoy la frena la sigue frenando. El anterior deja de
// valer al instante: nunca hay dos vivos, y revocar el que se ve en la lista cierra también uno robado.

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/rls"
	"jighub/internal/secret"
	"jighub/internal/store"
)

const notOwnToken = "Solo un token personal o de agente cambia su propio secreto: las sesiones y las aplicaciones se renuevan solas."

// RotateOwn cambia el secreto del token con el que se hace la petición y devuelve el nuevo, que solo se ve aquí.
func (s *Service) RotateOwn(ctx context.Context, c accounts.Caller) (string, store.ApiToken, error) {
	var none store.ApiToken
	if c.Actor.Token == nil {
		return "", none, bad(notOwnToken)
	}
	old, err := s.q.GetToken(ctx, c.Actor.Token.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && old.UserID != c.Actor.ID {
		return "", none, bad(notOwnToken)
	}
	if err != nil {
		return "", none, err
	}
	// La credencial es de la cuenta y puede alcanzar varias organizaciones; todo lo que se toca va atado al id de este token.
	ctx = rls.Maintenance(ctx, "token que cambia su propio secreto")
	owner, err := s.q.GetUser(ctx, old.UserID)
	if err != nil {
		return "", none, err
	}
	reach, err := readReach(ctx, s.q, owner.ID)
	if err != nil {
		return "", none, err
	}
	responsible := uuid.Nil
	if owner.ResponsibleOrgID != nil {
		responsible = *owner.ResponsibleOrgID
	}
	orgs, err := orgsReached(ctx, s.q, responsible, old.ProjectIds, reach)
	if err != nil {
		return "", none, err
	}
	orgs = slices.DeleteFunc(orgs, func(id uuid.UUID) bool { return id == uuid.Nil })

	raw := secret.New(prefixFor(owner), secretLen)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", none, err
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	// El cerrojo de emitir y de cortar: un corte a la vez acaba antes y el token nuevo nace con él, o espera y lo ve.
	if err := accounts.LockAccess(ctx, q, orgs, old.ProjectIds, owner.ID); err != nil {
		return "", none, err
	}
	gone := &accounts.Error{Kind: accounts.KindInvalid, Msg: "Ese token ya venció o se revocó: pide uno nuevo a quien responde por él."}
	by := c.Actor.ID
	// Revocar primero toma la fila: de dos peticiones a la vez con el mismo token, solo una saca el nuevo.
	n, err := q.RevokeToken(ctx, store.RevokeTokenParams{ID: old.ID, UserID: owner.ID, RevokedBy: &by})
	if err != nil {
		return "", none, err
	}
	if n == 0 {
		return "", none, gone
	}
	tok, err := q.RotateTokenSecret(ctx, store.RotateTokenSecretParams{ID: old.ID, Prefix: raw[:len(prefixFor(owner))+4], TokenHash: secret.Hash(raw)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", none, gone
	}
	if err != nil {
		return "", none, err
	}
	// Lo que quedó atado al id (reglas, autorización de SSO, uniones pedidas, veredictos) sigue atado a la misma credencial.
	if err := q.MoveTokenReferences(ctx, store.MoveTokenReferencesParams{Antes: old.ID, Ahora: tok.ID}); err != nil {
		return "", none, err
	}
	if err := audit.Write(ctx, q, audit.Event{OrgID: owner.ResponsibleOrgID, Action: audit.TokenRotated, ResourceKind: "token", ResourceID: tok.ID.String(), IP: c.IP,
		Detail: map[string]any{"titular": owner.Handle, "nombre": tok.Name, "por": "el propio token"}}.By(c.Actor)); err != nil {
		return "", none, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", none, err
	}
	return raw, tok, nil
}
