package api

// GET …/analysis/findings/{id}: en qué quedó un resultado (sigue, descartado o ya no sale en lo último que envió su
// herramienta) y su issue: los que ya lo nombran y, si no hay ninguno, el texto para abrirlo. El issue lleva una marca que sale
// de la huella del resultado, así que se reconoce aunque cambien el @N, el id o la línea.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/analysis"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Estados de un resultado mirado contra lo vigente.
const (
	findingStillOpen = "open"
	findingDismissed = "dismissed"
	findingFixed     = "fixed"
)

// maxSameRule es cuántos resultados de un archivo se miran para encontrar el mismo en lo vigente.
const maxSameRule = 5000

type findingIssueRefJSON struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"` // open | closed
	URL    string `json:"url"`
}

type findingIssueJSON struct {
	Marker   string                `json:"marker"` // va en el texto del issue: buscándola se encuentra
	Existing []findingIssueRefJSON `json:"existing"`
	// Title y Body son el borrador; vacíos si ya hay un issue o no se ofrece, y entonces Refused dice por qué.
	Title   string `json:"title,omitempty"`
	Body    string `json:"body,omitempty"`
	Refused string `json:"refused,omitempty"`
}

type findingStatusJSON struct {
	ID       string `json:"id"`
	Status   string `json:"status"` // open | dismissed | fixed
	Tool     string `json:"tool"`
	Category string `json:"category"`
	RuleID   string `json:"rule_id"`
	Path     string `json:"path"`
	// CheckedTx es el @N del informe vigente de su herramienta y categoría, con el que se compara.
	CheckedTx uint64               `json:"checked_tx"`
	Current   *analysisFindingJSON `json:"current"` // como está en ese informe; null si ya no sale
	Issue     findingIssueJSON     `json:"issue"`
}

func findingMarker(tool, category, fingerprint string) string {
	sum := sha256.Sum256([]byte(tool + "\x00" + category + "\x00" + fingerprint))
	return "hallazgo-" + hex.EncodeToString(sum[:6])
}

func (a *API) analysisFinding(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	// El mismo permiso y las mismas respuestas que el resto del análisis.
	if _, _, good = a.analysisProject(w, r, c, authz.ProjectLand); !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failAnalysis(w, analysis.ErrNotFound)
		return
	}
	ctx := r.Context()
	old, err := a.d.Q.GetAnalysisFinding(ctx, store.GetAnalysisFindingParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusNotFound, "not_found",
			"Ese id no está guardado: se volvió a enviar el informe de su @N o se limpió. Pide la lista y búscalo por regla y archivo.")
		return
	}
	if err != nil {
		failAnalysis(w, err)
		return
	}
	now, checked, err := a.sameFinding(ctx, p, id, old)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	out := findingStatusJSON{ID: id.String(), Status: findingFixed, Tool: old.Tool, Category: old.Category, RuleID: old.RuleID,
		Path: old.Path, CheckedTx: checked,
		Issue: findingIssueJSON{Marker: findingMarker(old.Tool, old.Category, old.Fingerprint), Existing: []findingIssueRefJSON{}}}
	if now != nil {
		v := analysisFindingView(*now)
		out.Current, out.Status = &v, findingStillOpen
		if now.DismissedAt != nil {
			out.Status = findingDismissed
		}
	}
	if !a.findingIssue(w, ctx, org, p, cp, now, &out.Issue) {
		return
	}
	ok(w, out)
}

// sameFinding busca en el informe vigente de su herramienta y categoría el resultado con la huella de old; nil si ya no sale.
func (a *API) sameFinding(ctx context.Context, p store.Project, id uuid.UUID, old store.GetAnalysisFindingRow) (*analysis.Finding, uint64, error) {
	reports, err := a.t.Analysis.Reports(ctx, p.ID)
	if err != nil {
		return nil, 0, err
	}
	var checked uint64
	ids := analysis.IDs(reports, analysis.KindSARIF, func(x analysis.Report) bool {
		if !x.Current || x.Tool != old.Tool || x.Category != old.Category {
			return false
		}
		checked = x.Tx
		return true
	})
	found, err := a.t.Analysis.Findings(ctx, p.ID, analysis.Filter{Reports: ids, State: "all", Paths: []string{old.Path}, Limit: maxSameRule})
	if err != nil {
		return nil, 0, err
	}
	// El propio id primero: si sigue en lo vigente no hay que comparar huellas.
	if i := slices.IndexFunc(found, func(f analysis.Finding) bool { return f.ID == id }); i >= 0 {
		return &found[i], checked, nil
	}
	var sameRule []uuid.UUID
	for i := range found {
		if found[i].RuleID == old.RuleID {
			sameRule = append(sameRule, found[i].ID)
		}
	}
	if len(sameRule) == 0 {
		return nil, checked, nil
	}
	match, err := a.d.Q.ListAnalysisFindingsWithFingerprint(ctx, store.ListAnalysisFindingsWithFingerprintParams{ProjectID: p.ID, Fingerprint: old.Fingerprint, Ids: sameRule})
	if err != nil {
		return nil, 0, err
	}
	if i := slices.IndexFunc(found, func(f analysis.Finding) bool { return f.RuleID == old.RuleID && slices.Contains(match, f.ID) }); i >= 0 {
		return &found[i], checked, nil
	}
	return nil, checked, nil
}

