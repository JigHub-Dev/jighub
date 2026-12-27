package api

// El parte del enjambre: qué pasó mientras la persona no miraba (`GET …/swarm/report` de un proyecto y
// `GET /api/v1/user/swarm-report` de todos los suyos). Lo arma internal/parte, lo mismo que la web; `swarm_report` de /mcp y
// `jh enjambre parte` leen de aquí.

import (
	"context"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/parte"
	"jighub/internal/prevision"
)

const swarmReportRoute = "/api/v1/user/swarm-report"

func (a *API) registerSwarmReport() {
	const b = "/api/v1/projects/{org}/{project}/swarm/report"
	a.handle("GET "+swarmReportRoute, a.need(a.swarmReportAll))
	a.handle("POST "+swarmReportRoute+"/seen", a.need(a.swarmReportSeenAll))
	a.handle("GET "+swarmReportRoute+"/markdown", a.need(a.swarmReportAllMarkdown))
	a.handle("GET "+b, a.need(a.swarmReport))
	a.handle("GET "+b+"/markdown", a.need(a.swarmReportMarkdown))
	a.handle("POST "+b+"/seen", a.need(a.swarmReportSeen))
}

type swarmReportJSON struct {
	Since       time.Time           `json:"since"`
	Until       time.Time           `json:"until"`
	Basis       string              `json:"basis"`             // visto, desde, horas o dia
	Clamped     bool                `json:"clamped,omitempty"` // se pidió más de 30 días atrás
	NeedsPerson []reportItemJSON    `json:"needs_person"`
	Stuck       []reportItemJSON    `json:"stuck"`
	Projects    []reportProjectJSON `json:"projects"`
	Quiet       []string            `json:"quiet,omitempty"`   // proyectos sin nada que contar
	Omitted     int                 `json:"omitted,omitempty"` // proyectos que no se miraron
}

type reportItemJSON struct {
	Project string     `json:"project,omitempty"` // vacío: es de tu cuenta, no de un proyecto
	Kind    string     `json:"kind"`
	Label   string     `json:"label"`
	ID      string     `json:"id,omitempty"`
	Agent   string     `json:"agent,omitempty"`
	Title   string     `json:"title"` // puede llevar texto que escribió un agente
	Since   *time.Time `json:"since,omitempty"`
	URL     string     `json:"url,omitempty"`
}

type reportProjectJSON struct {
	Project      string               `json:"project"`
	URL          string               `json:"url"`
	Lands        int                  `json:"lands"`
	Reverts      int                  `json:"reverts"`
	Landed       []reportChangeJSON   `json:"landed"`
	Reverted     []reportRevertJSON   `json:"reverted"`
	Red          []reportRedJSON      `json:"red"`
	Clashes      []reportClashJSON    `json:"clashes"`
	ClashesSince *time.Time           `json:"clashes_since,omitempty"` // jig no guarda lotes anteriores
	Expired      []reportQuestionJSON `json:"expired_questions"`
	QueueDone    []reportTaskJSON     `json:"queue_done"`
	QueueFailed  []reportAttemptJSON  `json:"queue_failed"`
	Spend        []reportSpendJSON    `json:"spend"`
	Verification *reportRunsJSON      `json:"verification,omitempty"`       // corridas del verificador en el periodo
	TasksRan     *reportRunsJSON      `json:"task_runs_finished,omitempty"` // tareas en runners que terminaron
	Deployments  []reportDeployJSON   `json:"deployments"`
	// Forecast es de ahora, no del periodo: a qué hora se acabaría el trabajo o el presupuesto.
	Forecast   *prevision.Forecast `json:"forecast,omitempty"`
	Incomplete []string            `json:"incomplete,omitempty"`
}

type reportRunsJSON struct {
	Count      int    `json:"count"`
	Failed     int    `json:"failed"`
	DurationMs int64  `json:"duration_ms"`
	Summary    string `json:"summary"` // lo mismo, en una frase
}

