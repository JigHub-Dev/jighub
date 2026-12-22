package web

import (
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"jighub/internal/approvals"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// histPageSize es cuántas aprobaciones lleva cada página del historial.
const histPageSize = 25

// histFetch es lo más que se pide a jig de una vez. `approvals` de jig no tiene cursor ni filtra por zona, persona que decidió
// ni texto: se trae la lista (jig la ordena por número, la más nueva primero, y sin `limit` solo da 20 decididas) y el servidor
// de jighub filtra y pagina. `ack` no se manda nunca: marcaría como leídos los avisos de los agentes.
const histFetch = 5000

// histStates son los estados que ofrece el filtro, en el orden del selector. Valor de la URL -> texto.
var histStates = []struct{ Key, Label string }{
	{"pendiente", "Pendiente"},
	{"aprobada", "Aprobada"},
	{"rechazada", "Rechazada"},
	{"bloqueada", "Bloqueada"},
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

func histQueryOf(r *http.Request) AprobHistQuery {
	g := func(k string) string { return strings.TrimSpace(r.URL.Query().Get(k)) }
	q := AprobHistQuery{Estado: g("estado"), Zona: g("zona"), Agente: g("agente"), Decidio: g("decidio"), Q: g("q"), Tronco: g("destino")}
	if q.Tronco == jigd.Principal {
		q.Tronco = ""
	}
	if !validHistState(q.Estado) {
		q.Estado = ""
	}
	q.Antes = approvalNumber(g("antes"))
	return q
}

func validHistState(s string) bool {
	for _, x := range histStates {
		if x.Key == s {
			return true
		}
	}
	return false
}

// approvalNumber saca el número de «A57» (o «57»); 0 si no lo es.
func approvalNumber(id string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(id)), "A"))
	if err != nil || n < 0 {
		return 0
	}
	return n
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

// histState lleva el estado de jig a las cuatro opciones del filtro.
func histState(s string) string {
	switch s {
	case "pending":
		return "pendiente"
	case "approved", "landed":
		return "aprobada"
	case "rejected":
		return "rechazada"
	case "blocked":
		return "bloqueada"
	}
	return s
}

func approvalDecidedBy(a jigd.Approval) string {
	if a.Decision == nil {
		return ""
	}
	return firstNonEmpty(a.Decision.Human, a.Decision.By)
}

// histMatch dice si la aprobación cumple todos los filtros (menos el cursor).
func histMatch(a jigd.Approval, q AprobHistQuery) bool {
	if q.Estado != "" && histState(a.State) != q.Estado {
		return false
	}
	if q.Zona != "" {
		found := false
		for _, z := range a.Zones() {
			found = found || z == q.Zona
		}
		if !found {
			return false
		}
	}
	if q.Agente != "" && !strings.EqualFold(a.Agent, q.Agente) {
		return false
	}
	if q.Decidio != "" {
		d := a.Decision
		if d == nil || (!strings.EqualFold(d.Human, q.Decidio) && !strings.EqualFold(d.By, q.Decidio)) {
			return false
		}
	}
	if q.Q != "" {
		needle := strings.ToLower(q.Q)
		hay := a.ID + "\n" + a.Motive + "\n" + a.Task
		if a.Decision != nil {
			hay += "\n" + a.Decision.Reason
		}
		if !strings.Contains(strings.ToLower(hay), needle) {
			return false
		}
	}
	return true
}

// histPage filtra y pagina la lista de jig. La lista se ordena aquí por número, de la más nueva a la más antigua, y el cursor
// es el número de la última fila mostrada: la página siguiente son las de número menor. Es estable aunque lleguen aprobaciones
// nuevas mientras se lee, cosa que un desplazamiento no sería.
func histPage(list []jigd.Approval, q AprobHistQuery, size int) AprobHistPage {
	sorted := append([]jigd.Approval(nil), list...)
	sort.SliceStable(sorted, func(i, j int) bool { return approvalNumber(sorted[i].ID) > approvalNumber(sorted[j].ID) })
	out := AprobHistPage{Total: len(sorted)}
	zonas, agentes, decididores := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var matches []jigd.Approval
	for _, a := range sorted {
		for _, z := range a.Zones() {
			zonas[z] = true
		}
		if a.Agent != "" {
			agentes[a.Agent] = true
		}
		if by := approvalDecidedBy(a); by != "" {
			decididores[by] = true
		}
		if histMatch(a, q) {
			out.Matching++
			if q.Antes == 0 || approvalNumber(a.ID) < q.Antes {
				matches = append(matches, a)
			}
		}
	}
	out.Zonas, out.Agentes, out.Decididores = sortedKeys(zonas), sortedKeys(agentes), sortedKeys(decididores)
	if len(matches) > size {
		out.Next = "A" + strconv.Itoa(approvalNumber(matches[size-1].ID))
		matches = matches[:size]
	}
	for _, a := range matches {
		out.Rows = append(out.Rows, histRowOf(a))
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func histRowOf(a jigd.Approval) AprobHistRow {
	row := AprobHistRow{ApprovalRow: approvalRowOf(a)}
	if a.Pending() {
		return row
	}
	row.fillDecision()
	if a.Tx != nil {
		row.Entered = "@" + strconv.FormatUint(*a.Tx, 10)
	}
	if a.State == "blocked" {
		row.Report = a.ReportMessage()
	}
	if !row.At.IsZero() && !row.DecidedAt.IsZero() && !row.DecidedAt.Before(row.At) {
		row.WaitTxt = waitTxt(row.DecidedAt.Sub(row.At))
	}
	return row
}

// waitTxt dice un tiempo de espera con dos unidades como mucho: «45 s», «12 min», «3 h 5 min», «2 d 4 h».
func waitTxt(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + " s"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min"
	case d < 24*time.Hour:
		h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
		if m == 0 {
			return strconv.Itoa(h) + " h"
		}
		return strconv.Itoa(h) + " h " + strconv.Itoa(m) + " min"
	}
	days, h := int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour)
	if h == 0 {
		return strconv.Itoa(days) + " d"
	}
	return strconv.Itoa(days) + " d " + strconv.Itoa(h) + " h"
}

