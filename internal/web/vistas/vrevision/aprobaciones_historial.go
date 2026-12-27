package vrevision

import (
	"context"
	"jighub/internal/approvals"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strconv"
	"strings"
)

// histStates son los estados que ofrece el filtro, en el orden del selector. Valor de la URL -> texto.
var HistStates = []struct {
	Key   string
	Label idioma.Texto
}{
	{"pendiente", textos.RevisionAgentesAprobFiltroPendiente},
	{"aprobada", textos.RevisionAgentesAprobFiltroAprobada},
	{"rechazada", textos.RevisionAgentesAprobFiltroRechazada},
	{"bloqueada", textos.RevisionAgentesAprobFiltroBloqueada},
}

// AprobHistQuery son los filtros del historial, tal como vienen en la URL.
type AprobHistQuery struct {
	Estado  string // pendiente | aprobada | rechazada | bloqueada
	Zona    string
	Agente  string
	Decidio string
	Q       string // texto: motivo del land, tarea, motivo de la decisión o número (A3)
	Antes   int    // cursor: solo las de número menor (0 = desde la más nueva)
	Tronco  string // de qué tronco (vacío: principal); en la URL es «destino». Cada uno numera las suyas
}

// Active dice si hay algún filtro puesto (el cursor no cuenta: es la página, no un filtro).
func (q AprobHistQuery) Active() bool {
	return q.Estado != "" || q.Zona != "" || q.Agente != "" || q.Decidio != "" || q.Q != ""
}

// Values arma la URL del historial con estos filtros y, si hay, el cursor.
func (q AprobHistQuery) Values(antes int) url.Values {
	v := url.Values{}
	for k, x := range map[string]string{"estado": q.Estado, "zona": q.Zona, "agente": q.Agente, "decidio": q.Decidio, "q": q.Q, "destino": q.Tronco} {
		if x != "" {
			v.Set(k, x)
		}
	}
	if antes > 0 {
		v.Set("antes", "A"+strconv.Itoa(antes))
	}
	return v
}

// AprobHistRow es una fila del historial: la aprobación con lo que cuenta sobre su decisión.
type AprobHistRow struct {
	ApprovalRow
	WaitTxt string // tiempo desde que se pidió hasta que se decidió; vacío si sigue pendiente
	Entered string // «@41» si el cambio entró
	Report  string // por qué no pudo entrar una aprobada y bloqueada
}

// AprobHistPage es una página del historial ya filtrada.
type AprobHistPage struct {
	Rows        []AprobHistRow
	Matching    int    // cuántas cumplen los filtros (sin contar el cursor)
	Total       int    // cuántas hay
	Next        string // cursor de la página siguiente («A31»); vacío si no hay más
	Zonas       []string
	Agentes     []string
	Decididores []string
}

// AprobHistoryVM es el dato de la pantalla del historial de aprobaciones.
type AprobHistoryVM struct {
	vbase.Page
	Q         AprobHistQuery
	Hist      AprobHistPage
	Outsider  bool
	Trunks    []string // los troncos que no son principal, abiertos y cerrados
	Base      string   // /{org}/{proj}/aprobaciones/historial
	NextHref  string
	FirstHref string // vuelve a la primera página con los mismos filtros; vacío si ya está en ella
}

// ClearHref es el historial sin filtros, del mismo tronco.
func (vm AprobHistoryVM) ClearHref() string {
	if vm.Q.Tronco != "" {
		return vm.Base + "?destino=" + url.QueryEscape(vm.Q.Tronco)
	}
	return vm.Base
}

// EnteredHref es el enlace al cambio con el que entró una aprobada.
func (vm AprobHistoryVM) EnteredHref(a AprobHistRow) string {
	if vm.Q.Tronco != "" && a.Tx != nil {
		return ui.TrunkChangeHref(vm.Proj.Base(), vm.Q.Tronco, *a.Tx)
	}
	return vm.Proj.Base() + "/cambio/" + strings.TrimPrefix(a.Entered, "@")
}

// histOptions son las opciones de un selector del historial: «todas» y los valores que hay. Un valor puesto a mano en la URL que
// no esté entre ellos se conserva, para que el filtro no cambie sin que se vea.
func HistOptions(all, selected string, values []string) []vbase.AuditOption {
	out := []vbase.AuditOption{{Value: "", Label: all}}
	found := selected == ""
	for _, v := range values {
		out = append(out, vbase.AuditOption{Value: v, Label: v})
		found = found || v == selected
	}
	if !found {
		out = append(out, vbase.AuditOption{Value: selected, Label: selected})
	}
	return out
}

func histStateOptions(ctx context.Context) []vbase.AuditOption {
	out := []vbase.AuditOption{{Value: "", Label: textos.RevisionAgentesAprobTodosEstados.T(ctx)}}
	for _, x := range HistStates {
		out = append(out, vbase.AuditOption{Value: x.Key, Label: x.Label.T(ctx)})
	}
	return out
}

// histPill es el estado de una aprobación con su icono: nunca solo color.
func histPill(ctx context.Context, a jigd.Approval) (kind, icon, text string) {
	switch a.State {
	case "pending":
		return "aviso", "clock", textos.RevisionAgentesAprobPillPendiente.T(ctx)
	case "approved":
		return "ok", "check", textos.RevisionAgentesAprobEstadoEntrando.T(ctx)
	case "landed":
		return "ok", "check", textos.RevisionAgentesAprobEstadoEntro.T(ctx)
	case "rejected":
		if approvals.Withdrawn(a) { // retirar no es revisar
			return "neutro", "circle-x", textos.RevisionAgentesAprobEstadoRetirada.T(ctx)
		}
		return "peligro", "circle-x", textos.RevisionAgentesAprobEstadoRechazada.T(ctx)
	case "blocked":
		return "aviso", "triangle-alert", textos.RevisionAgentesAprobPillNoPudo.T(ctx)
	}
	return "neutro", "circle-help", a.State
}

// histSummary dice cuántas aprobaciones se ven de las que cumplen los filtros.
func histSummary(ctx context.Context, vm AprobHistoryVM) string {
	h := vm.Hist
	s := textos.RevisionAgentesAprobDeCuantas.T(ctx, len(h.Rows), textos.RevisionAgentesAprobCuantas.T(ctx, h.Matching))
	if vm.Q.Active() {
		s += textos.RevisionAgentesAprobSegunFiltros.T(ctx, h.Total)
	}
	return s + textos.RevisionAgentesAprobOrden.T(ctx)
}