type reportDeployJSON struct {
	ID          string     `json:"id"`
	Environment string     `json:"environment"`
	Change      uint64     `json:"change"`
	State       string     `json:"state"`
	Rollback    bool       `json:"rollback,omitempty"`
	RequestedBy string     `json:"requested_by,omitempty"`
	DecidedBy   string     `json:"decided_by,omitempty"`
	At          time.Time  `json:"requested_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	URL         string     `json:"url"`
	Summary     string     `json:"summary"`
}

func reportRuns(r parte.Runs, summary string) *reportRunsJSON {
	if r.Count == 0 {
		return nil
	}
	return &reportRunsJSON{Count: r.Count, Failed: r.Failed, DurationMs: r.Took.Milliseconds(), Summary: summary}
}

func reportReds(items []parte.Red) []reportRedJSON {
	out := make([]reportRedJSON, 0, len(items))
	for _, x := range items {
		out = append(out, reportRedJSON{Agent: x.Agent, Summary: x.Summary, OpenedAt: x.Opened, ClosedAt: optionalTime(x.Closed), Open: x.Open,
			Dismissed: x.Dismissed, RevertedBy: x.RevertedByTx, Incident: x.ID, Owner: x.Owner, Note: x.Note, NoteBy: x.NoteBy})
	}
	return out
}

// reportDeploys lleva a JSON los despliegues de un proyecto cuya dirección es project.
func reportDeploys(project string, items []parte.Deploy) []reportDeployJSON {
	out := make([]reportDeployJSON, 0, len(items))
	for _, d := range items {
		out = append(out, reportDeployJSON{ID: d.ID.String(), Environment: d.Environment, Change: d.Tx, State: d.State, Rollback: d.Rollback,
			RequestedBy: d.By, DecidedBy: d.DecidedBy, At: d.At.UTC(), FinishedAt: optionalTime(d.Finished),
			URL: project + "/entornos/" + url.PathEscape(d.Environment), Summary: d.Sentence(idioma.Con(context.Background(), "es"))})
	}
	return out
}

type reportChangeJSON struct {
	Change uint64    `json:"change"`
	Agent  string    `json:"agent"`
	Motive string    `json:"motive"`
	At     time.Time `json:"at"`
	URL    string    `json:"url"`
}

type reportRevertJSON struct {
	Change         uint64    `json:"change"`
	RevertedChange uint64    `json:"reverted_change"`
	Agent          string    `json:"agent,omitempty"` // de quién era lo deshecho
	Motive         string    `json:"motive,omitempty"`
	Why            string    `json:"why"`
	Tests          []string  `json:"tests,omitempty"`
	At             time.Time `json:"at"`
	URL            string    `json:"url"`
}

type reportRedJSON struct {
	Incident int64 `json:"incident"`
	// Owner es quién lo tomó; Note, la última nota de postmortem (dato ajeno) y NoteBy, quién la escribió.
	Owner      string     `json:"owner,omitempty"`
	Note       string     `json:"note,omitempty"`
	NoteBy     string     `json:"note_by,omitempty"`
	Agent      string     `json:"agent,omitempty"`
	Summary    string     `json:"summary"`
	OpenedAt   time.Time  `json:"opened_at"`
	ClosedAt   *time.Time `json:"closed_at,omitempty"`
	Open       bool       `json:"open,omitempty"`
	Dismissed  string     `json:"dismissed,omitempty"`
	RevertedBy uint64     `json:"reverted_by,omitempty"`
}

type reportClashJSON struct {
	Agent   string    `json:"agent"`
	Task    string    `json:"task,omitempty"`
	Outcome string    `json:"outcome"` // conflict, check_failed o refused
	At      time.Time `json:"at"`
}

type reportQuestionJSON struct {
	ID       string    `json:"id"`
	Agent    string    `json:"agent"`
	Question string    `json:"question"`
	Blocked  bool      `json:"blocked,omitempty"`
	At       time.Time `json:"expired_at"`
	// IfNoAnswer: lo que el agente anunció y siguió haciendo sin aprobación; Corrected, una persona lo corrigió después.
	IfNoAnswer string `json:"if_no_answer,omitempty"`
	Corrected  bool   `json:"corrected,omitempty"`
}

type reportTaskJSON struct {
	Number int       `json:"number"`
	Title  string    `json:"title"`
	Agent  string    `json:"agent,omitempty"`
	At     time.Time `json:"at"`
	URL    string    `json:"url"`
}

type reportAttemptJSON struct {
	Number  int       `json:"number"`
	Title   string    `json:"title"`
	Agent   string    `json:"agent"`
	Outcome string    `json:"outcome"` // soltado, retirado, caducado o revertido
	Tried   string    `json:"tried,omitempty"`
	Why     string    `json:"why,omitempty"`
	At      time.Time `json:"at"`
	URL     string    `json:"url"`
}

type reportSpendJSON struct {
	Agent  string `json:"agent"`
	Tokens int64  `json:"tokens"`
}

func (a *API) reportSources() parte.Sources {
	return parte.Sources{Sources: a.swarmSources()}
}

// reportReader es quién puede pedir el parte de todos sus proyectos con este token.
func (a *API) reportReader(w http.ResponseWriter, r *http.Request, c caller) bool {
	if !a.d.Authz.Can(r.Context(), c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return false
	}
	return true
}

func reportFailed(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "api: parte del enjambre", "error", err)
	fail(w, http.StatusInternalServerError, "server_error", "No se pudo armar el parte.")
}

// reportPeriod lee `since` y `hours` de la consulta, con la marca de lo visto de quien llama.
func (a *API) reportPeriod(w http.ResponseWriter, r *http.Request, c caller, project *uuid.UUID) (parte.Period, bool) {
	seen, err := parte.Seen(r.Context(), a.d.Q, c.actor.ID, project)
	if err != nil {
		reportFailed(w, r, err)
		return parte.Period{}, false
	}
	q := r.URL.Query()
	per, err := parte.Parse(q.Get("since"), q.Get("hours"), seen, time.Now())
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return per, false
	}
	return per, true
}

// allReport arma el parte de todos los proyectos de quien llama.
func (a *API) allReport(w http.ResponseWriter, r *http.Request, c caller) (parte.Report, bool) {
	if !a.reportReader(w, r, c) {
		return parte.Report{}, false
	}
	per, good := a.reportPeriod(w, r, c, nil)
	if !good {
		return parte.Report{}, false
	}
	rep, err := a.reportSources().All(idioma.Con(r.Context(), "es"), c.actor, per)
	if err != nil {
		reportFailed(w, r, err)
		return rep, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return rep, true
}

// projectReport arma el de un proyecto, que es de sus miembros.
func (a *API) projectReport(w http.ResponseWriter, r *http.Request, c caller) (parte.Report, bool) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return parte.Report{}, false
	}
	per, good := a.reportPeriod(w, r, c, &p.ID)
	if !good {
		return parte.Report{}, false
	}
	rep, member, err := a.reportSources().One(idioma.Con(r.Context(), "es"), c.actor, p, per)
	if err != nil {
		reportFailed(w, r, err)
		return rep, false
	}
	if !member {
		a.membersOnly(w, c, "El parte del enjambre es de los miembros del proyecto.")
		return rep, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return rep, true
}

func (a *API) swarmReportAll(w http.ResponseWriter, r *http.Request, c caller) {
	if rep, good := a.allReport(w, r, c); good {
		ok(w, a.reportJSON(rep))
	}
}

func (a *API) swarmReport(w http.ResponseWriter, r *http.Request, c caller) {
	if rep, good := a.projectReport(w, r, c); good {
		ok(w, a.reportJSON(rep))
	}
}

func (a *API) swarmReportAllMarkdown(w http.ResponseWriter, r *http.Request, c caller) {
	if rep, good := a.allReport(w, r, c); good {
		a.sendMarkdown(w, parte.FileName("todos", rep.Period), rep.Markdown(idioma.Con(r.Context(), "es"), "Mientras no mirabas", strings.TrimRight(a.d.BaseURL, "/"), time.Now()))
	}
}

func (a *API) swarmReportMarkdown(w http.ResponseWriter, r *http.Request, c caller) {
	if rep, good := a.projectReport(w, r, c); good {
		slug := r.PathValue("project")
		a.sendMarkdown(w, parte.FileName(slug, rep.Period), rep.Markdown(idioma.Con(r.Context(), "es"), "Mientras no mirabas: "+r.PathValue("org")+"/"+slug, strings.TrimRight(a.d.BaseURL, "/"), time.Now()))
	}
}

// sendMarkdown entrega un informe como archivo para bajar.
func (a *API) sendMarkdown(w http.ResponseWriter, name, body string) {
	h := w.Header()
	h.Set("Content-Type", "text/markdown; charset=utf-8")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(body))
}

type reportSeenJSON struct {
	Until time.Time `json:"until,omitempty"` // hasta dónde se vio: el `until` del parte leído; sin él, ahora
}

func (a *API) swarmReportSeenAll(w http.ResponseWriter, r *http.Request, c caller) {
	a.markReportSeen(w, r, c, nil)
}

func (a *API) swarmReportSeen(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.member(r.Context(), c, p) {
		a.membersOnly(w, c, "El parte del enjambre es de los miembros del proyecto.")
		return
	}
	a.markReportSeen(w, r, c, &p.ID)
}

func (a *API) markReportSeen(w http.ResponseWriter, r *http.Request, c caller, project *uuid.UUID) {
	if !a.d.Authz.Can(r.Context(), c.actor, authz.UserNotifications, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserNotifications, "user", c.actor.Handle)
		return
	}
	var in reportSeenJSON
	if !readJSON(w, r, &in) {
		return
	}
	if in.Until.IsZero() || in.Until.After(time.Now()) {
		in.Until = time.Now()
	}
	if err := parte.MarkSeen(r.Context(), a.d.Q, c.actor.ID, project, in.Until); err != nil {
		reportFailed(w, r, err)
		return
	}
	in.Until = in.Until.UTC().Truncate(time.Second)
	ok(w, in)
}

func (a *API) reportItems(items []parte.Pending) []reportItemJSON {
	base := strings.TrimRight(a.d.BaseURL, "/")
	out := make([]reportItemJSON, 0, len(items))
	for _, i := range items {
		j := reportItemJSON{Project: i.Project, Kind: string(i.Kind), Label: parte.Label(idioma.Con(context.Background(), "es"), i.Kind), ID: i.ID, Agent: i.Agent, Title: i.Title, Since: optionalTime(i.Since)}
		if i.Path != "" {
			j.URL = base + i.Path
		}
		out = append(out, j)
	}
	return out
}

func (a *API) reportJSON(rep parte.Report) swarmReportJSON {
	base := strings.TrimRight(a.d.BaseURL, "/")
	out := swarmReportJSON{Since: rep.Period.Since, Until: rep.Period.Until, Basis: rep.Period.Basis, Clamped: rep.Period.Clamped,
		NeedsPerson: a.reportItems(rep.Needs), Stuck: a.reportItems(rep.Stuck), Projects: []reportProjectJSON{}, Quiet: rep.Quiet, Omitted: rep.Omitted}
	for _, p := range rep.Projects {
		url := base + p.Path
		j := reportProjectJSON{Project: p.Name, URL: url, Lands: p.Lands, Reverts: p.Reverts, ClashesSince: optionalTime(p.ClashesSince), Incomplete: p.Missing,
			Landed: []reportChangeJSON{}, Reverted: []reportRevertJSON{}, Clashes: []reportClashJSON{}, Expired: []reportQuestionJSON{},
			QueueDone: []reportTaskJSON{}, QueueFailed: []reportAttemptJSON{}, Spend: []reportSpendJSON{},
			Red:          reportReds(p.Red),
			Verification: reportRuns(p.Verify, p.Verify.VerifySentence(idioma.Con(context.Background(), "es"))), TasksRan: reportRuns(p.Tasks, p.Tasks.TaskSentence(idioma.Con(context.Background(), "es"))),
			Deployments: reportDeploys(url, p.Deploys), Forecast: p.Forecast}
		change := func(tx uint64) string { return url + "/cambio/" + strconv.FormatUint(tx, 10) }
		issue := func(n int) string { return url + "/issues/" + strconv.Itoa(n) }
		for _, x := range p.Landed {
			j.Landed = append(j.Landed, reportChangeJSON{Change: x.Tx, Agent: x.Agent, Motive: x.Motive, At: x.At.UTC(), URL: change(x.Tx)})
		}
		for _, x := range p.Reverted {
			j.Reverted = append(j.Reverted, reportRevertJSON{Change: x.Tx, RevertedChange: x.OfTx, Agent: x.Agent, Motive: x.Motive, Why: x.Why, Tests: x.Tests,
				At: x.At.UTC(), URL: change(x.Tx)})
		}
		for _, x := range p.Clashes {
			j.Clashes = append(j.Clashes, reportClashJSON{Agent: x.Agent, Task: x.Task, Outcome: x.Outcome, At: x.At})
		}
		for _, x := range p.Expired {
			j.Expired = append(j.Expired, reportQuestionJSON{ID: x.ID.String(), Agent: x.Agent, Question: x.Text, Blocked: x.Blocked, At: x.At.UTC(),
				IfNoAnswer: x.IfNoAnswer, Corrected: x.Corrected})
		}
		for _, x := range p.Done {
			j.QueueDone = append(j.QueueDone, reportTaskJSON{Number: x.Number, Title: x.Title, Agent: x.Agent, At: x.At.UTC(), URL: issue(x.Number)})
		}
		for _, x := range p.Failed {
			j.QueueFailed = append(j.QueueFailed, reportAttemptJSON{Number: x.Number, Title: x.Title, Agent: x.Agent, Outcome: x.Outcome, Tried: x.Tried,
				Why: x.Why, At: x.At.UTC(), URL: issue(x.Number)})
		}
		for _, x := range p.Spend {
			j.Spend = append(j.Spend, reportSpendJSON{Agent: x.Agent, Tokens: x.Tokens})
		}
		out.Projects = append(out.Projects, j)
	}
	return out
}

func init() {
	period := []Param{
		{Name: "since", In: "query", Type: "string", Desc: "`visto` (lo que hay sin decir nada: desde que marcaste el parte como visto o, sin marca, 24 horas) o una fecha pasada, RFC 3339 o `2026-12-22T20:00` en UTC."},
		{Name: "hours", In: "query", Type: "integer", Desc: "Las últimas N horas, de 1 a 720. No va con `since`."},
	}
	what := "Primero `needs_person` (preguntas, aprobaciones, cambios retenidos, despliegues, cola de agentes, enjambre o agentes parados) y `stuck` (tronco en rojo, choques, carpetas paradas), como están ahora; después, por proyecto, lo del periodo: cambios entrados y revertidos, rojo y recuperación, choques, preguntas que vencieron, tareas de la cola terminadas y sin salir y gasto, y `forecast`: la estimación, de ahora, de a qué hora se vaciaría la cola y se agotaría cada presupuesto (sin hora con pocos datos). Leerlo no lo marca como visto."
	const b = "/api/v1/projects/{org}/{project}/swarm/report"
	docs["GET "+swarmReportRoute] = opDoc{Tag: tCuenta, Summary: "Parte del enjambre de tus proyectos", Perm: authz.UserRead, Resp: swarmReportJSON{}, Query: period,
		Desc: "De los proyectos de los que eres miembro (se miran a fondo hasta 30). " + what}
	docs["POST "+swarmReportRoute+"/seen"] = opDoc{Tag: tCuenta, Summary: "Marcar el parte como visto", Perm: authz.UserNotifications, Body: reportSeenJSON{}, Resp: reportSeenJSON{},
		Desc: "El siguiente parte sin periodo empieza donde acaba este."}
	docs["GET "+b] = opDoc{Tag: tVivo, Summary: "Parte del enjambre del proyecto", Perm: authz.ProjectRead, Resp: swarmReportJSON{}, Query: period,
		Desc: "Es de los miembros del proyecto. " + what}
	const download = "El mismo parte como archivo. Lo que escribieron otras personas y los agentes va entre marcas y en bloques de código."
	docs["GET "+swarmReportRoute+"/markdown"] = opDoc{Tag: tCuenta, Summary: "Bajar el parte del enjambre en Markdown", Perm: authz.UserRead, Query: period, Download: "text/markdown", Desc: download}
	docs["GET "+b+"/markdown"] = opDoc{Tag: tVivo, Summary: "Bajar el parte del proyecto en Markdown", Perm: authz.ProjectRead, Query: period, Download: "text/markdown", Desc: download}
	docs["POST "+b+"/seen"] = opDoc{Tag: tVivo, Summary: "Marcar como visto el parte del proyecto", Perm: authz.UserNotifications, Body: reportSeenJSON{}, Resp: reportSeenJSON{},
		Desc: "Pide además ser miembro."}
}
