package api

// El informe de un agente en un periodo (`GET /api/v1/agents/{handle}/report`): qué entró, qué le revirtieron y por qué, y
// qué dejó a medias. Lo arma internal/parte, lo mismo que la web; `agent_report` de /mcp y `jh agente informe` leen de aquí.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"context"
	"jighub/internal/authz"
	"jighub/internal/bitacora"
	"jighub/internal/idioma"
	"jighub/internal/parte"
)

const agentReportRoute = "/api/v1/agents/{handle}/report"

func (a *API) registerAgentReport() {
	a.handle("GET "+agentReportRoute, a.need(a.agentReport))
	a.handle("GET "+agentReportRoute+"/markdown", a.need(a.agentReportMarkdown))
	a.handle("GET "+agentRevertibleRoute, a.need(a.agentRevertible)) // revertir_agente.go
}

type agentReportJSON struct {
	// QueueStops son las colas que ahora no le dan tareas por reversiones (el cortacircuitos), sea cual sea el periodo; solo
	// las de los proyectos de los que eres miembro.
	QueueStops []agentQueueStopJSON `json:"queue_stops,omitempty"`

	Agent    string                   `json:"agent"`
	Since    time.Time                `json:"since"`
	Until    time.Time                `json:"until"`
	Basis    string                   `json:"basis"`             // dia, desde u horas
	Clamped  bool                     `json:"clamped,omitempty"` // se pidió más de 30 días atrás
	Brakes   []string                 `json:"brakes,omitempty"`  // solo para él, quien responde por él y quien lo gestiona
	Projects []agentReportProjectJSON `json:"projects"`
	Omitted  int                      `json:"omitted,omitempty"`
	// Timeline es la línea de tiempo del periodo, de lo más viejo a lo más nuevo.
	Timeline        []agentMomentJSON `json:"timeline"`
	TimelineNotes   []string          `json:"timeline_notes,omitempty"`   // lo que no se puede saber o no puedes ver
	TimelineOmitted int               `json:"timeline_omitted,omitempty"` // renglones más viejos que no caben
	// Said son los issues, propuestas y discusiones que abrió y sus comentarios del periodo, lo último primero. Solo para
	// él y quien responde por él.
	Said        []agentActionJSON `json:"said"`
	SaidOmitted bool              `json:"said_omitted,omitempty"` // hay más: agent_activity
}

type agentQueueStopJSON struct {
	Project string    `json:"project"`
	URL     string    `json:"url"` // la cola del proyecto
	Txs     []uint64  `json:"txs"` // los cambios revertidos que lo hicieron saltar
	Hours   int       `json:"hours"`
	Since   time.Time `json:"since"`
	Text    string    `json:"text"`
}

// reportSaid es cuánto de lo que abrió y comentó trae el informe.
const reportSaid = 100

type agentMomentJSON struct {
	At      time.Time  `json:"at"`
	Until   *time.Time `json:"until,omitempty"` // el final de un rato; sin él, un momento o un rato que sigue
	Kind    string     `json:"kind"`
	Project string     `json:"project,omitempty"`
	Text    string     `json:"text"` // puede llevar lo que escribió otra persona o un agente
	URL     string     `json:"url,omitempty"`
}

type agentReportProjectJSON struct {
	Project    string              `json:"project"`
	URL        string              `json:"url"`
	Lands      int                 `json:"lands"`
	Landed     []reportChangeJSON  `json:"landed"`
	Reverted   []reportRevertJSON  `json:"reverted"`
	Red        []reportRedJSON     `json:"red"`       // tronco en rojo por un cambio suyo
	Held       []agentHeldJSON     `json:"held"`      // suyo y esperando a una persona
	Folders    []agentFolderJSON   `json:"folders"`   // carpetas que sigue ocupando
	Holding    []agentHoldingJSON  `json:"holding"`   // tareas de la cola que tiene tomadas
	Questions  []agentQuestionJSON `json:"questions"` // sin respuesta: esperando o vencidas
	Proposals  []agentProposalJSON `json:"proposals"` // abiertas
	Failed     []reportAttemptJSON `json:"queue_failed"`
	Clashes    []reportClashJSON   `json:"clashes"`
	Done       []reportTaskJSON    `json:"queue_done"`
	Runs       []agentRunJSON      `json:"task_runs"`    // en cola o corriendo
	Notes      []agentNoteJSON     `json:"notes"`        // suyas, que se siguen entregando
	Intents    []agentIntentJSON   `json:"path_intents"` // avisos de intención vivos
	Tokens     int64               `json:"tokens,omitempty"`
	TasksRan   *reportRunsJSON     `json:"task_runs_finished,omitempty"` // tareas a su nombre que terminaron en el periodo
	Deploys    []reportDeployJSON  `json:"deployments"`                  // los que pidió
	Incomplete []string            `json:"incomplete,omitempty"`
}