// findingIssue llena los issues que ya llevan la marca y, si no hay, el borrador o por qué no se ofrece. Con false ya contestó.
func (a *API) findingIssue(w http.ResponseWriter, ctx context.Context, org store.Organization, p store.Project, cp conv.Project,
	now *analysis.Finding, out *findingIssueJSON) bool {
	if a.iss.Issues == nil || p.IssuesOff {
		out.Refused = "Este proyecto no tiene los issues encendidos."
		return true
	}
	found, _, err := a.iss.Issues.ProjectPage(ctx, cp, issues.ParseQuery(out.Marker), 0, 5)
	if err != nil {
		a.failIssue(w, err)
		return false
	}
	base := a.base(org, p)
	for _, i := range found {
		out.Existing = append(out.Existing, findingIssueRefJSON{Number: i.Number, Title: i.Title, State: i.State, URL: base + "/issues/" + strconv.Itoa(i.Number)})
	}
	switch {
	case len(out.Existing) > 0:
	case now == nil:
		out.Refused = "Ya no sale en lo último que envió su herramienta: no hay nada que abrir."
	case now.DismissedAt != nil:
		out.Refused = "Está descartado. Reabrirlo lo decide una persona que mantenga el proyecto."
	case now.Security:
		out.Refused = "Es de seguridad: un issue lo lee cualquiera que lea el proyecto y los resultados solo quien puede entrar cambios. Arréglalo sin abrir issue o pregunta a una persona."
	default:
		out.Title, out.Body = findingDraft(base, *now, out.Marker)
	}
	return true
}

// findingDraft es el issue de un resultado, como el que ofrece la web. El mensaje viene del informe: va entre vallas, donde no
// menciona, no enlaza y no cita.
func findingDraft(base string, f analysis.Finding, marker string) (title, body string) {
	rule, where := f.RuleID, "sin archivo"
	if rule == "" {
		rule = f.Tool
	}
	tx := "@" + strconv.FormatUint(f.Tx, 10)
	if f.Path != "" {
		where = f.Path
		if f.Line > 0 {
			where += ":" + strconv.Itoa(f.Line)
		}
	}
	t := []rune(rule + " en " + where)
	if len(t) > 120 {
		t = append(t[:119], '…')
	}
	message := []rune(f.Message)
	if len(message) > 1500 {
		message = append(message[:1499], '…')
	}
	fence := "```"
	for strings.Contains(string(message), fence) {
		fence += "`"
	}
	body = "Resultado de un análisis en " + tx + ".\n\n" + fence + "text\n" + string(message) + "\n" + fence + "\n"
	if f.Path != "" {
		segs := strings.Split(f.Path, "/")
		for i, s := range segs {
			segs[i] = url.PathEscape(s)
		}
		body += "\n<" + base + "/archivo/" + tx + "/" + strings.Join(segs, "/")
		if f.Line > 0 {
			body += "#L" + strconv.Itoa(f.Line)
		}
		body += ">\n"
	}
	return string(t), body + "\n" + marker + "\n"
}

func init() {
	docs["GET "+projectGroup+"/analysis/findings/{id}"] = opDoc{Tag: tAnalysis, Summary: "En qué quedó un resultado", Perm: authz.ProjectLand,
		Resp: findingStatusJSON{},
		Desc: "`status`: `open`, `dismissed` o `fixed` (ya no sale en el informe vigente de su herramienta y categoría; también si el archivo se renombró). `issue.existing` son los que ya llevan su marca; si no hay ninguno, `issue.title` y `issue.body` para abrirlo con `POST …/issues`, o `issue.refused` con el porqué (los de seguridad no van a un issue)."}
}
