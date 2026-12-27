package parte

// Lo que se quiere saber por la mañana de cada rojo: quién lo llevó, cuánto duró y qué dejó escrito. Sale de lo que jighub
// guarda del incidente; el parte es de miembros, así que las notas se pueden enseñar.

import (
	"context"
	"strings"
	"time"

	"jighub/internal/store"
	"jighub/internal/textos"
)

// redPeople pone en cada incidente del parte quién lo tomó y su última nota, que es la de cierre si la escribieron.
func (g *one) redPeople() {
	if len(g.out.Red) == 0 {
		return
	}
	owners, err := g.Q.ListIncidentOwners(g.ctx, g.p.ID)
	if err != nil {
		g.missing(textos.EnjambreAccesoRojoQuienes.T(g.ctx), err)
		return
	}
	for i := range g.out.Red {
		x := &g.out.Red[i]
		for _, o := range owners {
			if o.IncidentID == x.ID {
				x.Owner = o.Handle
			}
		}
		n, err := g.Q.CountNotesOfIncident(g.ctx, store.CountNotesOfIncidentParams{ProjectID: g.p.ID, IncidentID: x.ID})
		if err != nil {
			g.missing(textos.EnjambreAccesoRojoNotas.T(g.ctx), err)
			return
		}
		if n == 0 {
			continue
		}
		last, err := g.Q.ListIncidentNotes(g.ctx, store.ListIncidentNotesParams{ProjectID: g.p.ID, IncidentID: x.ID, MaxRows: 1, Skip: n - 1})
		if err != nil {
			g.missing(textos.EnjambreAccesoRojoNotas.T(g.ctx), err)
			return
		}
		for _, note := range last {
			x.Note = Line(note.Body)
			if note.AuthorHandle != nil {
				x.NoteBy = *note.AuthorHandle
			}
		}
	}
}

// Lasted es cuánto estuvo en rojo, o vacío si sigue abierto o jig no guardó el cierre.
func (r Red) Lasted() string {
	if r.Open || r.Closed.IsZero() || r.Closed.Before(r.Opened) {
		return ""
	}
	return strings.TrimSuffix(r.Closed.Sub(r.Opened).Round(time.Minute).String(), "0s")
}

// Who es la frase de quién lo llevó; con el rojo abierto y sin dueño, que nadie lo ha tomado.
func (r Red) Who(ctx context.Context) string {
	switch {
	case r.Owner != "" && r.Open:
		return textos.EnjambreAccesoRojoLoTiene.T(ctx, r.Owner)
	case r.Owner != "":
		return textos.EnjambreAccesoRojoLoLlevo.T(ctx, r.Owner)
	case r.Open:
		return textos.EnjambreAccesoRojoNadie.T(ctx)
	}
	return ""
}

// LastNote es la última nota con quien la escribió.
func (r Red) LastNote(ctx context.Context) string {
	switch {
	case r.Note == "":
		return ""
	case r.NoteBy == "":
		return textos.EnjambreAccesoRojoUltimaNota.T(ctx, r.Note)
	}
	return textos.EnjambreAccesoRojoUltimaNotaDe.T(ctx, r.NoteBy, r.Note)
}
