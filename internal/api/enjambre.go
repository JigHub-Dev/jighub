package api

// El enjambre de un vistazo (`GET …/swarm`): lo atascado, lo que espera a una persona y quién trabaja en qué. Las listas salen
// de internal/vistazo, lo mismo que enseña la pantalla Enjambre; `swarm_status` de /mcp y `jh enjambre` leen de aquí.
// Lleva además los avisos de «voy a tocar X» de todo el proyecto, para no tener que preguntar ruta a ruta.

import (
	"cmp"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/prevision"
	"jighub/internal/vistazo"
)

type attentionJSON struct {
	Kind  string     `json:"kind"`  // question, approval, held_change, deployment, task, limit, budget, red, agent_stuck, conflict, check_failed, refused, queue_stuck, approval_blocked, cut, stalled, no_signal, alert
	Label string     `json:"label"` // la clase como la llama la web
	ID    string     `json:"id,omitempty"`
	Agent string     `json:"agent,omitempty"`
	Title string     `json:"title"` // puede llevar texto que escribió un agente
	Since *time.Time `json:"since,omitempty"`
	URL   string     `json:"url,omitempty"`
}

type folderJSON struct {
	Folder    string     `json:"folder"`
	Agent     *string    `json:"agent"`
	Model     *string    `json:"model,omitempty"`
	State     string     `json:"state"` // busy | idle | …
	Task      *string    `json:"task"`
	Subtask   *string    `json:"subtask,omitempty"`
	Parent    *string    `json:"parent_folder,omitempty"`
	BaseTx    uint64     `json:"base_tx"`
	Paths     []string   `json:"paths"`
	Draft     int        `json:"draft_files"`
	LastPhoto *time.Time `json:"last_photo_at,omitempty"`
	Since     *time.Time `json:"since,omitempty"`            // desde cuándo está ocupada
	Last      *time.Time `json:"last_activity_at,omitempty"` // última señal de vida
	Stalled   bool       `json:"stalled,omitempty"`
	NoSignal  bool       `json:"no_signal,omitempty"`
	// Said: lo que su agente dice de sí. Es su palabra, no una señal de vida.
	Said *agentProgressJSON `json:"said,omitempty"`
}

