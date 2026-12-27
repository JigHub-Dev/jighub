package web

import (
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// histPageSize es cuántas aprobaciones lleva cada página del historial.
const histPageSize = 25

// histFetch es lo más que se pide a jig de una vez. `approvals` de jig no tiene cursor ni filtra por zona, persona que decidió
// ni texto: se trae la lista (jig la ordena por número, la más nueva primero, y sin `limit` solo da 20 decididas) y el servidor
// de jighub filtra y pagina. `ack` no se manda nunca: marcaría como leídos los avisos de los agentes.
const histFetch = 5000

func histQueryOf(r *http.Request) vrevision.AprobHistQuery {
	g := func(k string) string { return strings.TrimSpace(r.URL.Query().Get(k)) }
	q := vrevision.AprobHistQuery{Estado: g("estado"), Zona: g("zona"), Agente: g("agente"), Decidio: g("decidio"), Q: g("q"), Tronco: g("destino")}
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
	for _, x := range vrevision.HistStates {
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
	return vbase.FirstNonEmpty(a.Decision.Human, a.Decision.By)
}

// histMatch dice si la aprobación cumple todos los filtros (menos el cursor).
func histMatch(a jigd.Approval, q vrevision.AprobHistQuery) bool {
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
		hay := a.ID + "\n" + tapado.Texto(a.Motive) + "\n" + tapado.Texto(a.Task) // se busca en lo que se enseña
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
func histPage(list []jigd.Approval, q vrevision.AprobHistQuery, size int) vrevision.AprobHistPage {
	sorted := append([]jigd.Approval(nil), list...)
	sort.SliceStable(sorted, func(i, j int) bool { return approvalNumber(sorted[i].ID) > approvalNumber(sorted[j].ID) })
	out := vrevision.AprobHistPage{Total: len(sorted)}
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

func histRowOf(a jigd.Approval) vrevision.AprobHistRow {
	row := vrevision.AprobHistRow{ApprovalRow: approvalRowOf(a)}
	if a.Pending() {
		return row
	}
	row.FillDecision()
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

func (s *Server) approvalsHistory(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	base := ref.Base() + "/aprobaciones"
	pg, err := s.projectPage(ctx, ref, u, "aprobaciones", textos.RevisionAgentesAprobHistorialTitulo.T(ctx), vbase.Crumb{Label: textos.BarraAprobaciones.T(ctx), Href: base}, vbase.Crumb{Label: textos.RevisionAgentesAprobHistorial.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.touch(ref)
	q := histQueryOf(r)
	vm := vrevision.AprobHistoryVM{Page: pg, Q: q, Outsider: !s.isMember(ctx, ref.Project, u), Base: base + "/historial"}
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
		list, err := memo(s.cache, "approvals:"+s.llave(ctx, p)+":historial:"+q.Tronco, 3*time.Second, func() ([]jigd.Approval, error) {
			return s.jd.ApprovalsAll(jigd.WithTrunk(ctx, q.Tronco), p.JigdProject, histFetch)
		})
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		vm.Hist = histPage(list, q, histPageSize)
		s.titleMotives(ctx, ref.Project.ID, motiveFields(vm.Hist.Rows, func(r *vrevision.AprobHistRow) *string { return &r.Motive })...)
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
	s.render(w, r, http.StatusOK, vrevision.ApprovalsHistoryPage(vm))
}
