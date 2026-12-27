package conv

// El issue que se abre de un incidente nombra las pruebas como las da el verificador, y el que se guardó antes de taparlas al
// escribir las conserva tal cual: a quien no es miembro su descripción se le enseña tapada. Lo guardado no se toca.

import (
	"context"

	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// descripcionVista es body, el texto de c o de una versión suya, como lo lee quien mira en ctx.
func (s *Service) descripcionVista(ctx context.Context, c store.ConvComment, body string) string {
	if c.Role != "description" || c.SubjectKind != "issue" {
		return body
	}
	shown := tapado.Para(ctx, c.ProjectID, body)
	if shown == body {
		return body
	}
	all := rls.Maintenance(ctx, "claves tapadas: si el issue es el de un incidente") // idioma: no: motivo interno de RLS
	var ofIncident bool
	err := s.pool.QueryRow(all, `SELECT EXISTS (SELECT 1 FROM incident_issues WHERE project_id = $1 AND issue_number::text = $2)`,
		c.ProjectID, c.SubjectKey).Scan(&ofIncident)
	if err == nil && !ofIncident { // sin poder saberlo, va tapado
		return body
	}
	return shown
}
