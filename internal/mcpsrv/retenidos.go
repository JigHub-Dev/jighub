package mcpsrv

// held_change: los cambios retenidos por una zona y lo que cambiaría cada uno. Es GET …/approvals y …/approvals/{id}/diff, con sus
// permisos; aprobar y rechazar no tienen herramienta. Motivos, rutas y diffs son texto ajeno. withdraw_held_change es POST
// …/approvals/{id}/withdraw: la API decide quién puede (un agente, solo lo que él mismo dejó retenido).

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type heldChangeInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id,omitempty" jsonschema:"la aprobación («A3»); sin él, la lista de lo pendiente"`
	State   string `json:"state,omitempty" jsonschema:"sin id: pending (por omisión), approved, landed, rejected, blocked o todas; lo decidido dice quién y por qué"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"tronco de la aprobación, si no es principal"`
	Path    string `json:"path,omitempty" jsonschema:"solo un archivo"`
	cursorInput
	textInput
	textFromInput
	restInput // corte.go
}

func registerHeld(srv *mcp.Server, s *session) {
	add(srv, "held_change", "Cambios retenidos", "Cambios retenidos por zona protegida; con id, lo que cambiaría. No aprueba ni rechaza: eso es de una persona.", true, s.heldChange)
	add(srv, "withdraw_held_change", "Retirar un cambio retenido", "Retira un cambio tuyo retenido por zona protegida para que no entre. Solo lo tuyo. No lo aprueba.", false, s.withdrawHeld)
}

func (s *session) heldChange(ctx context.Context, in heldChangeInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	// Va dentro de la ruta: «A» y un número.
	if in.ID != "" && strings.Trim(in.ID, "A0123456789") != "" {
		return "", errors.New("id es la aprobación, como «A3»")
	}
	t := newText(ctx, in.textInput)
	q := url.Values{}
	if in.Trunk != "" {
		q.Set("trunk", in.Trunk)
	}
	if in.ID == "" {
		switch in.State {
		case "":
			q.Set("state", "pending")
		case "pending", "approved", "landed", "rejected", "blocked":
			q.Set("state", in.State)
		case "todas":
		default:
			return "", errors.New("state es pending, approved, landed, rejected, blocked o todas")
		}
		var d page[struct {
			ID       string `json:"id"`
			Trunk    string `json:"trunk"`
			State    string `json:"state"`
			Agent    string `json:"agent"`
			Motive   string `json:"motive"`
			Files    int    `json:"files_total"`
			Decision *struct {
				By     string `json:"by"`
				Human  string `json:"human"`
				Reason string `json:"reason"`
			} `json:"decision"`
		}]
		if err := s.get(ctx, withCursor(base+"/approvals?"+q.Encode(), in.Cursor), &d); err != nil {
			return "", err
		}
		if len(d.Data) == 0 {
			if in.State == "" || in.State == "pending" {
				return "No hay cambios retenidos pendientes.", nil
			}
			return "No hay cambios retenidos con ese estado.", nil
		}
		t.open()
		for _, a := range d.Data {
			where := ""
			if a.Trunk != "" {
				where = " (tronco " + t.inline(a.Trunk, 80) + ")"
			}
			state := ""
			if a.State != "pending" {
				state = " [" + t.inline(enClaro(a.State), 20) + "]"
			}
			t.line("- %s%s%s %s: %s (%d arch.)", t.inline(a.ID, 20), where, state, t.inline(a.Agent, 80), t.inline(a.Motive, 200), a.Files)
			if x := a.Decision; x != nil {
				who := x.Human
				if who == "" {
					who = x.By
				}
				t.line("  Decidió %s. %s", t.inline(who, 80), t.inline(x.Reason, 300))
			}
		}
		t.close()
		d.more(t)
		return t.finish(), nil
	}
	from := 0
	if in.TextFrom != "" {
		if in.Path, from, err = splitTextFrom(in.TextFrom); err != nil {
			return "", err
		}
	}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	var d struct {
		State     string `json:"state"`
		Agent     string `json:"agent"`
		Motive    string `json:"motive"`
		BaseTx    uint64 `json:"base_tx"`
		Supported bool   `json:"supported"`
		Added     int    `json:"added"`
		Removed   int    `json:"removed"`
		Hidden    int    `json:"hidden_files"`
		Files     []struct {
			Path string `json:"path"`
			Op   string `json:"op"`
			Note string `json:"note"`
			Diff string `json:"diff"`
		} `json:"files"`
	}
	if err := s.get(ctx, base+"/approvals/"+in.ID+"/diff?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t.line("%s (%s), sobre @%d. +%d −%d.", in.ID, enClaro(d.State), d.BaseTx, d.Added, d.Removed)
	if !d.Supported {
		t.line("Este servidor de jig no da el contenido de lo retenido.")
	}
	if d.Hidden > 0 {
		t.line("Hay %d archivos más que no se enseñan.", d.Hidden)
	}
	t.open()
	t.line("Agente: %s. Motivo: %s", t.inline(d.Agent, 80), t.inline(d.Motive, 400))
	for _, f := range d.Files {
		if t.b.Len() >= textHistoryOutput {
			t.line("(cortado por tamaño: pide cada archivo con path)")
			break
		}
		t.line("%s %s %s", f.Op, t.path(f.Path), t.inline(f.Note, 200))
		if f.Diff != "" {
			t.longCode(f.Diff, from, diffLimit, t.path(f.Path))
		}
	}
	t.close()
	return t.finish(), nil
}

type withdrawHeldInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"la aprobación que espera tu cambio, por ejemplo A3"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"su tronco, si no es principal"`
}

func (s *session) withdrawHeld(ctx context.Context, in withdrawHeldInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(in.ID)
	if id == "" || id == "." || id == ".." {
		return "", errors.New("«id» es la aprobación, por ejemplo A3")
	}
	path := base + "/approvals/" + url.PathEscape(id) + "/withdraw"
	if in.Trunk != "" {
		path += "?trunk=" + url.QueryEscape(in.Trunk)
	}
	return s.dice("Retirado: ese cambio ya no va a entrar."), s.post(ctx, path, nil, nil)
}
