package vcodigo

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

// ReplaceOrgProject es un proyecto de la lista y, si se miró, lo que cambiaría en él.
type ReplaceOrgProject struct {
	Slug, Name     string
	Chosen, Looked bool
	Tx             uint64
	Files, Matches int
	Detail, Href   string
	Note           string // lo que se salta; no impide proponer
}

// Ready dice que en este proyecto se puede abrir la propuesta.
func (p ReplaceOrgProject) Ready() bool {
	return p.Looked && p.Tx > 0 && p.Matches > 0 && p.Detail == ""
}

// ReplaceOrgVM es el formulario de varios proyectos.
type ReplaceOrgVM struct {
	vbase.Page
	Action, ListHref string
	Form             ReplaceForm
	Projects         []ReplaceOrgProject
	Previewed        bool
	Key, Motive      string
	Alert            string
}

// Ready cuenta los proyectos en los que hay algo que proponer.
func (vm ReplaceOrgVM) Ready() int {
	n := 0
	for _, p := range vm.Projects {
		if p.Ready() {
			n++
		}
	}
	return n
}

// ReplaceBatchRow es un lote en la lista.
type ReplaceBatchRow struct {
	Title, Href, Summary string
	Created              time.Time
}

// ReplaceBatchesVM es la lista de lotes o, con Items, un lote.
type ReplaceBatchesVM struct {
	vbase.Page
	NewHref, ListHref, Title string
	Batches                  []ReplaceBatchRow
	Items                    []ReplaceBatchItem
}

// ReplaceBatchItem es un proyecto de un lote.
type ReplaceBatchItem struct {
	Project, Href, State, Detail, ProposalHref string
	Proposal                                   int
}
