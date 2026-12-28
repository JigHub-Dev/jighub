package api

// Cómo se enseña un cambio unido desde una propuesta, igual que en la web y por el mismo punto (autoria.Firmas y
// autoria.Titular): `agent` es quien la propuso, el motivo lleva delante el título y aparte van quién la unió y quién más
// aportó. MCP y `jh` leen de aquí. Solo para enseñar: permisos, topes y auditoría no pasan por aquí.

import (
	"context"
	"log/slog"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/firmado"
	"jighub/internal/mensaje"
)

// signedJSON va en un cambio de principal que entró al unir una propuesta.
type signedJSON struct {
	Proposal int `json:"proposal,omitempty"`
	firmado.Otros
}

// shown son los campos de una fila de cambio que se firman; motive y signed, nil si la fila no los lleva.
type shown struct {
	tx            uint64
	agent, motive *string
	signed        *signedJSON
}

// signRows firma y titula las filas de cambios de un proyecto, con una consulta para cada cosa. En otro tronco solo se titula:
// sus @N no son los de las propuestas.
func signRows[T any](ctx context.Context, a *API, project uuid.UUID, rows []T, of func(*T) shown) {
	var motives []autoria.Motivo
	var before []string
	for i := range rows {
		if m := of(&rows[i]).motive; m != nil {
			motives = append(motives, autoria.Motivo{ProjectV: project, Texto: m})
			before = append(before, *m)
		}
	}
	if len(motives) > 0 {
		if err := autoria.Titular(ctx, a.d.Q, motives); err != nil {
			slog.WarnContext(ctx, "api: no se pudieron leer los títulos de las propuestas", "error", err)
		}
		for i, m := range motives {
			if *m.Texto != before[i] { // el título lo escribe una persona: sin correos, como en la web
				*m.Texto = mensaje.SinCorreos(*m.Texto)
			}
		}
	}
	autoria.Firmar(ctx, a.d.Q, project, rows, func(r *T) uint64 { return of(r).tx }, func(r *T, f autoria.Firma) {
		x := of(r)
		if x.agent != nil {
			*x.agent = f.Autor
		}
		if x.signed != nil {
			*x.signed = signedJSON{Proposal: f.Propuesta, Otros: firmado.Otros{MergedBy: f.UnidaPor, CoAuthors: f.Con, ApprovedBySuggester: f.AprobadaPorSugerencia}}
		}
	})
}

// signSymbols firma el último cambio de definiciones y usos; los que faltan llegan como nil.
func (a *API) signSymbols(ctx context.Context, project uuid.UUID, last ...*symbolChangeJSON) {
	last = slices.DeleteFunc(last, func(c *symbolChangeJSON) bool { return c == nil })
	signRows(ctx, a, project, last, func(c **symbolChangeJSON) shown { return shown{(*c).Tx, &(*c).Agent, &(*c).Motive, &(*c).signedJSON} })
}

func (a *API) signChanges(ctx context.Context, project uuid.UUID, list []changeJSON) {
	signRows(ctx, a, project, list, func(c *changeJSON) shown { return shown{c.Tx, &c.Agent, &c.Motive, &c.signedJSON} })
}
