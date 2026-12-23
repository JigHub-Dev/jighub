package issues

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// La papelera de un proyecto: lo que los agentes quitaron (etiquetas, hitos, filtros, reglas, repeticiones, plantillas y
// categorías). La reparte este servicio, que ya tiene la conexión y el cupo; quién puede ver y restaurar cada tipo lo decide
// quien llama (api/proyecto_papelera.go).

func trashScope(p store.Project) papelera.Scope { return papelera.Scope{Org: p.OrgID, Project: p.ID} }

// Removed es lo que hay en la papelera del proyecto.
func (s *Service) Removed(ctx context.Context, p store.Project) ([]papelera.Entry, error) {
	return papelera.List(ctx, s.pool, trashScope(p))
}

// RemovedEntry es una entrada de la papelera del proyecto.
func (s *Service) RemovedEntry(ctx context.Context, p store.Project, id uuid.UUID) (papelera.Entry, error) {
	return papelera.Get(ctx, s.pool, trashScope(p), id)
}

// RestoreRemoved devuelve al proyecto una cosa de su papelera.
func (s *Service) RestoreRemoved(ctx context.Context, p store.Project, id uuid.UUID) (papelera.Entry, error) {
	return papelera.Restore(ctx, s.pool, trashScope(p), id)
}

// PurgeRemoved la elimina para siempre y libera el cupo que seguía contando; a un agente, papelera.ErrPeople.
func (s *Service) PurgeRemoved(ctx context.Context, p store.Project, by authz.Actor, id uuid.UUID) error {
	e, err := papelera.Purge(ctx, s.pool, trashScope(p), id, by)
	if err != nil || e.Held == 0 {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		return s.conv.ReleaseIn(ctx, q, p.ID, uuid.Nil, e.Held)
	})
}

// La papelera de la organización: tipos de issue (y, por accounts, propiedades de proyecto).

func orgScope(org uuid.UUID) papelera.Scope { return papelera.Scope{Org: org} }

// RemovedOrg es lo que hay en la papelera de la organización.
func (s *Service) RemovedOrg(ctx context.Context, org uuid.UUID) ([]papelera.Entry, error) {
	return papelera.List(ctx, s.pool, orgScope(org))
}

// RemovedOrgEntry es una entrada de la papelera de la organización.
func (s *Service) RemovedOrgEntry(ctx context.Context, org, id uuid.UUID) (papelera.Entry, error) {
	return papelera.Get(ctx, s.pool, orgScope(org), id)
}

// RestoreRemovedOrg devuelve a la organización una cosa de su papelera.
func (s *Service) RestoreRemovedOrg(ctx context.Context, org, id uuid.UUID) (papelera.Entry, error) {
	return papelera.Restore(ctx, s.pool, orgScope(org), id)
}

// PurgeRemovedOrg la elimina para siempre; a un agente, papelera.ErrPeople.
func (s *Service) PurgeRemovedOrg(ctx context.Context, org uuid.UUID, by authz.Actor, id uuid.UUID) error {
	_, err := papelera.Purge(ctx, s.pool, orgScope(org), id, by)
	return err
}
