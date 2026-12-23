package api

// Trabajos de fondo de la instalación: GET /api/v1/instance/jobs y POST /api/v1/instance/jobs/retry. Sin argumentos ni texto
// de los errores.

import (
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jobs"
)

const discardedListed = 50

func (a *API) registerInstanceJobs() {
	a.handle("GET /api/v1/instance/jobs", a.need(a.instanceJobsList))
	a.handle("POST /api/v1/instance/jobs/retry", a.need(a.instanceJobsRetry))
}

// SetJobsControl conecta las colas; sin ellas las rutas contestan 503.
func (a *API) SetJobsControl(c jobs.Control) { a.jobsControl = c }

type queueJSON struct {
	Queue string    `json:"queue"`
	State string    `json:"state"`
	Jobs  int64     `json:"jobs"`
	Since time.Time `json:"since"`
}

type discardedJobJSON struct {
	ID       int64     `json:"id"`
	Kind     string    `json:"kind"`
	Queue    string    `json:"queue"`
	Attempts int       `json:"attempts"`
	At       time.Time `json:"at"`
}

type instanceJobsJSON struct {
	Queues    []queueJSON        `json:"queues"`
	Discarded []discardedJobJSON `json:"discarded"`
	// Truncated: hay más descartados que los que salen.
	Truncated bool `json:"truncated,omitempty"`
}

type retryJobsIn struct {
	Kind string `json:"kind,omitempty"`
}

type retryJobsJSON struct {
	Retried int `json:"retried"`
	Failed  int `json:"failed"`
}

// jobsReady pasa a quien administra la instalación, si hay colas conectadas.
func (a *API) jobsReady(w http.ResponseWriter, r *http.Request, c caller) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "jobs")
		return false
	}
	if a.jobsControl == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no enseña sus colas por la API.")
		return false
	}
	return true
}

func (a *API) instanceJobsList(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.jobsReady(w, r, c) {
		return
	}
	queues, err := a.jobsControl.Queues(r.Context())
	var discarded []jobs.Discarded
	if err == nil {
		discarded, err = a.jobsControl.Discarded(r.Context(), r.URL.Query().Get("kind"), discardedListed+1)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudieron leer las colas.")
		return
	}
	out := instanceJobsJSON{Queues: []queueJSON{}, Discarded: []discardedJobJSON{}, Truncated: len(discarded) > discardedListed}
	discarded = discarded[:min(len(discarded), discardedListed)]
	for _, q := range queues {
		out.Queues = append(out.Queues, queueJSON{Queue: q.Queue, State: q.State, Jobs: q.Jobs, Since: q.Oldest.UTC()})
	}
	for _, d := range discarded {
		out.Discarded = append(out.Discarded, discardedJobJSON{ID: d.ID, Kind: d.Kind, Queue: d.Queue, Attempts: d.Attempts, At: d.Finalized.UTC()})
	}
	ok(w, out)
}

func (a *API) instanceJobsRetry(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.jobsReady(w, r, c) {
		return
	}
	var in retryJobsIn
	if !readStrict(w, r, &in) {
		return
	}
	retried, failed, err := a.jobsControl.Retry(r.Context(), in.Kind)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudieron reintentar los trabajos.")
		return
	}
	a.au.Log(r.Context(), audit.Event{Action: audit.JobsRetried, ResourceKind: "instance", ResourceID: "trabajos", IP: c.ip,
		Detail: map[string]any{"reintentados": retried, "fallidos": failed, "origen": "api"}}.By(c.actor))
	ok(w, retryJobsJSON{Retried: retried, Failed: failed})
}
