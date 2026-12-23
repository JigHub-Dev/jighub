package vcodigo

import (
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strings"
)

// TrunkLogVM es la página Tronco de un tronco distinto de principal: sus cambios, leídos de jig.
type TrunkLogVM struct {
	vbase.Page
	Rows   []vbase.TrunkRow
	NextTo uint64
	Note   string
	// Agent, Task y Path son los filtros puestos; Path es un archivo (jig no filtra la historia por carpeta).
	Agent, Task, Path string
}

// Filtered dice si hay algún filtro puesto.
func (vm TrunkLogVM) Filtered() bool { return vm.Agent != "" || vm.Task != "" || vm.Path != "" }

// moreHref sigue por los cambios anteriores sin perder los filtros.
func (vm TrunkLogVM) moreHref() string {
	h := vm.Proj.TroncoHref(vm.NextTo)
	for _, f := range []struct{ k, v string }{{"agente", vm.Agent}, {"tarea", vm.Task}, {"ruta", vm.Path}} {
		if f.v != "" {
			h += "&" + f.k + "=" + url.QueryEscape(f.v)
		}
	}
	return h
}

// logRows son las filas de la lista con el enlace de cada cambio apuntando a lo que cambió (`tronco@N-1..N`).
func (vm TrunkLogVM) logRows() []ui.TrunkRowProps {
	rows := vbase.TrunkRows(vm.Proj.Base(), vm.Rows, vbase.TrunkExtra{Refs: vm.MotiveRefs})
	for i := range rows {
		rows[i].Href = vm.Proj.TxHref(uint64(rows[i].Tx))
	}
	return rows
}

// compareRows son las filas de «Cambios incluidos» de una comparación, con el enlace de cada cambio propio del tronco.
func compareRows(vm CompareVM) []ui.TrunkRowProps {
	rows := vbase.TrunkRows(vm.Base, vm.Changes, vbase.TrunkExtra{Refs: vm.MotiveRefs})
	if vm.Proj.Trunk != "" {
		for i := range rows {
			rows[i].Href = vm.Proj.TxHref(uint64(rows[i].Tx))
		}
	}
	return rows
}

func ParentDir(rel string) string {
	i := strings.LastIndex(rel, "/")
	if i < 0 {
		return ""
	}
	return rel[:i]
}
