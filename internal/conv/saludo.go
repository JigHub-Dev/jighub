package conv

// El aviso del saludo a quien contribuye por primera vez (web/saludo.go): el proyecto que escribió un saludo lo deja en la
// bandeja de quien abre lo primero suyo, una sola vez. Va sin correo ni teléfono (no está en las listas de InsertNotice ni de
// push) y sin el texto del archivo: el saludo se lee en vivo, con los permisos de ese momento.

import (
	"context"

	"github.com/google/uuid"
)

// NoticeWelcome es el tipo de ese aviso.
const NoticeWelcome = "welcome"

// Welcome avisa a la cuenta userID, persona o agente, de que el proyecto de sub tiene un saludo para ella. Si ya se lo dio en
// este proyecto, no hace nada.
func (s *Service) Welcome(ctx context.Context, sub Subject, userID uuid.UUID) error {
	var given bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM conv_notices WHERE project_id = $1 AND recipient_user_id = $2 AND kind = $3)`,
		sub.Project.ID, userID, NoticeWelcome).Scan(&given); err != nil || given {
		return err
	}
	project := sub.Project.OrgSlug + "/" + sub.Project.Slug
	return s.Notify(ctx, sub, &userID, "", NoticeWelcome, Actor{Kind: "system", Name: project},
		"Hay un saludo para quien llega: léelo aquí o con jh contribuir "+project+".")
}
