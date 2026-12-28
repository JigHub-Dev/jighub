package debajo

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/firmado"
	"jighub/internal/mensaje"
	"jighub/internal/store"
)

// Firmar pone en lo que entró debajo lo mismo que las demás listas (autoria): de lo unido desde una propuesta, el título, quien
// la propuso y quien la unió. Es solo para enseñar y va después de Look: qué se da por propio (Watch.Except) sigue siendo cosa
// de quien lo entró. En otro tronco no firma nada.
func Firmar(ctx context.Context, q store.Querier, project uuid.UUID, changes []UnderChange) {
	motives := make([]autoria.Motivo, len(changes))
	before := make([]string, len(changes))
	for i := range changes {
		motives[i], before[i] = autoria.Motivo{ProjectV: project, Texto: &changes[i].Motive}, changes[i].Motive
	}
	if len(motives) > 0 {
		if err := autoria.Titular(ctx, q, motives); err != nil {
			slog.WarnContext(ctx, "debajo: no se pudieron leer los títulos de las propuestas", "error", err)
		}
		for i := range changes {
			if changes[i].Motive != before[i] { // el título lo escribe una persona
				changes[i].Motive = mensaje.SinCorreos(changes[i].Motive)
			}
		}
	}
	autoria.Firmar(ctx, q, project, changes, func(c *UnderChange) uint64 { return c.Tx }, func(c *UnderChange, f autoria.Firma) {
		c.Agent, c.Proposal, c.Otros = f.Autor, f.Propuesta, firmado.Otros{MergedBy: f.UnidaPor, CoAuthors: f.Con, ApprovedBySuggester: f.AprobadaPorSugerencia}
	})
}
