package web

import (
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// issueBulkMove mueve los marcados a otro proyecto de la organización. En el de origen project.land lo comprobó s.writer; el
// destino, aquí, como en la transferencia de uno (issues_entre_proyectos.go). Los que no se puedan mover vuelven marcados.
func (s *Server) issueBulkMove(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, nums []int, back string) {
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
	destRef := ProjectRef{Org: ref.Org, Project: dest}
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

// bulkTargetLabel avisa en la propia opción de que lo que se mueva allí se verá en público.
func bulkTargetLabel(t TransferTarget) string {
	if t.Visibility == "public" {
		return t.Slug + " (público)"
	}
	return t.Slug
}

// Resultado del lote «Padre…» y «Bloqueado por…» de la lista de issues (docs/ISSUES.md, «Lote de relaciones»).
//
// Cada issue marcado pasa por las reglas de siempre (sin ciclos, 8 niveles, mismo proyecto, project.land). El resultado no se guarda
// en ninguna parte: viaja en la dirección de vuelta a la lista, solo con números y códigos de motivo de la tabla de abajo (nunca texto
// libre), y la lista lo pinta. Los rechazados vuelven marcados para corregir el destino y repetir sin volver a seleccionar.

func init() {
	for k, v := range map[string][2]string{
		"lote-movidos":       {"ok", "Movidos. En su dirección de antes se llega al issue nuevo."},
		"lote-mover-parte":   {"aviso", "Se movieron algunos. Los marcados no: abre uno y prueba «Transferir…» para ver el motivo."},
		"lote-mover-nada":    {"aviso", "No se movió ninguno. Abre uno y prueba «Transferir…» para ver el motivo."},
		"lote-mover-destino": {"aviso", "Elige otro proyecto de la organización donde gestiones issues."},
		"lote-mover-muchos":  {"aviso", "Se mueven hasta 100 de una vez."},
		"lote-rel-parcial":   {"aviso", "Se aplicó a algunos. Abajo ves qué pasó con cada issue; los rechazados siguen marcados."},
		"lote-rel-nada":      {"aviso", "No se aplicó a ninguno. Abajo ves el motivo de cada issue; siguen marcados."},
		"lote-rel-igual":     {"aviso", "Nada cambió: todos ya estaban así."},
		"lote-cola-puesto":   {"ok", "En la cola: tus agentes pueden tomarlos."},
		"lote-cola-agotado":  {"aviso", "Alguno agotó sus intentos: léelos y devuélvelo a la cola desde su ficha. El resto se hizo."},
		"lote-cola-sacado":   {"ok", "Fuera de la cola."},
		"lote-cola-parte":    {"aviso", "Se aplicó a los que podía; los demás están cerrados, ya estaban así o no se pudo."},
		"lote-cola-igual":    {"aviso", "Nada cambió: están cerrados o ya estaban así."},
		"lote-cola-cambio":   {"aviso", "Alguno cambió de título o descripción desde que se puso y no se ha renovado: léelo y vuelve a ponerlo desde su ficha."},
	} {
		flashTexts[k] = v
	}
}

// bulkReasons son los motivos de rechazo, por código.
var bulkReasons = map[string]string{
	"mismo":       "un issue no puede relacionarse consigo mismo",
	"ciclo-padre": "crearía un ciclo: el destino ya cuelga de este issue",
	"profundo":    "pasaría de los 8 niveles de sub-issues",
	"ciclo-dep":   "crearía un ciclo de dependencias: el destino ya depende de este issue",
	"destino":     "el destino no es un issue de este proyecto",
	"no-existe":   "este issue ya no existe",
	"numero":      "el destino no es un número de issue",
	"otro":        "no se pudo aplicar",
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

// BulkRejection es un issue que el lote no pudo tocar y por qué.
type BulkRejection struct {
	Number int
	Why    string
}

// BulkReportVM es el resultado del último lote de relaciones, listo para pintar.
type BulkReportVM struct {
	Action   string // «Padre #7» o «Bloqueado por #7»
	Applied  []int
	Same     []int
	Rejected []BulkRejection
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
func parseBulkReport(q url.Values) (*BulkReportVM, map[int]bool) {
	marked := map[int]bool{}
	for _, n := range parseNumList(q.Get("marcados")) {
		marked[n] = true
	}
	var label string
	switch q.Get("lote") {
	case "padre":
		label = "Padre"
	case "bloqueado-por":
		label = "Bloqueado por"
	default:
		return nil, marked
	}
	target, err := strconv.Atoi(q.Get("valor"))
	if err != nil || target <= 0 {
		return nil, marked
	}
	rep := &BulkReportVM{Action: label + " #" + strconv.Itoa(target), Applied: parseNumList(q.Get("ok")), Same: parseNumList(q.Get("igual"))}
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
		rep.Rejected = append(rep.Rejected, BulkRejection{Number: n, Why: why})
	}
	if len(rep.Applied)+len(rep.Same)+len(rep.Rejected) == 0 {
		return nil, marked
	}
	return rep, marked
}

// bulkSummary es el título del resultado: cuántos se aplicaron y cuántos se rechazaron.
func bulkSummary(r *BulkReportVM) string {
	parts := []string{}
	if n := len(r.Applied); n > 0 {
		parts = append(parts, plural(n, "issue aplicado", "issues aplicados"))
	}
	if n := len(r.Same); n > 0 {
		parts = append(parts, plural(n, "ya estaba así", "ya estaban así"))
	}
	if n := len(r.Rejected); n > 0 {
		parts = append(parts, plural(n, "rechazado", "rechazados"))
	}
	return r.Action + ": " + strings.Join(parts, ", ")
}

// issueNumbers escribe «#3, #4 y #9».
func issueNumbers(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = "#" + strconv.Itoa(n)
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " y " + parts[len(parts)-1]
}
