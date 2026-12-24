package vrevision

import (
	"jighub/internal/proposals"
	"jighub/internal/web/vistas/vbase"
	"slices"
)

// RevertirFile es lo que le pasa a un archivo al revertir.
type RevertirFile struct {
	Path, What     string
	Lines          []vbase.DiffLine // del archivo como lo dejó @N a como vuelve a quedar
	Added, Removed int
	Hidden         int
	Note           string
}

// RevertirVM es la página que enseña una reversión y la confirma.
type RevertirVM struct {
	vbase.Page
	Tx                 uint64
	Motive             string // el de @N
	Project            string // «/organización/proyecto»
	Action, CancelHref string
	Reason, Alert      string
	Key                string // identifica este envío: repetido, jig contesta lo de la primera vez
	Nothing            string // por qué no hay nada que revertir
	Clashes            []proposals.Clash
	Later              []uint64 // los @N posteriores que chocan, del más nuevo al más viejo
	Zones              []string
	Files              []RevertirFile
	// Blocked dice por qué aquí no se revierte solo (revisión exigida); vacío si se puede.
	Blocked string
	// Deletes son los archivos que la reversión quita: se enseñan antes de confirmar.
	Deletes []string
}

// MaxDeletesListed es cuántos de los archivos que se borran se escriben antes de confirmar.
const MaxDeletesListed = 20

// shownDeletes parte la lista en lo que se escribe y cuántos quedan sin escribir.
func shownDeletes(paths []string) ([]string, int) {
	n := min(len(paths), MaxDeletesListed)
	return paths[:n], len(paths) - n
}

// OpenFiles dice si los diffs salen desplegados: con pocos archivos.
func (vm RevertirVM) OpenFiles() bool { return len(vm.Files) <= 5 }

// RevertirPendingVM es la página de una reversión que una zona protegida retuvo.
type RevertirPendingVM struct {
	vbase.Page
	Tx            uint64
	Approval      string
	ApprovalsHref string
	CanApprove    bool
	BackHref      string
}

// showClashes pone en la página los choques y qué cambios posteriores habría que revertir antes.
func (vm *RevertirVM) ShowClashes(clashes []proposals.Clash) {
	vm.Clashes = clashes
	for _, c := range clashes {
		for _, tx := range c.Txs {
			if !slices.Contains(vm.Later, tx) {
				vm.Later = append(vm.Later, tx)
			}
		}
	}
	slices.Sort(vm.Later)
	slices.Reverse(vm.Later)
}
