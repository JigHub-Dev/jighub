package authz

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Un trabajo que sigue solo (importar, migrar) no hereda el permiso de cuando se pidió: se vuelve a decidir al reanudarlo y mientras
// corre, con la cuenta como está ahora.

// ErrRevoked es «quien lo pidió ya no puede».
var ErrRevoked = idioma.NuevoError(textos.OrgEQuienLoPidioNoPuede)

type revoked struct{ ver func(context.Context) string }

func (e *revoked) Error() string { return e.ver(idioma.Con(context.Background(), string(idioma.ES))) }

// Mensaje es el motivo en el idioma de ctx.
func (e *revoked) Mensaje(ctx context.Context) string { return e.ver(ctx) }
func (e *revoked) Unwrap() error                      { return ErrRevoked }

// Recheck devuelve nil si la cuenta userID puede hoy hacer act sobre res, un error ErrRevoked con el motivo si ya no, y cualquier
// otro si no se pudo comprobar.
func (a *Authorizer) Recheck(ctx context.Context, userID *uuid.UUID, act Action, res Resource) error {
	if userID == nil {
		return &revoked{textos.OrgECuentaYaNoExiste.T}
	}
	u, err := a.q.GetUser(ctx, *userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return &revoked{textos.OrgECuentaYaNoExiste.T}
	}
	if err != nil {
		return err
	}
	if u.DisabledAt.Valid {
		return &revoked{textos.OrgECuentaDeshabilitada.T}
	}
	d, err := a.Decide(ctx, ActorOf(u), act, res)
	if err != nil {
		return err
	}
	if !d.Allowed {
		return &revoked{func(ctx context.Context) string {
			return textos.OrgECuentaSinPermiso.T(ctx, ReasonLabelIn(ctx, d.Reason))
		}}
	}
	return nil
}
