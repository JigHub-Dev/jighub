package api

// La señal «busca ayuda» en Explorar y en el perfil de una organización (internal/community/busca_ayuda.go).

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

type helpWantedJSON struct {
	Project string `json:"project"` // organización/proyecto
	Tasks   int    `json:"tasks"`   // tareas para empezar libres
}

// helpViewer es la raíz de quien mira, para no contar las tareas de cuentas que bloqueó; nil sin cuenta.
func (a *API) helpViewer(ctx context.Context, c caller) *uuid.UUID {
	u := a.viewer(ctx, c)
	if u == nil {
		return nil
	}
	root := community.Root(*u)
	return &root
}

// markHelpWanted pone las tareas libres en las tarjetas de Explorar; cards e items van en el mismo orden (exploreItems).
func (a *API) markHelpWanted(ctx context.Context, c caller, com *community.Service, cards []community.Card, items []exploreProjectJSON) error {
	ids := make([]uuid.UUID, len(cards))
	for i, cd := range cards {
		ids[i] = cd.Project.ID
	}
	n, err := com.HelpWanted(ctx, ids, a.helpViewer(ctx, c))
	if err != nil {
		return err
	}
	for i := range items {
		if i < len(ids) {
			items[i].HelpWanted = n[ids[i]]
		}
	}
	return nil
}

// orgHelpWanted son los proyectos de la organización que buscan ayuda, entre los que quien llama puede leer.
func (a *API) orgHelpWanted(ctx context.Context, c caller, com *community.Service, org store.Organization, visible []store.Project) ([]helpWantedJSON, error) {
	var ids []uuid.UUID
	slugs := map[uuid.UUID]string{}
	for _, p := range visible {
		if p.OrgID == org.ID {
			ids = append(ids, p.ID)
			slugs[p.ID] = org.Slug + "/" + p.Slug
		}
	}
	n, err := com.HelpWanted(ctx, ids, a.helpViewer(ctx, c))
	if err != nil {
		return nil, err
	}
	var out []helpWantedJSON
	for id, tasks := range n {
		out = append(out, helpWantedJSON{Project: slugs[id], Tasks: tasks})
	}
	slices.SortFunc(out, func(x, y helpWantedJSON) int { return strings.Compare(x.Project, y.Project) })
	return out, nil
}
