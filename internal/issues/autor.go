package issues

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Por qué quien abrió un issue no puede reabrirlo o reescribirlo (D36).
var (
	ErrNotAuthor    = errors.New("solo quien abrió el issue o quien mantiene el proyecto puede cambiarlo")
	ErrAuthorEdit   = errors.New("el issue está bloqueado: puedes borrar tus comentarios, pero no editarlos")
	ErrAuthorLocked = errors.New("el issue está bloqueado: solo quien mantiene el proyecto puede reabrirlo o cambiar su título y descripción")
	ErrAuthorClosed = errors.New("el issue lo cerró otra persona: solo quien mantiene el proyecto puede reabrirlo o cambiar su título y descripción")
	ErrAuthorReason = errors.New("para reabrir un issue que cerró un cambio, escribe en un comentario qué sigue fallando")
	ErrAuthorMoved  = errors.New("el issue se transfirió a otro proyecto: aquí solo lo cambia quien mantiene el proyecto")
)

// Rights dice si se puede reescribir un issue (título y descripción), reabrirlo y editar en él los comentarios propios: nil es
// que sí. Borrarlos se puede siempre.
type Rights struct {
	Rewrite, Reopen, EditComments error
	// NeedsReason: puede reabrirlo, pero solo con un comentario que diga qué sigue fallando (lo había cerrado un cambio).
	NeedsReason bool
}

// RightsOf es la única regla de D36; la web, la API y /mcp la aplican antes de SetTitle, de escribir la descripción y de Reopen.
// Con triaje (project.land) se puede siempre. Sin él, en un issue bloqueado (él o su conversación) nadie edita sus comentarios, y
// para reescribir o reabrir hace falta haberlo abierto, que no esté bloqueado ni transferido y, si está cerrado, que lo haya cerrado esa misma cuenta a mano o un cambio (`fixes #N`, y entonces
// con NeedsReason). Lo que cerró a mano otra persona, no; si no se sabe quién fue, tampoco. Un cierre por un cambio se distingue
// por closed_by_tx, no por el nombre: el agente de jig que firma el land puede llamarse como cualquiera. En un issue abierto,
// Reopen es ErrState. Con el bloqueo, quien lo abrió tampoco edita sus comentarios (EditComments). Cerrarlo sí puede: la pantalla le avisa antes de que no podrá reabrirlo.
// Que la cuenta pueda comentar en el proyecto lo comprueba quien llama.
func (s *Service) RightsOf(ctx context.Context, p conv.Project, i Issue, actor conv.Actor, triage bool) (Rights, error) {
	r, err := s.rightsOf(ctx, p, i, actor, triage)
	if err != nil || i.Open() {
		return r, err
	}
	// Convertido en discusión no se reabre, tampoco con triaje: el trabajo sigue allí.
	if err := s.notConverted(ctx, p, i.Number); errors.Is(err, ErrConverted) {
		r.Reopen, r.NeedsReason = err, false
	} else if err != nil {
		return Rights{}, err
	}
	return r, nil
}

func (s *Service) rightsOf(ctx context.Context, p conv.Project, i Issue, actor conv.Actor, triage bool) (Rights, error) {
	var r Rights
	if i.Open() {
		r.Reopen = ErrState
	}
	if triage {
		return r, nil
	}
	neither := func(why error) Rights {
		r.Rewrite = why
		if !i.Open() {
			r.Reopen = why
		}
		return r
	}
	locked := i.Locked
	if !locked {
		lock, err := s.conv.LockOf(ctx, Subject(p, i.Number))
		if err != nil {
			return Rights{}, err
		}
		locked = lock != nil
	}
	if locked {
		r.EditComments = ErrAuthorEdit
	}
	if actor.UserID == nil || i.AuthorID == nil || *actor.UserID != *i.AuthorID {
		return neither(ErrNotAuthor), nil
	}
	if locked {
		return neither(ErrAuthorLocked), nil
	}
	_, err := s.q.GetIssueTransferFrom(ctx, store.GetIssueTransferFromParams{FromProjectID: p.ID, FromNumber: int32(i.Number)})
	if err == nil {
		return neither(ErrAuthorMoved), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Rights{}, err
	}
	// Los nombres de cuenta no se cambian ni los comparten dos cuentas vivas: closed_by con el de quien pide es un cierre suyo.
	switch {
	case i.Open():
	case i.ClosedByTx != 0:
		r.NeedsReason = true
	case ClosedByOther(i.ClosedBy, actor.Name):
		return neither(ErrAuthorClosed), nil
	}
	return r, nil
}

// ClosedByOther es la parte de D36 que comparten issues y discusiones: lo que cerró a mano otra cuenta (o no se sabe quién) no lo
// reabre ni lo reescribe quien lo abrió.
func ClosedByOther[T comparable](closedBy, me T) bool {
	var unknown T
	return closedBy == unknown || closedBy != me
}
