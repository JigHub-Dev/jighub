package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// issueBulkMove mueve los marcados a otro proyecto de la organización. En el de origen project.land lo comprobó s.writer; el
// destino, aquí, como en la transferencia de uno (issues_entre_proyectos.go). Los que no se puedan mover vuelven marcados.
func (s *Server) issueBulkMove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, nums []int, back string) {
	ctx := r.Context()
	refuse := func(code string) {
		s.setFlash(w, code)
		http.Redirect(w, r, bulkBack(back, bulkReport{Marked: nums}), http.StatusSeeOther)
	}
	if len(nums) > bulkMaxMove {
		refuse("lote-mover-muchos")
		return
	}
	dest, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: ref.Org.ID, Slug: r.FormValue("valor-proyecto")})
	if err != nil || !s.canView(ctx, dest, &u) || dest.ID == ref.Project.ID {
		refuse("lote-mover-destino") // un proyecto que no se puede leer es como uno que no existe
		return
	}
	destRef := vbase.ProjectRef{Org: ref.Org, Project: dest}
	if !s.can(ctx, &u, authz.ProjectLand, destRef) {
		refuse("issue-transfer-permiso")
		return
	}
	res := s.issues.TransferMany(ctx, convProject(ref), nums, convProject(destRef), convActor(u))
	for _, n := range res.Done {
		s.auditIssueTransfer(ctx, r, ref, destRef, n, res.Moved[n], authz.ActorOf(u))
	}
	var left []int
	for n := range res.Failed {
		left = append(left, n)
	}
	sort.Ints(left)
	switch {
	case len(left) == 0 && len(res.Done) > 0:
		s.setFlash(w, "lote-movidos")
	case len(res.Done) == 0:
		s.setFlash(w, "lote-mover-nada")
	default:
		s.setFlash(w, "lote-mover-parte")
	}
	http.Redirect(w, r, bulkBack(back, bulkReport{Marked: left}), http.StatusSeeOther)
}

// bulkMaxMove es cuántos se mueven de una vez: cada uno es una transferencia entera.
const bulkMaxMove = 100

// Resultado del lote «Padre…» y «Bloqueado por…» de la lista de issues (docs/ISSUES.md, «Lote de relaciones»).
//
// Cada issue marcado pasa por las reglas de siempre (sin ciclos, 8 niveles, mismo proyecto, project.land). El resultado no se guarda
// en ninguna parte: viaja en la dirección de vuelta a la lista, solo con números y códigos de motivo de la tabla de abajo (nunca texto
// libre), y la lista lo pinta. Los rechazados vuelven marcados para corregir el destino y repetir sin volver a seleccionar.

func init() {
	avisoDeIssues("lote-movidos", "ok", textos.IssuesNAvisoLoteMovidos)
	avisoDeIssues("lote-mover-parte", "aviso", textos.IssuesNAvisoLoteMoverParte)
	avisoDeIssues("lote-mover-nada", "aviso", textos.IssuesNAvisoLoteMoverNada)
	avisoDeIssues("lote-mover-destino", "aviso", textos.IssuesNAvisoLoteMoverDestino)
	avisoDeIssues("lote-mover-muchos", "aviso", textos.IssuesNAvisoLoteMoverMuchos)
	avisoDeIssues("lote-rel-parcial", "aviso", textos.IssuesNAvisoLoteRelParcial)
	avisoDeIssues("lote-rel-nada", "aviso", textos.IssuesNAvisoLoteRelNada)
	avisoDeIssues("lote-rel-igual", "aviso", textos.IssuesNAvisoLoteRelIgual)
	avisoDeIssues("lote-cola-puesto", "ok", textos.IssuesNAvisoLoteColaPuesto)
	avisoDeIssues("lote-cola-agotado", "aviso", textos.IssuesNAvisoLoteColaAgotado)
	avisoDeIssues("lote-cola-sacado", "ok", textos.IssuesNAvisoLoteColaSacado)
	avisoDeIssues("lote-cola-parte", "aviso", textos.IssuesNAvisoLoteColaParte)
	avisoDeIssues("lote-cola-igual", "aviso", textos.IssuesNAvisoLoteColaIgual)
	avisoDeIssues("lote-cola-cambio", "aviso", textos.IssuesNAvisoLoteColaCambio)
}

// bulkReasons son los motivos de rechazo, por código.
var bulkReasons = map[string]idioma.Texto{
	"mismo":       textos.IssuesNMotivoMismo,
	"ciclo-padre": textos.IssuesNMotivoCicloPadre,
	"profundo":    textos.IssuesNMotivoProfundo,
	"ciclo-dep":   textos.IssuesNMotivoCicloDep,
	"destino":     textos.IssuesNMotivoDestino,
	"no-existe":   textos.IssuesNMotivoNoExiste,
	"numero":      textos.IssuesNMotivoNumero,
	"otro":        textos.IssuesNMotivoOtro,
}

// bulkQueueFlash es el aviso de poner en la cola de agentes o sacar de ella varios a la vez.
func bulkQueueFlash(do string, res issues.BulkResult) string {
	for _, err := range res.Errs {
		switch {
		case errors.Is(err, issues.ErrQueuePerson):
			return "nopuedes"
		case errors.Is(err, issues.ErrQueueFull):
			return "cola-llena"
		}
	}
	for _, err := range res.Errs {
		if errors.Is(err, issues.ErrQueueChanged) {
			return "lote-cola-cambio"
		}
		if errors.Is(err, issues.ErrQueueExhausted) {
			return "lote-cola-agotado"
		}
	}
	switch {
	case len(res.Failed) == 0 && len(res.Done) == 0:
		return "lote-cola-igual"
	case len(res.Failed) > 0 || len(res.Skipped) > 0:
		return "lote-cola-parte"
	case do == "dequeue":
		return "lote-cola-sacado"
	}
	return "lote-cola-puesto"
}