type agentRunJSON struct {
	ID    string    `json:"id"`
	Task  string    `json:"task"`
	State string    `json:"state"`
	Since time.Time `json:"since"`
	URL   string    `json:"url"`
}

type agentNoteJSON struct {
	ID     string `json:"id"`
	Path   string `json:"path,omitempty"` // vacío: todo el proyecto
	Text   string `json:"text"`
	Pinned bool   `json:"pinned,omitempty"`
}

type agentIntentJSON struct {
	Path      string    `json:"path"`
	Note      string    `json:"note,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

type agentHeldJSON struct {
	Ref   string    `json:"ref"`
	Title string    `json:"title"`
	State string    `json:"state"`
	Since time.Time `json:"since"`
}

type agentFolderJSON struct {
	Folder string     `json:"folder"`
	Task   string     `json:"task"`
	Drafts int        `json:"drafts"` // archivos sin entrar
	Since  *time.Time `json:"since,omitempty"`
}

type agentHoldingJSON struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	TakenAt   time.Time `json:"taken_at"`
	ExpiresAt time.Time `json:"expires_at"`
	URL       string    `json:"url"`
}

type agentQuestionJSON struct {
	ID       string    `json:"id"`
	Question string    `json:"question"`
	Blocked  bool      `json:"blocked,omitempty"`
	Waiting  bool      `json:"waiting,omitempty"`
	At       time.Time `json:"expires_at"`
	// IfNoAnswer: lo que anunció que haría si nadie contestaba. Sin `waiting`, siguió con ello sin aprobación.
	IfNoAnswer string `json:"if_no_answer,omitempty"`
	Corrected  bool   `json:"corrected,omitempty"`
}

type agentProposalJSON struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
}

// agentReportFor arma el informe que pide c. No hay permiso propio de la ruta: internal/parte mira proyecto por proyecto lo
// que este token puede leer y de lo que es miembro.
func (a *API) agentReportFor(w http.ResponseWriter, r *http.Request, c caller) (parte.AgentReport, bool) {
	q := r.URL.Query()
	per, err := parte.Parse(q.Get("since"), q.Get("hours"), time.Time{}, time.Now())
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return parte.AgentReport{}, false
	}
	rep, err := a.reportSources().Agent(idioma.Con(r.Context(), "es"), c.actor, r.PathValue("handle"), per)
	switch {
	case errors.Is(err, parte.ErrNoAgent):
		fail(w, http.StatusNotFound, "not_found", err.Error())
		return rep, false
	case err != nil:
		reportFailed(w, r, err)
		return rep, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return rep, true
}

func (a *API) agentReport(w http.ResponseWriter, r *http.Request, c caller) {
	rep, good := a.agentReportFor(w, r, c)
	if !good {
		return
	}
	out := a.agentReportJSON(rep)
	if a.d.Activity != nil {
		// internal/bitacora decide quién lo lee y qué ve; a quien no responde por él (un miembro del proyecto) no se le añade.
		said, err := a.d.Activity.Read(r.Context(), c.actor, rep.Agent, bitacora.Filter{From: rep.Period.Since,
			Kinds: []string{bitacora.Issue, bitacora.Proposal, bitacora.Discussion, bitacora.Comment}})
		if err != nil && !errors.Is(err, bitacora.ErrNotFound) {
			reportFailed(w, r, err)
			return
		}
		entries := said.Entries
		if len(entries) > reportSaid {
			entries = entries[:reportSaid]
		}
		out.Said, out.SaidOmitted = a.agentActions(entries), said.Truncated || len(said.Entries) > reportSaid
	}
	ok(w, out)
}

func (a *API) agentReportMarkdown(w http.ResponseWriter, r *http.Request, c caller) {
	if rep, good := a.agentReportFor(w, r, c); good {
		a.sendMarkdown(w, parte.FileName(rep.Agent, rep.Period), rep.Markdown(idioma.Con(r.Context(), "es"), strings.TrimRight(a.d.BaseURL, "/"), time.Now()))
	}
}

func (a *API) agentReportJSON(rep parte.AgentReport) agentReportJSON {
	base := strings.TrimRight(a.d.BaseURL, "/")
	out := agentReportJSON{Agent: rep.Agent, Since: rep.Period.Since, Until: rep.Period.Until, Basis: rep.Period.Basis, Clamped: rep.Period.Clamped,
		Brakes: rep.Brakes, Projects: []agentReportProjectJSON{}, Omitted: rep.Omitted,
		Said: []agentActionJSON{}, Timeline: []agentMomentJSON{}, TimelineNotes: rep.TimelineNotes, TimelineOmitted: rep.TimelineOmitted}
	for _, x := range rep.Cuts {
		out.QueueStops = append(out.QueueStops, agentQueueStopJSON{Project: x.Project, URL: base + x.Path, Txs: x.Txs, Hours: x.Hours,
			Since: x.At.UTC(), Text: x.Sentence(idioma.Con(context.Background(), "es"))})
	}
	for _, x := range rep.Timeline {
		m := agentMomentJSON{At: x.At.UTC(), Until: optionalTime(x.Until), Kind: x.Kind, Project: x.Project, Text: x.Text}
		if x.Path != "" {
			m.URL = base + x.Path
		}
		out.Timeline = append(out.Timeline, m)
	}
	for _, p := range rep.Projects {
		url := base + p.Path
		j := agentReportProjectJSON{Project: p.Name, URL: url, Lands: p.Lands, Tokens: p.Tokens, Incomplete: p.Missing,
			TasksRan: reportRuns(p.Tasks, p.Tasks.TaskSentence(idioma.Con(context.Background(), "es"))), Deploys: reportDeploys(url, p.Deploys),
			Landed: []reportChangeJSON{}, Reverted: []reportRevertJSON{}, Held: []agentHeldJSON{}, Folders: []agentFolderJSON{},
			Holding: []agentHoldingJSON{}, Questions: []agentQuestionJSON{}, Proposals: []agentProposalJSON{}, Failed: []reportAttemptJSON{},
			Clashes: []reportClashJSON{}, Done: []reportTaskJSON{}, Runs: []agentRunJSON{}, Notes: []agentNoteJSON{}, Intents: []agentIntentJSON{},
			Red: reportReds(p.Red)}
		change := func(tx uint64) string { return url + "/cambio/" + strconv.FormatUint(tx, 10) }
		issue := func(n int) string { return url + "/issues/" + strconv.Itoa(n) }
		for _, x := range p.Landed {
			j.Landed = append(j.Landed, reportChangeJSON{Change: x.Tx, Agent: x.Agent, Motive: x.Motive, At: x.At.UTC(), URL: change(x.Tx)})
		}
		for _, x := range p.Reverted {
			j.Reverted = append(j.Reverted, reportRevertJSON{Change: x.Tx, RevertedChange: x.OfTx, Agent: x.Agent, Motive: x.Motive, Why: x.Why, Tests: x.Tests,
				At: x.At.UTC(), URL: change(x.Tx)})
		}
		for _, x := range p.Held {
			j.Held = append(j.Held, agentHeldJSON{Ref: x.Ref, Title: x.Title, State: x.State, Since: x.Since})
		}
		for _, x := range p.Folders {
			j.Folders = append(j.Folders, agentFolderJSON{Folder: x.Name, Task: x.Task, Drafts: x.Drafts, Since: optionalTime(x.Since)})
		}
		for _, x := range p.Holding {
			j.Holding = append(j.Holding, agentHoldingJSON{Number: x.Number, Title: x.Title, TakenAt: x.TakenAt.UTC(), ExpiresAt: x.ExpiresAt.UTC(), URL: issue(x.Number)})
		}
		for _, x := range p.Questions {
			j.Questions = append(j.Questions, agentQuestionJSON{ID: x.ID.String(), Question: x.Text, Blocked: x.Blocked, Waiting: x.Waiting, At: x.At.UTC(),
				IfNoAnswer: x.IfNoAnswer, Corrected: x.Corrected})
		}
		for _, x := range p.Proposals {
			j.Proposals = append(j.Proposals, agentProposalJSON{Number: x.Number, Title: x.Title, URL: url + "/propuestas/" + strconv.Itoa(x.Number)})
		}
		for _, x := range p.Failed {
			j.Failed = append(j.Failed, reportAttemptJSON{Number: x.Number, Title: x.Title, Agent: x.Agent, Outcome: x.Outcome, Tried: x.Tried,
				Why: x.Why, At: x.At.UTC(), URL: issue(x.Number)})
		}
		for _, x := range p.Clashes {
			j.Clashes = append(j.Clashes, reportClashJSON{Agent: x.Agent, Task: x.Task, Outcome: x.Outcome, At: x.At})
		}
		for _, x := range p.Done {
			j.Done = append(j.Done, reportTaskJSON{Number: x.Number, Title: x.Title, Agent: x.Agent, At: x.At.UTC(), URL: issue(x.Number)})
		}
		for _, x := range p.Runs {
			j.Runs = append(j.Runs, agentRunJSON{ID: x.ID.String(), Task: x.Task, State: x.State, Since: x.Since.UTC(), URL: url + "/tareas/ejecuciones/" + x.ID.String()})
		}
		for _, x := range p.Notes {
			j.Notes = append(j.Notes, agentNoteJSON{ID: x.ID.String(), Path: x.Path, Text: x.Text, Pinned: x.Pinned})
		}
		for _, x := range p.Intents {
			j.Intents = append(j.Intents, agentIntentJSON{Path: x.Path, Note: x.Note, ExpiresAt: x.ExpiresAt.UTC()})
		}
		out.Projects = append(out.Projects, j)
	}
	return out
}

func init() {
	period := []Param{
		{Name: "since", In: "query", Type: "string", Desc: "Desde una fecha pasada, RFC 3339 o `2026-12-22T20:00` en UTC. Sin ella ni `hours`, las últimas 24 horas."},
		{Name: "hours", In: "query", Type: "integer", Desc: "Las últimas N horas, de 1 a 720. No va con `since`."},
	}
	const who = "Lo ven el propio agente y quien responde por él (con `account.sessions`), en los proyectos que puedan leer, y los miembros de un proyecto, lo de ese proyecto. La cola, las preguntas, las aprobaciones, las carpetas y el gasto piden además ser miembro. 404 si no puedes saber nada de él."
	docs["GET "+agentReportRoute] = opDoc{Tag: tCuenta, Summary: "Informe de un agente en un periodo", Perm: authz.ProjectRead, Resp: agentReportJSON{}, Query: period,
		Desc: "`queue_stops`: las colas que ahora mismo no le dan tareas por reversiones (el cortacircuitos), con sus `@N`, sea cual sea el periodo; solo de los proyectos de los que eres miembro. `timeline`: la línea de tiempo del periodo (cola, cambios entrados y revertidos, preguntas y cuánto esperaron, paradas, horario, presupuesto, congelaciones, topes, atascos, recados y los ratos de 30 minutos o más sin señales), solo con lo que se guarda; `timeline_notes` dice lo que no se puede saber. `said`: los issues, propuestas y discusiones que abrió y sus comentarios del periodo, con enlace (solo para él y quien responde por él; hasta 100). Por proyecto: qué entró, qué le revirtieron y por qué, qué dejó a medias y lo que sigue vivo a su nombre (ejecuciones, notas y avisos de intención), cuánto corrieron las tareas a su nombre y qué despliegues pidió. Solo lee: parar y contener a un agente lo hace una persona en la web. " + who}
	docs["GET "+agentReportRoute+"/markdown"] = opDoc{Tag: tCuenta, Summary: "Bajar el informe de un agente en Markdown", Perm: authz.ProjectRead, Query: period,
		Download: "text/markdown", Desc: "El mismo informe como archivo, con lo ajeno entre marcas y en bloques de código. " + who}
}
