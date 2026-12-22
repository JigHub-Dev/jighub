package jigd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// La cola de tareas bajo demanda (docs/PETICIONES-A-JIG.md, T2 y T3): jighub encola por nombre una tarea del `jig.toml` de un @N y
// pregunta cómo va. La orden sale siempre del árbol; jigd encola y nunca la ejecuta. Un jigd que todavía no la conoce contesta
// CodeOutdated.
func init() {
	writeOps["job_submit"], writeOps["job_cancel"] = true, true
	readOnlyOps["job_status"] = true
}

// JobOutbox es el buzón de un trabajo: adonde la máquina pide los secretos y envía registro y archivos.
type JobOutbox struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// JobRequest es lo que pide `job_submit`.
type JobRequest struct {
	Tx    uint64
	Task  string
	Key   string // hace idempotente el envío
	Env   map[string]string
	Needs []string // etiquetas que además debe tener la máquina
	Fresh bool     // carpeta y HOME propios del trabajo, borrados al terminar
	Box   JobOutbox
}

// Estados de `job_status`.
const (
	JobQueued   = "queued"
	JobClaimed  = "claimed"
	JobDone     = "done"
	JobLost     = "lost"
	JobCanceled = "canceled"
)

// JobState es la respuesta de `job_status`.
type JobState struct {
	State      string `json:"state"`
	Runner     string `json:"runner"` // el `sub` del runner que lo tomó (`runner:<id>`)
	ClaimedMs  int64  `json:"claimed_ms"`
	ExitCode   *int   `json:"exit_code"`
	TimedOut   bool   `json:"timed_out"`
	DurationMs *int64 `json:"duration_ms"`
	Output     string `json:"output"`
}

// JobSubmit encola la tarea y devuelve el id del trabajo.
func (c *Client) JobSubmit(ctx context.Context, project string, in JobRequest) (string, error) {
	args := map[string]any{"project": project, "task": in.Task, "key": in.Key,
		"outbox": map[string]any{"url": in.Box.URL, "token": in.Box.Token}}
	if in.Tx > 0 { // sin él jig toma la punta
		args["tx"] = in.Tx
	}
	if len(in.Env) > 0 {
		args["env"] = in.Env
	}
	if len(in.Needs) > 0 {
		args["needs"] = in.Needs
	}
	if in.Fresh {
		args["fresh"] = true
	}
	var out struct {
		JobID string `json:"job_id"`
	}
	err := c.Call(ctx, "job_submit", args, &out)
	return out.JobID, err
}

// QueueFull dice si jig no encoló porque su cola está llena: se reintenta luego. Llega como `QuotaExceeded` con el nombre del
// tope en `details.reason` (`jobs_waiting_…`); no es falta de disco. Las cifras de jig no se enseñan.
func QueueFull(err error) bool {
	var e *Error
	if !errors.As(err, &e) || e.Code != "QuotaExceeded" {
		return false
	}
	var d struct {
		Reason string `json:"reason"`
	}
	return json.Unmarshal(e.Details, &d) == nil && strings.HasPrefix(d.Reason, "jobs_waiting_")
}

// TooManyProjectsMessage es lo que se dice cuando jig no admite otro proyecto: no es falta de espacio ni culpa de quien pide.
const TooManyProjectsMessage = "La instalación llegó al máximo de proyectos que admite: ahora no se puede crear, importar ni " +
	"derivar ninguno. No es por tu cuenta. Avisa a quien la administra."

// TooManyProjects dice si jig negó un proyecto nuevo por uno de sus topes de cuántos o cuánto puede haber (`[net.limits]`).
func TooManyProjects(err error) bool {
	var e *Error
	if !errors.As(err, &e) || e.Code != "QuotaExceeded" {
		return false
	}
	var d struct {
		Reason string `json:"reason"`
	}
	if json.Unmarshal(e.Details, &d) != nil {
		return false
	}
	switch d.Reason {
	case "projects_per_identity", "projects_per_org", "projects_total", "unbounded_project":
		return true
	}
	return false
}

// JobStatus dice cómo va un trabajo. NotFound: jigd ya no lo conoce (la cola está en memoria).
func (c *Client) JobStatus(ctx context.Context, project, id string) (JobState, error) {
	var out JobState
	err := c.Call(ctx, "job_status", map[string]any{"project": project, "job_id": id}, &out)
	return out, err
}

// JobCancel cancela un trabajo; repetirlo no da error. Con el trabajo tomado, la máquina se entera en su siguiente latido.
func (c *Client) JobCancel(ctx context.Context, project, id string) error {
	return c.Call(ctx, "job_cancel", map[string]any{"project": project, "job_id": id}, nil)
}
