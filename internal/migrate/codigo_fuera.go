package migrate

import (
	"context"
	"errors"
	"log/slog"

	"jighub/internal/issueimport"
)

// PieceCode no es una pieza que se pida: encabeza las notas de lo que el código del origen tiene y el tronco no.
const PieceCode = "code"

// CodeLeft es lo del código del origen que no cabe en un tronco.
type CodeLeft struct {
	Main     string // la rama principal del origen
	URL      string // la página del repositorio
	Branches []Branch
	More     bool // hay más ramas de las que se nombran
	Merges   bool // la historia de la rama principal tiene fusiones, que el tronco no guarda como tales
}

type Branch struct{ Name, URL string }

// CodeDescriber lo cumple un Provider que sabe decirlo.
type CodeDescriber interface {
	CodeLeft(ctx context.Context) (CodeLeft, error)
}

// codeLeft anota en la migración las ramas y las fusiones que no están en el tronco. Es solo un aviso: si el origen no lo dice
// ahora (un límite, un fallo), la migración sigue igual. Los archivos que la subida deje fuera los dice «jig git upload» a quien
// sube.
func (r *runner) codeLeft(ctx context.Context) {
	d, ok := r.prov.(CodeDescriber)
	if !ok {
		return
	}
	left, err := d.CodeLeft(ctx)
	if err != nil {
		slog.WarnContext(ctx, "migrar: no se pudo mirar el código del origen", "migración", r.m.ID, "error", err)
		var wait *WaitError
		if errors.As(err, &wait) || errors.Is(err, issueimport.ErrBudget) { // callarlo parecería que no quedó nada fuera
			r.addNote(ctx, PieceCode, "…", "No se pudo mirar qué ramas y fusiones quedaron fuera: el origen puso un límite de peticiones", "", "") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		return
	}
	for _, b := range left.Branches {
		r.addNote(ctx, PieceCode, b.Name, "Rama del origen que no se trajo: el tronco sale de una sola rama", "", b.URL) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	if left.More {
		r.addNote(ctx, PieceCode, "…", "Hay más ramas en el origen que no se trajeron", "", left.URL) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	if left.Merges {
		r.addNote(ctx, PieceCode, left.Main, "Las fusiones quedan aplanadas: el tronco es una sola línea, un cambio tras otro", "", left.URL) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
}
