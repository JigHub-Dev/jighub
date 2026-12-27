package mcpsrv

// La cola de lo que llega de fuera: lo abierto por cuentas sin rol, para revisarlo y cerrarlo de una vez. Es triaje: el servidor
// pide project.land y cierra cada cosa con su regla. Poner límites y moderar es de personas y no tiene herramienta.

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type outsideInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

type outsideCloseInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Issues      []int  `json:"issues,omitempty" jsonschema:"números de issue de la cola"`
	Discussions []int  `json:"discussions,omitempty" jsonschema:"números de discusión de la cola; solo los cierra quien modera"`
	Proposals   []int  `json:"proposals,omitempty" jsonschema:"números de propuesta de la cola"`
	Reason      string `json:"reason,omitempty" jsonschema:"not_planned (por defecto) o resolved"`
}

type outsideEntry struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Author    string    `json:"author"`
	Agent     bool      `json:"agent"`
	CreatedAt time.Time `json:"created_at"`
}

func registerOutside(srv *mcp.Server, s *session) {
	add(srv, "outside_queue", "Lo que llega de fuera", "Issues, discusiones y propuestas abiertos por cuentas sin rol en el proyecto, para revisarlos de una vez. Pide poder entrar cambios.", true, s.outsideQueue)
	add(srv, "close_outside", "Cerrar lo de fuera", "Cierra con motivo cosas de outside_queue; antes di a la persona qué vas a cerrar. El porqué a su autor, con comment antes. Ocultar, bloquear o limitar a alguien es de una persona: no hay herramienta.", false, s.closeOutside)
}

func (s *session) outsideQueue(ctx context.Context, in outsideInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var q struct {
		Issues, Discussions, Proposals []outsideEntry
		More                           bool
	}
	if err := s.get(ctx, base+"/outside", &q); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(q.Issues)+len(q.Discussions)+len(q.Proposals) == 0 {
		t.line("No hay nada abierto por cuentas sin rol en el proyecto.")
		return t.finish(), nil
	}
	for _, group := range []struct {
		name string
		list []outsideEntry
	}{{"Issues", q.Issues}, {"Discusiones", q.Discussions}, {"Propuestas", q.Proposals}} {
		if len(group.list) == 0 {
			continue
		}
		t.line("\n%s (%d):", group.name, len(group.list))
		t.open()
		for _, x := range group.list {
			agent := ""
			if x.Agent {
				agent = " (agente)"
			}
			t.line("#%d %s · @%s%s · %s", x.Number, t.inline(x.Title, 200), t.inline(x.Author, 80), agent, x.CreatedAt.UTC().Format("2006-01-02"))
		}
		t.close()
	}
	if q.More {
		t.line("\nHay más cosas abiertas de las que se miran: aparecen al cerrar estas.")
	}
	return t.finish(), nil
}

func (s *session) closeOutside(ctx context.Context, in outsideCloseInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if len(in.Issues)+len(in.Discussions)+len(in.Proposals) == 0 {
		return "", errors.New("di qué cerrar en issues, discussions o proposals")
	}
	var out struct {
		Closed struct{ Issues, Discussions, Proposals []int }
		Failed []struct {
			Kind    string
			Number  int
			Message string
		}
	}
	body := map[string]any{"issues": in.Issues, "discussions": in.Discussions, "proposals": in.Proposals, "reason": in.Reason}
	if err := s.post(ctx, base+"/outside/close", body, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	numbers := func(list []int) string {
		if len(list) == 0 {
			return s.dice("ninguno")
		}
		parts := make([]string, len(list))
		for i, n := range list {
			parts[i] = "#" + strconv.Itoa(n)
		}
		return strings.Join(parts, ", ")
	}
	none := len(out.Failed) > 0 && len(out.Closed.Issues)+len(out.Closed.Discussions)+len(out.Closed.Proposals) == 0
	if none {
		t.line("%s", s.dice("No se cerró nada."))
	} else {
		t.line(s.dice("Cerrado. Issues: %s. Discusiones: %s. Propuestas: %s."), numbers(out.Closed.Issues), numbers(out.Closed.Discussions), numbers(out.Closed.Proposals))
	}
	for _, f := range out.Failed {
		t.line(s.dice("Sin cerrar, %s #%d: %s"), t.inline(f.Kind, 20), f.Number, t.inline(f.Message, 300))
	}
	if none {
		return "", errors.New(t.finish())
	}
	return t.finish(), nil
}
