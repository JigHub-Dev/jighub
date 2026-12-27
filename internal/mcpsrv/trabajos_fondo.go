package mcpsrv

// Trabajos de fondo de la instalación: /api/v1/instance/jobs. Solo para la persona que la administra.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceJobs(srv *mcp.Server, s *session) {
	add(srv, "instance_jobs", "Trabajos de fondo", "Las colas de la instalación y los últimos trabajos que se rindieron, sin sus argumentos. Solo para la persona que la administra, con un token sin recortar.", true, s.instanceJobs)
	add(srv, "instance_jobs_retry", "Reintentar trabajos", "Reencola los trabajos descartados (un tipo o todos); hazlo con la causa arreglada: lo atrasado sale entonces. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.instanceJobsRetry)
}

type instanceJobsIn struct {
	Kind string `json:"kind,omitempty" jsonschema:"solo los descartados de este tipo; vacío: todos"`
}

func (s *session) instanceJobs(ctx context.Context, in instanceJobsIn) (string, error) {
	var out struct {
		Queues []struct {
			Queue string `json:"queue"`
			State string `json:"state"`
			Jobs  int64  `json:"jobs"`
			Since string `json:"since"`
		} `json:"queues"`
		Discarded []struct {
			ID       int64  `json:"id"`
			Kind     string `json:"kind"`
			Attempts int    `json:"attempts"`
			At       string `json:"at"`
		} `json:"discarded"`
		Truncated bool `json:"truncated"`
	}
	path := "/api/v1/instance/jobs"
	if kind := strings.TrimSpace(in.Kind); kind != "" {
		path += "?" + url.Values{"kind": {kind}}.Encode()
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(out.Queues) == 0 {
		t.line("No hay trabajos pendientes ni descartados.")
	}
	for _, q := range out.Queues {
		t.line("cola %s, %s: %d, desde %s", q.Queue, enClaro(q.State), q.Jobs, q.Since)
	}
	for _, d := range out.Discarded {
		t.line("descartado %d: %s, %d intentos, %s", d.ID, d.Kind, d.Attempts, d.At)
	}
	if out.Truncated {
		t.line("Hay más descartados: salen los %d últimos. Con kind ves los de un tipo.", len(out.Discarded))
	}
	return t.finish(), nil
}

func (s *session) instanceJobsRetry(ctx context.Context, in instanceJobsIn) (string, error) {
	var out struct {
		Retried int `json:"retried"`
		Failed  int `json:"failed"`
	}
	if err := s.post(ctx, "/api/v1/instance/jobs/retry", map[string]string{"kind": strings.TrimSpace(in.Kind)}, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Puestos otra vez en la cola: %d. No se pudieron: %d."), out.Retried, out.Failed)
	if out.Failed > 0 && out.Retried == 0 {
		return "", errors.New(t.finish())
	}
	return t.finish(), nil
}