func bulkReasonCode(err error) string {
	switch {
	case errors.Is(err, issues.ErrSelfRelation):
		return "mismo"
	case errors.Is(err, issues.ErrParentCycle):
		return "ciclo-padre"
	case errors.Is(err, issues.ErrDepth):
		return "profundo"
	case errors.Is(err, issues.ErrBlockCycle):
		return "ciclo-dep"
	case errors.Is(err, issues.ErrRelation):
		return "destino"
	case errors.Is(err, issues.ErrNotFound):
		return "no-existe"
	case errors.Is(err, issues.ErrBulkNumber):
		return "numero"
	}
	return "otro"
}

// bulkReport es el resultado tal como viaja de vuelta a la lista.
type bulkReport struct {
	Action   string // padre | bloqueado-por
	Target   int
	Applied  []int
	Same     []int          // ya estaban así
	Rejected map[int]string // número -> código de motivo
	Marked   []int          // los que vuelven marcados
}

func bulkReportOf(a issues.BulkAction, res issues.BulkResult) bulkReport {
	r := bulkReport{Action: "padre", Applied: res.Done, Same: res.Skipped, Rejected: map[int]string{}}
	if a.Do == "blocked_by" {
		r.Action = "bloqueado-por"
	}
	r.Target, _ = issueRef(a.Value)
	for n := range res.Failed {
		r.Rejected[n] = bulkReasonCode(res.Errs[n])
		r.Marked = append(r.Marked, n)
	}
	sort.Ints(r.Marked)
	return r
}

// flash es el código del aviso resumido de la cookie.
func (r bulkReport) flash() string {
	switch {
	case len(r.Rejected) == 0 && len(r.Applied) > 0:
		return "lote-ok"
	case len(r.Rejected) == 0:
		return "lote-rel-igual"
	case len(r.Applied) == 0:
		return "lote-rel-nada"
	}
	return "lote-rel-parcial"
}

func joinInts(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ",")
}

// bulkBack añade el resultado a la dirección de la lista a la que se vuelve.
func bulkBack(back string, r bulkReport) string {
	u, err := url.Parse(back)
	if err != nil {
		return back
	}
	q := u.Query()
	for _, k := range []string{"lote", "valor", "ok", "igual", "no", "marcados"} {
		q.Del(k)
	}
	if r.Action != "" {
		q.Set("lote", r.Action)
		q.Set("valor", strconv.Itoa(r.Target))
	}
	if len(r.Applied) > 0 {
		q.Set("ok", joinInts(r.Applied))
	}
	if len(r.Same) > 0 {
		q.Set("igual", joinInts(r.Same))
	}
	if len(r.Rejected) > 0 {
		var parts []string
		for _, n := range r.Marked {
			parts = append(parts, strconv.Itoa(n)+":"+r.Rejected[n])
		}
		q.Set("no", strings.Join(parts, ","))
	}
	if len(r.Marked) > 0 {
		q.Set("marcados", joinInts(r.Marked))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

const bulkMaxItems = 200 // lo que una persona puede marcar en una página es mucho menos; esto solo acota una dirección inventada

func parseNumList(v string) []int {
	var out []int
	for _, f := range strings.Split(v, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(f)); err == nil && n > 0 && len(out) < bulkMaxItems {
			out = append(out, n)
		}
	}
	return out
}

// parseBulkReport lee el resultado de la dirección. Todo se valida: los motivos salen de bulkReasons y lo demás son números, así que
// una dirección escrita a mano no puede poner texto en la página.
func parseBulkReport(ctx context.Context, q url.Values) (*vbase.BulkReportVM, map[int]bool) {
	marked := map[int]bool{}
	for _, n := range parseNumList(q.Get("marcados")) {
		marked[n] = true
	}
	var label string
	switch q.Get("lote") {
	case "padre":
		label = textos.IssuesNPadreLote.T(ctx)
	case "bloqueado-por":
		label = textos.IssuesNBloqueadoPorLote.T(ctx)
	default:
		return nil, marked
	}
	target, err := strconv.Atoi(q.Get("valor"))
	if err != nil || target <= 0 {
		return nil, marked
	}
	rep := &vbase.BulkReportVM{Action: label + " #" + strconv.Itoa(target), Applied: parseNumList(q.Get("ok")), Same: parseNumList(q.Get("igual"))}
	for _, f := range strings.Split(q.Get("no"), ",") {
		numText, code, found := strings.Cut(f, ":")
		n, err := strconv.Atoi(numText)
		if !found || err != nil || n <= 0 || len(rep.Rejected) >= bulkMaxItems {
			continue
		}
		why, known := bulkReasons[code]
		if !known {
			why = bulkReasons["otro"]
		}
		rep.Rejected = append(rep.Rejected, vbase.BulkRejection{Number: n, Why: why.T(ctx)})
	}
	if len(rep.Applied)+len(rep.Same)+len(rep.Rejected) == 0 {
		return nil, marked
	}
	return rep, marked
}
