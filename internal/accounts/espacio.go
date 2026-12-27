package accounts

// El tope de espacio de una persona concreta: la administración lo sube por encima del de la instalación (`storage_grants`). Vale
// para su espacio y sus organizaciones de plan base (internal/espacio, internal/quota).

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxStorageLimitMB es el tope más alto que se puede poner (10 TB): más es un error al escribir.
const MaxStorageLimitMB = 10 << 20

// AdminStorageLimit devuelve la persona, el tope de la instalación y el que se le puso (0: ninguno), en MB.
func (s *Service) AdminStorageLimit(ctx context.Context, c Caller, handle string) (u store.User, baseMB, grantMB int64, err error) {
	if err = s.mustAdminWithToken(ctx, c, "cuentas"); err != nil {
		return u, 0, 0, err
	}
	if u, err = s.userByHandle(ctx, handle); err != nil {
		return u, 0, 0, err
	}
	if u.Kind != "person" {
		return u, 0, 0, errFijo(KindNotFound, textos.OrgCEspacioDePersonas)
	}
	if s.Quota != nil {
		baseMB = s.Quota.StorageBaseMB
	}
	n, err := s.q.GetStorageGrant(ctx, u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return u, baseMB, int64(n), err
}

// CheckStorageLimit dice si a esa persona se le puede poner ese tope (0: volver al de la instalación).
func CheckStorageLimit(baseMB, grantMB, mb int64) error {
	switch {
	case baseMB <= 0:
		return errFijo(KindInvalid, textos.OrgCSinTopeEspacio)
	case mb == 0 && grantMB == 0:
		return errFijo(KindConflict, textos.OrgCYaTopeInstalacion)
	case mb != 0 && mb <= baseMB:
		return errVisto(KindInvalid, func(ctx context.Context) string {
			return textos.OrgCTopeMayor.T(ctx, textos.OrgCTamano(ctx, quota.Size(baseMB<<20)))
		})
	case mb > MaxStorageLimitMB:
		return errFijo(KindInvalid, textos.OrgCTopeDemasiado)
	}
	return nil
}

// AdminSetStorageLimit pone el tope de una persona (mb 0: vuelve al de la instalación) y lo deja en la auditoría.
func (s *Service) AdminSetStorageLimit(ctx context.Context, c Caller, handle string, mb int64) (store.User, error) {
	u, base, grant, err := s.AdminStorageLimit(ctx, c, handle)
	if err != nil {
		return u, err
	}
	if err := CheckStorageLimit(base, grant, mb); err != nil {
		return u, err
	}
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		action := audit.StorageLimitSet
		if mb == 0 {
			action = audit.StorageLimitCleared
			if err := q.DeleteStorageGrant(ctx, u.ID); err != nil {
				return err
			}
		} else {
			by := c.Actor.ID
			if err := q.SaveStorageGrant(ctx, store.SaveStorageGrantParams{UserID: u.ID, LimitMb: int32(mb), SetBy: &by}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{Action: action, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: map[string]any{"antes_mb": grant, "ahora_mb": mb, "instalacion_mb": base}}.By(c.Actor))
	})
	return u, err
}
