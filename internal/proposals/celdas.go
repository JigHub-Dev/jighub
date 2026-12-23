package proposals

// Las dos versiones de un archivo de la versión actual de una propuesta, para compararlas por celdas
// (docs/diseno/CAMBIOS-POR-CELDAS.md). Lo que quedaría está guardado; lo de antes se lee de la base en jig y solo vale si su
// huella es la que se anotó al subirla: así no sale nada que no sea lo que la propuesta cambió.

import (
	"context"
	"log/slog"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// FileSides son las dos versiones de un archivo. nil es «no existe en ese lado»; Why dice por qué no se pueden comparar.
type FileSides struct {
	OldPath       string
	Before, After []byte
	Why           string
}

// ReserveSides es ReserveView más extra, lo que cueste comparar. Dentro de ella FileSides no toma nada más.
func (s *Service) ReserveSides(ctx context.Context, pr Proposal, extra int64) (context.Context, func(), error) {
	n, err := s.storedBytesOf(ctx, pr)
	if err != nil {
		return ctx, nil, err
	}
	return tope.Heavy.Reserve(ctx, min(viewWeight(n)+extra, tope.Heavy.Max()))
}

// ReserveCompareSides es ReserveCompare más extra: la versión from y la actual, para comparar un archivo por celdas.
func (s *Service) ReserveCompareSides(ctx context.Context, pr Proposal, from int, extra int64) (context.Context, func(), error) {
	now, err := s.storedBytesOf(ctx, pr)
	if err != nil {
		return ctx, nil, err
	}
	old := pr
	old.Rev = from
	then, err := s.storedBytesOf(ctx, old)
	if err != nil {
		return ctx, nil, err
	}
	return tope.Heavy.Reserve(ctx, min(viewWeight(now+then)+extra, tope.Heavy.Max()))
}

// CompareFileSides son las dos versiones de path entre la versión from y la actual: Before como lo deja from y After como lo
// deja la actual, según las mismas reglas que Compare; found es false si entre las dos queda igual o ninguna lo toca. mixed es
// MixedNote. Lee de jig: quien llama exige sesión y aparta la memoria con ReserveCompareSides.
func (s *Service) CompareFileSides(ctx context.Context, p store.Project, pr Proposal, from int, path string, limit int) (out FileSides, mixed, found bool, err error) {
	var a, b verSide
	joined := false
	cmp, err := s.compare(ctx, p, pr, from, path, func(x, y verSide) { a, b, joined = x, y, true })
	switch {
	case err != nil:
		return out, false, false, err
	case cmp.Why != "":
		return FileSides{OldPath: path, Why: cmp.Why}, false, true, nil
	case path == "" || len(cmp.Files) != 1:
		return out, false, false, nil
	}
	f := cmp.Files[0]
	switch {
	case f.Missing != "":
		return FileSides{OldPath: path, Why: f.Missing}, false, true, nil
	case !joined: // sale tal como lo guardó la actual: su base contra lo que deja
		out, found, err = s.FileSides(ctx, p, pr, path, limit)
		return out, false, found, err
	}
	out.OldPath = path
	if len(a.content) > limit || len(b.content) > limit {
		out.Why = "El archivo es demasiado grande para compararlo por celdas."
		return out, f.Mixed, true, nil
	}
	whole := func(v verSide) []byte {
		if v.exists && v.content == nil {
			return []byte{}
		}
		if !v.exists {
			return nil
		}
		return v.content
	}
	out.Before, out.After = whole(a), whole(b)
	return out, f.Mixed, true, nil
}

// FileSides lee las dos versiones de path, de limit bytes como mucho cada una; found es false si la versión actual no lo toca.
// Lee de jig: quien llama exige sesión, además de poder ver la propuesta, y aparta la memoria con ReserveSides.
func (s *Service) FileSides(ctx context.Context, p store.Project, pr Proposal, path string, limit int) (out FileSides, found bool, err error) {
	r, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return out, false, err
	}
	rows, err := s.q.ListProposalChangesFull(ctx, r.ID)
	if err != nil {
		return out, false, err
	}
	held := 0
	var row *store.ProposalChange
	for i := range rows {
		held += len(rows[i].NewContent) + len(rows[i].Diff)
		if row == nil && rows[i].Path == path {
			row = &rows[i]
		}
	}
	if row == nil {
		return out, false, nil
	}
	out.OldPath = row.Path
	if row.OldPath != "" {
		out.OldPath = row.OldPath
	}
	switch {
	case row.PurgedBytes != nil:
		out.Why = "La copia de los archivos se borró para liberar espacio: no se puede comparar por celdas."
		return out, true, nil
	case len(row.NewContent) > limit:
		out.Why = "El archivo es demasiado grande para compararlo por celdas."
		return out, true, nil
	}
	if row.Op != "delete" {
		out.After = row.NewContent
		if out.After == nil {
			out.After = []byte{}
		}
	}
	if row.Op == "add" {
		return out, true, nil
	}
	const unread = "No se pudo leer del tronco la versión de la que partió la propuesta."
	// Para jig, 0 es la punta. Un proyecto en duda o desenlazado puede tener hoy en ese nombre el código de otro.
	if r.BaseTx <= 0 || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		out.Why = unread
		return out, true, nil
	}
	// Encadenada: la base es el tronco más lo de las de debajo tal como estaban en ese @N.
	ctx, err = s.overBase(ctx, p, pr, uint64(r.BaseTx))
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se pudo rehacer lo de debajo para comparar por celdas", "proyecto", p.Slug, "cambio", r.BaseTx, "error", err)
		out.Why = unread
		return out, true, nil
	}
	b, _, there, err := s.readHolding(jigd.WithTrunk(ctx, jigd.Principal), held, p.JigdProject, uint64(r.BaseTx), out.OldPath)
	switch {
	case err != nil:
		slog.WarnContext(ctx, "propuestas: no se pudo leer la base para comparar por celdas", "proyecto", p.Slug, "cambio", r.BaseTx, "error", err)
		out.Why = unread
	case !there || hashOf(b) != row.BaseHash:
		out.Why = unread
	case len(b) > limit:
		out.Why = "El archivo es demasiado grande para compararlo por celdas."
	default:
		out.Before = b
		if out.Before == nil {
			out.Before = []byte{}
		}
	}
	return out, true, nil
}
