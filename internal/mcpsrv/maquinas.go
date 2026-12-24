package mcpsrv

// `project_machines`: GET …/machines, con sus permisos. El nombre de una máquina y sus etiquetas los escribe otra persona.

import (
	"context"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type machinesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

func registerMachines(srv *mcp.Server, s *session) {
	add(srv, "project_machines", "Máquinas del proyecto", "Máquinas de un proyecto: conexión, etiquetas y si están ocupadas. Por qué no arranca una ejecución: task_runs.", true, s.machines)
}

func (s *session) machines(ctx context.Context, in machinesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d struct {
		Machines []struct {
			Name           string    `json:"name"`
			OS             string    `json:"os"`
			Owner          string    `json:"owner"`
			Online         bool      `json:"online"`
			LastSeenAt     time.Time `json:"last_seen_at"`
			Busy           bool      `json:"busy"`
			CanRun         bool      `json:"can_run"`
			SecretsAllowed bool      `json:"secrets_allowed"`
			Labels         []string  `json:"labels"`
			Revoked        bool      `json:"revoked"`
		} `json:"machines"`
		Live        bool `json:"live"`
		OtherOnline int  `json:"other_online"`
	}
	if err := s.get(ctx, base+"/machines", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Machines) == 0 {
		t.line("El proyecto no tiene ninguna máquina registrada.")
	} else {
		t.open()
		for _, m := range d.Machines {
			state := "sin conexión"
			switch {
			case m.Online && m.Busy:
				state = "conectada, ocupada"
			case m.Online:
				state = "conectada"
			}
			if m.Revoked {
				state = "Revocado"
			}
			if !m.LastSeenAt.IsZero() {
				state += ", última señal " + day(m.LastSeenAt) + " UTC"
			} else {
				state += ", nunca dio señales"
			}
			if !m.CanRun && !m.Revoked {
				state += ", ya no puede correr este proyecto"
			}
			if m.SecretsAllowed {
				state += ", autorizada para secretos"
			}
			t.line("- %s (%s, de @%s): %s", t.inline(m.Name, 80), t.inline(m.OS, 40), t.inline(m.Owner, 80), state)
			if len(m.Labels) > 0 {
				t.line("  etiquetas: %s", t.inline(strings.Join(m.Labels, ", "), 300))
			}
		}
		t.close()
	}
	if d.OtherOnline > 0 {
		t.line("Hay además %d conectadas a jig sin registrar en jighub.", d.OtherOnline)
	}
	if !d.Live {
		t.line("jig no dijo quién está conectada: «conectada» es solo que dio señales hace poco.")
	}
	return t.finish(), nil
}
