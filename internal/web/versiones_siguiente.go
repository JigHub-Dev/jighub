package web

// El número que se propone al crear una versión (internal/releases/siguiente.go): llega escrito en el campo y se puede cambiar.

import (
	"net/http"

	"jighub/internal/releases"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// relSuggest pone en la etiqueta el número que toca hasta tx, si está vacía o trae el que propuso jighub. Si no hay ninguno que
// proponer, lo que había se queda y vm.Next dice por qué.
func (s *Server) relSuggest(r *http.Request, ref vbase.ProjectRef, vm *vcodigo.RelFormVM, tx uint64) {
	if vm.Tag != "" && vm.Tag != vm.AutoTag {
		return
	}
	next, err := s.rels.SuggestVersion(r.Context(), ref.Project, releases.NotesRequest{Tx: tx, Trunk: vm.Trunk, Tip: vm.Tip})
	if err != nil {
		if !releases.IsUserError(err) {
			s.logErr(r, err)
		}
		return
	}
	vm.Next = next
	if next.Tag != "" {
		vm.Tag, vm.AutoTag, vm.AutoTagFor = next.Tag, next.Tag, vcodigo.RelAutoKey(vm.Trunk, tx)
	}
}
