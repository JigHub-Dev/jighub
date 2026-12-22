package authz

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Un trabajo que sigue solo (importar, migrar) no hereda el permiso de cuando se pidió: se vuelve a decidir al reanudarlo y mientras
// corre, con la cuenta como está ahora.

// ErrRevoked es «quien lo pidió ya no puede».
var ErrRevoked = errors.New("quien lo pidió ya no puede")

type revoked struct{ msg string }

func (e *revoked) Error() string { return e.msg }
func (e *revoked) Unwrap() error { return ErrRevoked }

// Recheck devuelve nil si la cuenta userID puede hoy hacer act sobre res, un error ErrRevoked con el motivo si ya no, y cualquier
// otro si no se pudo comprobar.
func (a *Authorizer) Recheck(ctx context.Context, userID *uuid.UUID, act Action, res Resource) error {
	if userID == nil {
		return &revoked{"La cuenta que lo pidió ya no existe."}
	}
	u, err := a.q.GetUser(ctx, *userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return &revoked{"La cuenta que lo pidió ya no existe."}
	}
	if err != nil {
		return err
	}
	if u.DisabledAt.Valid {
		return &revoked{"La cuenta que lo pidió está deshabilitada."}
	}
	d, err := a.Decide(ctx, ActorOf(u), act, res)
	if err != nil {
		return err
	}
	if !d.Allowed {
		return &revoked{"La cuenta que lo pidió ya no tiene permiso: " + d.Reason + "."}
	}
	return nil
}