type swarmJSON struct {
	Tip         uint64              `json:"tip"`
	Status      string              `json:"status"`
	Agents      int                 `json:"agents_working"`
	Stuck       []attentionJSON     `json:"stuck"`
	NeedsPerson []attentionJSON     `json:"needs_person"`
	Folders     []folderJSON        `json:"folders"`
	Said        []agentProgressJSON `json:"said,omitempty"` // lo que dicen de sí agentes sin carpeta ocupada
	// Intents: avisos vivos de «voy a tocar X» (POST …/path-intents). No bloquean. Solo a miembros.
	Intents []pathIntentJSON `json:"intents,omitempty"`
	// Forecast: a qué hora se acabaría el trabajo o el presupuesto. Solo a miembros; falta si no hay nada que decir.
	Forecast   *prevision.Forecast `json:"forecast,omitempty"`
	Incomplete []string            `json:"incomplete,omitempty"`
	Halted     bool                `json:"halted,omitempty"`      // parado: los agentes no actúan (parada.go)
	HaltReason string              `json:"halt_reason,omitempty"` // solo a miembros
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

func (a *API) attention(items []vistazo.Item) []attentionJSON {
	base := strings.TrimRight(a.d.BaseURL, "/")
	out := make([]attentionJSON, 0, len(items))
	for _, i := range items {
		j := attentionJSON{Kind: string(i.Kind), Label: i.Kind.Label(), ID: i.ID, Agent: i.Agent, Title: i.Title, Since: optionalTime(i.Since)}
		if i.Path != "" {
			j.URL = base + i.Path
		}
		out = append(out, j)
	}
	return out
}

// swarmSources son de dónde sale el vistazo; el parte lee de las mismas.
func (a *API) swarmSources() vistazo.Sources {
	return vistazo.Sources{Q: a.d.Q, Authz: a.d.Authz, JD: a.t.JD, Issues: a.iss.Issues, Deployments: a.dep.Deployments, Tasks: a.t.TaskRuns, Limits: a.agentLimits, Budgets: a.budgets}
}

func (a *API) swarm(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	f, err := a.t.JD.Folders(ctx, p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	out := swarmJSON{Tip: f.Tip, Status: StatusOf(f), Agents: f.Busy(), Folders: make([]folderJSON, 0, len(f.Folders))}
	haltReason := ""
	switch halt, err := a.d.Q.GetProjectHalt(ctx, p.ID); {
	case err == nil:
		out.Halted, haltReason = true, claves.Redact(halt.Reason)
	case !errors.Is(err, pgx.ErrNoRows):
		out.Incomplete = append(out.Incomplete, "la parada")
	}
	// Quien no es miembro solo ve cuántos agentes trabajan y el verde (COMUNIDAD, decisión 7): el resto enseña tareas, rutas y
	// trabajo sin terminar. Es la misma regla que la pantalla Enjambre.
	var view vistazo.View
	folders := f.Folders
	signs := map[string]vistazo.Sign{}
	if a.member(ctx, c, p) {
		out.HaltReason = haltReason
		view = a.swarmSources().Load(ctx, c.actor, p, cp, "/"+org.Slug+"/"+p.Slug, f.Folders)
		board, err := a.t.JD.Board(ctx, p.JigdProject)
		if err != nil { // sin tablero quedan las fotos; el vistazo ya lo dice en `incomplete`
			board = jigd.Board{}
		}
		signs = vistazo.Signs(f.Folders, board, time.Now())
		if out.Forecast, err = a.swarmSources().Forecast(ctx, c.actor, p, cp); err != nil {
			slog.WarnContext(ctx, "api: previsión del enjambre", "proyecto", p.Slug, "error", err)
			out.Incomplete = append(out.Incomplete, "la previsión")
		}
		if a.t.SearchDB != nil {
			live, err := autoria.LiveIntents(ctx, a.t.SearchDB, p.ID, time.Now())
			if err != nil {
				slog.WarnContext(ctx, "api: avisos de intención del enjambre", "proyecto", p.Slug, "error", err)
				out.Incomplete = append(out.Incomplete, "los avisos de intención")
			}
			for _, i := range live {
				out.Intents = append(out.Intents, intentView(i))
			}
		}
	} else {
		folders = nil
	}
	out.Stuck, out.NeedsPerson, out.Incomplete = a.attention(view.Stuck), a.attention(view.Waiting), append(out.Incomplete, view.Missing...)
	said, loose := vistazo.ByFolder(folders, view.Said)
	for _, x := range loose {
		out.Said = append(out.Said, progressView(x))
	}
	for _, x := range folders {
		j := folderJSON{Folder: x.Folder, Agent: x.Agent, Model: x.Model, State: x.State, Task: x.Task, Subtask: x.Subtask, Parent: x.ParentFolder,
			BaseTx: x.BaseTx, Paths: append([]string{}, x.Paths...), Draft: x.DraftTotal}
		if x.LastPhotoMs > 0 {
			j.LastPhoto = optionalTime(time.UnixMilli(x.LastPhotoMs))
		}
		if s, busy := signs[x.Folder]; busy {
			j.Since, j.Last, j.Stalled, j.NoSignal = optionalTime(s.Since), optionalTime(s.Last), s.Stalled && !s.NoSignal, s.NoSignal
		}
		if x, has := said[x.Folder]; has {
			v := progressView(x)
			j.Said = &v
		}
		out.Folders = append(out.Folders, j)
	}
	// Quien dice estar atascado, primero.
	slices.SortStableFunc(out.Folders, func(a, b folderJSON) int { return cmp.Compare(saysStuck(b), saysStuck(a)) })
	ok(w, out)
}
