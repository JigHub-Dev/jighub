package vcuentas

import (
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/web/vistas/vbase"
	"slices"
)

// OldTitlesVM es la página de títulos anteriores de un issue o de una propuesta.
type OldTitlesVM struct {
	vbase.Page
	Ref     vbase.ProjectRef
	Kind    string // «issue» o «proposal» (conv.TitleTarget)
	Number  int
	Current string
	Titles  []issues.OldTitle
	Arrived bool                          // llegó de otro proyecto: los títulos que solo tuvo allí están en el issue de origen
	Kept    map[string]bool               // los que quien mira no puede eliminar por ahora (issues.KeptTitles)
	Second  bool                          // el texto es de otra persona: eliminar pide una segunda
	Pending map[string]vbase.PendingPurge // por objetivo (conv.TitleTarget)
	Ask     string                        // a dónde preguntar por ellos (askAbout)

	// Href es la página del issue o de la propuesta, y BackLabel el botón que vuelve a ella.
	Href, BackLabel string
	InJig           proposals.InJig // de una propuesta: lo que jig guarda y eliminar aquí no quita
}

// TrashRow es un comentario borrado sin eliminar, para la lista (sin su texto).
type TrashRow struct {
	conv.TrashItem
	Where, Href string
	// Own: es de quien mira, o escribió en él, y está guardado: no puede eliminarlo. No se dice por qué.
	Own bool
	// Second: es de otra persona; eliminarlo pide una segunda. Pending: ya está pedido.
	Second  bool
	Pending *vbase.PendingPurge
}

// TrashVM es «Ajustes → Borrado».
type TrashVM struct {
	vbase.ProjectSettingsVM
	Enabled bool
	Rows    []TrashRow
	Bytes   int64
	Full    bool   // hay más de las que se listan
	Ask     string // a dónde preguntar por lo que no se puede eliminar (askAbout)
}

// byHand dice si la fila se puede eliminar aquí: con la eliminación apagada, solo las páginas de la wiki.
func (vm TrashVM) byHand(r TrashRow) bool { return vm.Enabled || r.SubjectKind == conv.WikiKind }

// canEmpty dice si vaciar la lista eliminaría algo: si no, no se ofrece.
func (vm TrashVM) canEmpty() bool {
	return vm.Enabled && slices.ContainsFunc(vm.Rows, func(r TrashRow) bool { return !r.Reported && !r.Own })
}
