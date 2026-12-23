package vbase

import (
	"github.com/google/uuid"
	"jighub/internal/issues"
	"jighub/internal/web/ui"
)

// GlobalTabVM es una pestaña ya resuelta.
type GlobalTabVM struct {
	Key, Label, Href, Count string
}

// IssueGlobalVM es el dato de `/issues`. Reutiliza IssueListVM para el orden, los estados y la paginación.
type IssueGlobalVM struct {
	IssueListVM
	Tabs      []GlobalTabVM
	Active    string
	Projects  map[uuid.UUID]ProjectRef
	NeedLogin bool          // la búsqueda usa `yo` y quien mira no ha entrado
	NoProject bool          // no puede leer ningún proyecto
	Views     []issues.View // sus búsquedas guardadas (vistas_globales.go)
	More      bool          // hay otra tanda detrás de esta
	CountsURL string        // de dónde pide la página los recuentos; vacía si ya vienen puestos
}

// rowCtx arma la fila de un issue de /issues: su proyecto escrito como org/proyecto y su ruta de issues.
func (vm IssueGlobalVM) RowCtx(i issues.Issue) IssueRowCtx {
	ref, ok := vm.Projects[i.ProjectID]
	if !ok {
		return IssueRowCtx{Base: "/issues"}
	}
	return IssueRowCtx{Base: ref.Base() + "/issues", Project: ui.FullName(ref.Org.Slug, ref.Project.Slug), Working: vm.Working[issues.WorkingKey(i)], Refs: vm.Refs[i.ID]}
}

func (vm IssueGlobalVM) TabItems() []ui.TabItem {
	out := make([]ui.TabItem, 0, len(vm.Tabs))
	for _, t := range vm.Tabs {
		out = append(out, ui.TabItem{Key: t.Key, Label: t.Label, Href: t.Href, Count: t.Count})
	}
	return out
}
