package tokens

// Último uso de las credenciales que no salen en «sesiones y aparatos» (internal/aparatos): los tokens de SCIM y los secretos
// de cliente de las aplicaciones. Los ve quien posee la organización o la aplicación.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
)

// CredentialUse es una credencial que vale y su último uso.
type CredentialUse struct {
	ID   uuid.UUID
	Kind string // CredScim o CredClientSecret
	Name string
	// Org es la organización dueña; vacío si es de una persona.
	Org     string
	Created time.Time
	// LastUsed cero: sin usar (o, en un secreto de aplicación, sin usar desde que se anota).
	LastUsed time.Time
	LastIP   string
}

// CredentialUses lista las credenciales de actor de esas dos clases. Las de una organización piden poder ver su estado de
// seguridad (org.security.read) con la credencial con la que se pide.
func (s *Service) CredentialUses(ctx context.Context, actor authz.Actor) ([]CredentialUse, error) {
	if actor.IsAnonymous() || actor.Disabled || !actor.IsHuman() {
		return nil, nil
	}
	inside := rls.Maintenance(ctx, "último uso de las credenciales de quien lo pide y de las organizaciones que posee") // idioma: no: motivo para los registros
	rows, err := s.pool.Query(inside, `
		WITH duenas AS (SELECT org_id FROM org_members WHERE user_id = $1 AND role = 'owner')
		SELECT c.id, c.clase, c.name, c.org_id, COALESCE(o.slug, ''), c.created_at, c.used_at, c.ip FROM (
			SELECT id, 'scim' AS clase, name, org_id, created_at, last_used_at AS used_at, COALESCE(last_used_ip, '') AS ip FROM scim_tokens
				WHERE org_id IN (SELECT org_id FROM duenas) AND revoked_at IS NULL AND expires_at > now()
			UNION ALL SELECT id, 'secreto_de_aplicacion', name, owner_org_id, created_at, secret_last_used_at, secret_last_used_ip FROM oauth_apps
				WHERE confidential AND (owner_user_id = $1 OR owner_org_id IN (SELECT org_id FROM duenas))
		) c LEFT JOIN organizations o ON o.id = c.org_id
		ORDER BY c.used_at DESC NULLS LAST, c.name, c.id LIMIT 500`, actor.ID)
	if err != nil {
		return nil, err
	}
	var (
		out           []CredentialUse
		x             CredentialUse
		org           *uuid.UUID
		created, used *time.Time
	)
	allowed := map[uuid.UUID]bool{}
	_, err = pgx.ForEachRow(rows, []any{&x.ID, &x.Kind, &x.Name, &org, &x.Org, &created, &used, &x.LastIP}, func() error {
		if org != nil {
			can, seen := allowed[*org]
			if !seen {
				can = s.az.Can(ctx, actor, authz.OrgSecurityRead, authz.OrgRes(*org))
				allowed[*org] = can
			}
			if !can {
				return nil
			}
		}
		y := x
		if created != nil {
			y.Created = *created
		}
		if used != nil {
			y.LastUsed = *used
		}
		out = append(out, y)
		return nil
	})
	return out, err
}
