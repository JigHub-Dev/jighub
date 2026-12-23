package web

// El número que se propone al crear una versión (internal/releases/siguiente.go): llega escrito en el campo y se puede cambiar.

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/releases"
)

// relSuggest pone en la etiqueta el número que toca hasta tx, si está vacía o trae el que propuso jighub. Si no hay ninguno que
// proponer, lo que había se queda y vm.Next dice por qué.
func (s *Server) relSuggest(r *http.Request, ref ProjectRef, vm *RelFormVM, tx uint64) {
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
		vm.Tag, vm.AutoTag, vm.AutoTagFor = next.Tag, next.Tag, relAutoKey(vm.Trunk, tx)
	}
}

// staleTag dice si la etiqueta es la que propuso jighub para otro @N o para otro tronco.
func (vm RelFormVM) staleTag(tx uint64) bool {
	return vm.AutoTag != "" && vm.Tag == vm.AutoTag && vm.AutoTagFor != relAutoKey(vm.Trunk, tx)
}

// nextRef es el @N de un cambio de los que deciden el número, con su propuesta si la tiene.
func nextRef(c releases.NextChange) string {
	ref := releases.TxRef(c.Trunk, c.Tx)
	if c.Proposal > 0 {
		ref += " (propuesta #" + strconv.Itoa(c.Proposal) + ")"
	}
	return ref
}

// nextHref lleva a ese cambio; vacío si solo existe en el tronco de una versión.
func nextHref(base string, c releases.NextChange) string {
	switch {
	case c.Proposal > 0:
		return base + "/propuestas/" + strconv.Itoa(c.Proposal)
	case c.Trunk != "":
		return ""
	}
	return base + "/cambio/" + strconv.FormatUint(c.Tx, 10)
}

func nextLabels(c releases.NextChange) string {
	if len(c.Labels) == 0 {
		return ""
	}
	return " (" + strings.Join(c.Labels, ", ") + ")"
}
