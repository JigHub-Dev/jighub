package proposals

// Abrir dos veces lo mismo no crea dos propuestas. «El mismo origen y destino» es: la misma cuenta, el mismo proyecto (y, si va
// encadenada, la misma de debajo) y, desde un derivado, el mismo derivado, tronco y comienzo del rango; con archivos o un parche,
// que no tienen origen, el mismo título. Si dice lo mismo se devuelve la abierta; con cambios distintos no se abre ni se toca
// ninguna y se dice que suba una versión. Solo se miran las propias: nunca se revela la de otra cuenta.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// AlreadyOpenError: quien envía ya tiene abierta una propuesta del mismo origen que no dice lo mismo. No se guardó nada.
type AlreadyOpenError struct {
	Number int
	msg    *Error
}

func (e *AlreadyOpenError) Error() string { return e.msg.Msg }
func (e *AlreadyOpenError) Unwrap() error { return e.msg }

func alreadyOpen(number int, format string, args ...any) error {
	return &AlreadyOpenError{Number: number, msg: &Error{Msg: fmt.Sprintf(format, args...)}}
}

// errRepeated deshace la transacción de Create: ya estaba abierta.
var errRepeated = errors.New("propuestas: ya estaba abierta")

// sameOrigin son las propuestas abiertas de u que salen de donde saldría in.
func sameOrigin(ctx context.Context, q store.Querier, p store.Project, u store.User, in Input, title string) ([]store.Proposal, error) {
	mine, err := q.ListOpenProposalsByAuthor(ctx, store.ListOpenProposalsByAuthorParams{ProjectID: p.ID, AuthorID: &u.ID})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(mine, func(r store.Proposal) bool {
		below := 0
		if r.BelowNumber != nil {
			below = int(*r.BelowNumber)
		}
		if below != in.On {
			return true
		}
		if src := in.Source; src != nil {
			return r.SourceProjectID == nil || *r.SourceProjectID != src.Project.ID || r.SourceTrunk != src.Trunk ||
				r.SourceFromTx == nil || uint64(*r.SourceFromTx) != src.From
		}
		return r.SourceProjectID != nil || r.Title != title
	}), nil
}

// compareChanges dice si la versión guardada deja lo mismo que changes y si tocan alguna ruta en común.
func compareChanges(files []store.ListProposalFilesRow, changes []Change) (same, touches bool) {
	had := make(map[string]store.ListProposalFilesRow, len(files))
	for _, f := range files {
		had[f.Path] = f
	}
	same = len(files) == len(changes)
	for _, c := range changes {
		f, ok := had[c.Path]
		touches = touches || ok
		same = same && ok && f.OldPath == c.OldPath && f.Op == c.Op && f.Executable == c.Executable && f.NewHash == c.NewHash
	}
	return same, touches
}

// repeated busca entre las de sameOrigin la que ya deja lo que trae changes. Sin ninguna, si otra es la misma con otros cambios
// devuelve un *AlreadyOpenError; nil y nil: es otra propuesta.
func (s *Service) repeated(ctx context.Context, q store.Querier, p store.Project, u store.User, in Input, title string, changes []Change) (*store.Proposal, error) {
	open, err := sameOrigin(ctx, q, p, u, in, title)
	if err != nil {
		return nil, err
	}
	var other *store.Proposal
	for i, r := range open {
		rev, err := q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: r.ID, Rev: r.Rev})
		if err != nil {
			return nil, err
		}
		files, err := q.ListProposalFiles(ctx, rev.ID)
		if err != nil {
			return nil, err
		}
		same, touches := compareChanges(files, changes)
		if same {
			return &open[i], nil
		}
		// Una parte de una repartida lleva el origen entero, no solo lo suyo: que no coincida no dice nada.
		if other == nil && r.SplitGroup == nil && (in.Source != nil || touches) {
			other = &open[i]
		}
	}
	if other == nil {
		return nil, nil
	}
	n, v := int(other.Number), int(other.Rev)
	if in.Source != nil {
		more := ""
		if other.SourceToTx != nil {
			more = fmt.Sprintf(" Si es otro cambio, propón solo lo nuevo (desde @%d).", *other.SourceToTx)
		}
		return nil, alreadyOpen(n, "Ya tienes abierta la propuesta #%d desde ese derivado y lo que envías trae cambios distintos: no se abrió otra ni se cambió la #%d. "+
			"Súbelo como versión nueva (en la web, «Subir una versión»; en jh, `proponer --propuesta %d --de %d`; por MCP, propose_change con proposal=%d y version=%d).%s", n, n, n, v, n, v, more)
	}
	return nil, alreadyOpen(n, "Ya tienes abierta la propuesta #%d con ese título y archivos en común, y lo que envías trae cambios distintos: no se abrió otra ni se cambió la #%d. "+
		"Súbelo como versión nueva (en la web, «Subir una versión»; en jh, `propuesta version … %d --de %d`; por MCP, propose_change con proposal=%d y version=%d). "+
		"Si es otro cambio, ponle otro título.", n, n, n, v, n, v)
}

// already devuelve la que ya estaba abierta. Lo escrito que no dice lo mismo no se da por guardado: se dice dónde cambiarlo.
func (s *Service) already(ctx context.Context, p store.Project, u store.User, row store.Proposal, in Input, title string) (Proposal, error) {
	n := int(row.Number)
	if row.Title != title {
		return Proposal{}, alreadyOpen(n, "Ya tienes abierta la propuesta #%d con esos mismos cambios y otro título: no se abrió otra. Para cambiar el título o la descripción, edita la #%d.", n, n)
	}
	// Quien pide borrador no lo consigue repitiendo: la lista no se pasa a borrador sola, y se dice cómo.
	if in.Draft && !row.Draft {
		return Proposal{}, alreadyOpen(n, "Ya tienes abierta la propuesta #%d con esos mismos cambios y lista para revisar: no se abrió otra ni se pasó a borrador. "+
			"Para dejarla en borrador: en la web, «Volver a borrador»; en jh, `propuesta borrador … %d`; por MCP, set_proposal_state con action=draft.", n, n)
	}
	if body := written(in.Body); body != "" {
		sub := Subject(s.cp(ctx, p), n)
		had, err := s.q.GetDescriptionBody(ctx, store.GetDescriptionBodyParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Proposal{}, err
		}
		switch written(had) {
		case body:
		case "": // dos a la vez y la primera aún no la guardó, o se quedó sin ella: se guarda
			if err := s.conv.SetDescription(conv.Charged(ctx), sub, convActor(u), in.Body); err != nil {
				return Proposal{}, err
			}
		default:
			return Proposal{}, alreadyOpen(n, "Ya tienes abierta la propuesta #%d con esos mismos cambios y otra descripción: no se abrió otra ni se guardó tu texto. Para cambiarla, edita la #%d.", n, n)
		}
	}
	pr, err := s.Get(ctx, p, n)
	pr.AlreadyOpen = true
	return pr, err
}

// written es un texto sin lo que cambia al guardarlo.
func written(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