// AprobHistoryVM es el dato de la pantalla del historial de aprobaciones.
type AprobHistoryVM struct {
	Page
	Q         AprobHistQuery
	Hist      AprobHistPage
	Outsider  bool
	Trunks    []string // los troncos que no son principal, abiertos y cerrados
	States    []struct{ Key, Label string }
	Base      string // /{org}/{proj}/aprobaciones/historial
	NextHref  string
	FirstHref string // vuelve a la primera página con los mismos filtros; vacío si ya está en ella
}

func (s *Server) approvalsHistory(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	base := ref.Base() + "/aprobaciones"
	pg, err := s.projectPage(ctx, ref, u, "aprobaciones", "Historial de aprobaciones", Crumb{Label: "Aprobaciones", Href: base}, Crumb{Label: "Historial"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.touch(ref)
	q := histQueryOf(r)
	vm := AprobHistoryVM{Page: pg, Q: q, Outsider: !s.isMember(ctx, ref.Project, u), States: histStates, Base: base + "/historial"}
	// Como la cola, el historial es de los miembros (COMUNIDAD §7).
	if u != nil {
		p := ref.Project
		if res, err := s.trunkList(ctx, p); err == nil {
			for _, t := range res.Trunks {
				if t.Name != jigd.Principal {
					vm.Trunks = append(vm.Trunks, t.Name)
				}
			}
		} else {
			s.logErr(r, err)
		}
		if q.Tronco != "" && !slices.Contains(vm.Trunks, q.Tronco) {
			vm.Trunks = append(vm.Trunks, q.Tronco) // puesto a mano en la URL: se ve cuál es, y jig dirá si no existe
		}
		list, err := memo(s.cache, "approvals:"+jigKey(p)+":historial:"+q.Tronco, 3*time.Second, func() ([]jigd.Approval, error) {
			return s.jd.ApprovalsAll(jigd.WithTrunk(ctx, q.Tronco), p.JigdProject, histFetch)
		})
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		vm.Hist = histPage(list, q, histPageSize)
		s.titleMotives(ctx, ref.Project.ID, motiveFields(vm.Hist.Rows, func(r *AprobHistRow) *string { return &r.Motive })...)
		if vm.Hist.Next != "" {
			vm.NextHref = vm.Base + "?" + q.Values(approvalNumber(vm.Hist.Next)).Encode()
		}
		if q.Antes > 0 {
			vm.FirstHref = vm.Base
			if enc := q.Values(0).Encode(); enc != "" {
				vm.FirstHref += "?" + enc
			}
		}
	}
	s.render(w, r, http.StatusOK, approvalsHistoryPage(vm))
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
func histOptions(all, selected string, values []string) []AuditOption {
	out := []AuditOption{{Value: "", Label: all}}
	found := selected == ""
	for _, v := range values {
		out = append(out, AuditOption{Value: v, Label: v})
		found = found || v == selected
	}
	if !found {
		out = append(out, AuditOption{Value: selected, Label: selected})
	}
	return out
}

func histStateOptions() []AuditOption {
	out := []AuditOption{{Value: "", Label: "Todos los estados"}}
	for _, x := range histStates {
		out = append(out, AuditOption{Value: x.Key, Label: x.Label})
	}
	return out
}

// histPill es el estado de una aprobación con su icono: nunca solo color.
func histPill(a jigd.Approval) (kind, icon, text string) {
	switch a.State {
	case "pending":
		return "aviso", "clock", "pendiente"
	case "approved":
		return "ok", "check", "aprobada, entrando"
	case "landed":
		return "ok", "check", "aprobada, entró"
	case "rejected":
		if approvals.Withdrawn(a) { // retirar no es revisar
			return "neutro", "circle-x", "retirada"
		}
		return "peligro", "circle-x", "rechazada"
	case "blocked":
		return "aviso", "triangle-alert", "aprobada, no pudo entrar"
	}
	return "neutro", "circle-help", a.State
}

// histSummary dice cuántas aprobaciones se ven de las que cumplen los filtros.
func histSummary(vm AprobHistoryVM) string {
	h := vm.Hist
	s := strconv.Itoa(len(h.Rows)) + " de " + plural(h.Matching, "aprobación", "aprobaciones")
	if vm.Q.Active() {
		s += " según los filtros (hay " + strconv.Itoa(h.Total) + " en total)"
	}
	return s + ", de la más nueva a la más antigua."
}
