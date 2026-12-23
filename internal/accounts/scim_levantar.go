package accounts

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// LiftScimMark levanta la marca de baja que el proveedor de identidad dejó sobre un correo en la organización, y dice si
// había una vigente. Solo un dueño de la organización: org.security lo tiene también la administración de la instalación, y
// aquí no basta. Actúa sobre la huella del correo en esta organización, sin buscar cuentas fuera de ella. Si queda un registro
// SCIM desactivado con ese correo: con algún token SCIM vigente no se levanta; sin ninguno, el registro deja de cerrar el paso
// en la misma transacción. Que la petición venga con la identidad confirmada lo exige la web.
func (s *Service) LiftScimMark(ctx context.Context, c Caller, org store.Organization, email string) (bool, error) {
	if err := s.must(ctx, c, authz.OrgSecurity, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return false, err
	}
	email = strings.TrimSpace(email)
	masked := notify.MaskEmail(email) // en la auditoría y en el aviso: de una cuenta borrada no se guarda el correo
	if masked == "" || len(email) > 254 {
		return false, invalid("Escribe el correo completo, como ana@example.com.")
	}
	lifted := false
	can := s.allowed(c, authz.OrgSecurity, authz.OrgRes(org.ID), org.ID, "org", org.Slug)
	err := s.locked(ctx, org.ID, can, nil, func(ctx context.Context, q *store.Queries) error {
		role, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: c.Actor.ID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && role != string(authz.RoleOwner)) {
			return errStale
		}
		if err != nil {
			return err
		}
		still, err := q.ScimCorreoSigueDeBaja(ctx, store.ScimCorreoSigueDeBajaParams{OrgID: org.ID, Email: email})
		if err != nil {
			return err
		}
		var loosened int64
		if still {
			tokens, err := q.CountActiveScimTokens(ctx, org.ID)
			if err != nil {
				return err
			}
			if tokens > 0 {
				return conflict("No se levanta: tu proveedor de identidad sigue teniendo desactivado ese correo en la organización. " +
					"Para que vuelva, reactívalo en el proveedor. Si ya no usas SCIM, revoca sus tokens y repítelo.")
			}
			if loosened, err = q.ScimSoltarBajaDeCorreo(ctx, store.ScimSoltarBajaDeCorreoParams{OrgID: org.ID, Email: email}); err != nil {
				return err
			}
		}
		n, err := q.ScimLevantarBajaDeCorreo(ctx, store.ScimLevantarBajaDeCorreoParams{OrgID: org.ID, Email: email})
		if err != nil || (n == 0 && loosened == 0) {
			return err
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.ScimMarkLifted, ResourceKind: "scim_baja", ResourceID: masked, IP: c.IP,
			Detail: map[string]any{"correo": masked, "registros_scim_sin_efecto": loosened}}.By(c.Actor)); err != nil {
			return err
		}
		owners, err := q.ListTransferNotified(ctx, []uuid.UUID{org.ID}) // las personas dueñas, activas
		if err != nil {
			return err
		}
		for _, handle := range owners {
			if handle == c.Actor.Handle {
				continue
			}
			if err := audit.Write(ctx, q, audit.Event{Action: audit.ScimMarkNotice, ResourceKind: "user", ResourceID: handle,
				Detail: map[string]any{"organización": org.Slug, "por": c.Actor.Handle, "correo": masked}}); err != nil {
				return err
			}
		}
		lifted = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return lifted, nil
}
