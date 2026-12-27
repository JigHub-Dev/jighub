package autoria

// Un derivado es copia de su original hasta un @N: esos cambios son los mismos, con los mismos números, así que quién los
// propuso y con qué título sale de las propuestas del original. Solo de un original público: sus propuestas las ve
// cualquiera, y aquí no se sabe quién mira.

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// maxOrigenes corta la cadena de derivados de derivados.
const maxOrigenes = 5

type origen struct {
	id    uuid.UUID
	hasta int64 // último @N que es el mismo cambio que en ese original
}

// origenesPublicos son los originales de los que viene project cuyas propuestas se pueden enseñar, el más cercano primero. Se
// corta en el primero que no es público. Si no se puede leer, no hay ninguno: solo se pierde lo que se enseña al lado.
func origenesPublicos(ctx context.Context, q store.Querier, project uuid.UUID) []origen {
	p, err := q.GetProjectByID(ctx, project)
	if err != nil || p.OriginProjectID == nil {
		return nil
	}
	ctx = rls.Maintenance(ctx, "autoría: quién propuso, en un original público, lo que un derivado copió de él") // idioma: no (motivo interno de RLS)
	var out []origen
	hasta := int64(-1)
	for len(out) < maxOrigenes && p.OriginProjectID != nil && p.OriginTx != nil {
		if hasta < 0 || *p.OriginTx < hasta {
			hasta = *p.OriginTx
		}
		if p, err = q.GetProjectByID(ctx, *p.OriginProjectID); err != nil {
			slog.WarnContext(ctx, "no se pudo leer el original de un derivado", "error", err)
			break
		}
		if p.Visibility != authz.VisPublic || p.QuarantinedAt.Valid {
			break
		}
		out = append(out, origen{p.ID, hasta})
	}
	return out
}
