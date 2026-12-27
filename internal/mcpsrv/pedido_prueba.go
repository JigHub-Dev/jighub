package mcpsrv

// La prueba de un pedido: qué cambia, capturas antes/después y un enlace para probar (GET, POST y DELETE
// …/requests/{number}/proof y …/auto-requests/{tx}/proof). Las capturas son archivos ya dejados en el pedido (pedido_dejado.go).

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type proofShotInput struct {
	Caption string `json:"caption,omitempty" jsonschema:"qué se ve"`
	Before  string `json:"before,omitempty" jsonschema:"nombre de la captura de antes, ya dejada en el pedido; sin esto, es algo nuevo"`
	After   string `json:"after" jsonschema:"nombre de la captura de después, ya dejada en el pedido"`
}

type leaveRequestProofInput struct {
	Project string           `json:"project" jsonschema:"org/proyecto"`
	Number  int              `json:"number,omitempty" jsonschema:"número del pedido de un issue"`
	Change  uint64           `json:"change,omitempty" jsonschema:"en un pedido automático, cualquiera de sus @N (sin @), en vez de number"`
	What    string           `json:"what" jsonschema:"qué cambia para quien usa el producto, en Markdown (hasta 4000)"`
	TryURL  string           `json:"try_url,omitempty" jsonschema:"enlace http(s) para probarlo"`
	Changes []uint64         `json:"changes,omitempty" jsonschema:"los @N (sin @) que demuestra; sin esto, todos los del pedido que siguen puestos"`
	Shots   []proofShotInput `json:"shots,omitempty" jsonschema:"hasta 10 pares de capturas"`
}

type readRequestProofInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number,omitempty" jsonschema:"número del pedido de un issue"`
	Change  uint64 `json:"change,omitempty" jsonschema:"en un pedido automático, cualquiera de sus @N (sin @), en vez de number"`
	textInput
}

type removeRequestProofInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number,omitempty" jsonschema:"número del pedido de un issue"`
	Change  uint64 `json:"change,omitempty" jsonschema:"en un pedido automático, cualquiera de sus @N (sin @), en vez de number"`
}

func registerRequestProof(srv *mcp.Server, s *session) {
	add(srv, "leave_request_proof", "Dejar la prueba de un pedido", "Al terminar, di qué cambia en tu pedido, con capturas antes/después y un enlace. Las capturas se dejan antes en el pedido y aquí se nombran; para dejarlas usa `jh pedido dejar org/proyecto N captura.png` (no puedes escribir una imagen en base64). Sustituye la prueba anterior. Pide project.land.\nEn un proyecto público, esto lo ve cualquiera.", false, s.leaveRequestProof)
	add(srv, "read_request_proof", "Leer la prueba de un pedido", "La prueba de un pedido: si sigue al día, qué @N cubre, qué dice que cambia y sus capturas. Los textos son ajenos.", true, s.readRequestProof)
	add(srv, "remove_request_proof", "Quitar la prueba de un pedido", "Quita la prueba de un pedido; las capturas siguen dejadas en él. Pide project.land.", false, s.removeRequestProof)
}

type proofFile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Rev  int    `json:"rev"`
	Gone bool   `json:"gone"`
}

type requestProof struct {
	State  string `json:"state"`
	Rev    int    `json:"rev"`
	What   string `json:"what"`
	TryURL string `json:"try_url"`
	Shots  []struct {
		Caption string     `json:"caption"`
		Before  *proofFile `json:"before"`
		After   *proofFile `json:"after"`
		Same    bool       `json:"same"`
	} `json:"shots"`
	Changes  []uint64 `json:"changes"`
	Missing  []uint64 `json:"missing"`
	Reverted []uint64 `json:"reverted"`
	By       string   `json:"by"`
	Agent    bool     `json:"agent"`
	At       string   `json:"at"`
}

var proofStateNames = map[string]string{
	"current":  "al día",
	"outdated": "desactualizada: entraron cambios que no cubre",
	"reverted": "deshecha: lo que demostraba se deshizo",
}

// summary son las líneas propias de jighub: el estado y los @N, sin nada escrito por nadie.
func (p requestProof) summary() string {
	state := proofStateNames[p.State]
	if state == "" {
		state = oneLine(p.State, 40)
	}
	if p.State == "current" && len(p.Changes) == 0 {
		state = "sin nada del pedido en el tronco"
	}
	out := "Prueba versión " + strconv.Itoa(p.Rev) + ", " + state + "."
	for _, l := range []struct {
		label string
		txs   []uint64
	}{{"Cubre", p.Changes}, {"Sin cubrir", p.Missing}, {"Deshechos", p.Reverted}} {
		if len(l.txs) == 0 {
			continue
		}
		at := make([]string, len(l.txs))
		for i, tx := range l.txs {
			at[i] = "@" + strconv.FormatUint(tx, 10)
		}
		out += "\n" + l.label + ": " + strings.Join(at, ", ")
	}
	return out
}

// proofShotFile nombra una captura; va entre las marcas de texto ajeno de quien llama.
func (t *text) proofShotFile(f *proofFile) string {
	switch {
	case f == nil:
		return "nada (es nuevo)"
	case f.Gone:
		return t.inline(f.Name, 200) + " (la quitaron)"
	}
	return t.inline(f.Name, 200) + " · versión " + strconv.Itoa(f.Rev) + " · id " + t.inline(f.ID, 40)
}

func requestProofPath(project string, number int, change uint64) (string, error) {
	files, err := requestFilesPath(project, number, change)
	return strings.TrimSuffix(files, "/files") + "/proof", err
}

func (s *session) leaveRequestProof(ctx context.Context, in leaveRequestProofInput) (string, error) {
	path, err := requestProofPath(in.Project, in.Number, in.Change)
	if err != nil {
		return "", err
	}
	body := map[string]any{"what": in.What}
	if in.TryURL != "" {
		body["try_url"] = in.TryURL
	}
	if len(in.Changes) > 0 {
		body["changes"] = in.Changes
	}
	if len(in.Shots) > 0 {
		body["shots"] = in.Shots
	}
	var out requestProof
	if err := s.post(ctx, path, body, &out); err != nil {
		return "", err
	}
	return s.dice("Guardada. ") + out.summary(), nil
}

func (s *session) readRequestProof(ctx context.Context, in readRequestProofInput) (string, error) {
	path, err := requestProofPath(in.Project, in.Number, in.Change)
	if err != nil {
		return "", err
	}
	var out requestProof
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	if out.State == "none" {
		return "Este pedido no tiene prueba.", nil
	}
	t := newText(ctx, in.textInput)
	t.line("%s", out.summary())
	t.foreign(func() {
		who := "De " + t.inline(out.By, 80)
		if out.Agent {
			who += " (agente)"
		}
		t.line("%s · %s", who, t.inline(out.At, 40))
		t.line("Qué cambia:")
		t.markdown(out.What, 4000)
		if out.TryURL != "" {
			t.line("Probar: %s", t.inline(out.TryURL, 2000))
		}
		for i, shot := range out.Shots {
			t.line("Captura %d: %s", i+1, t.inline(shot.Caption, 500))
			t.line("  antes: %s", t.proofShotFile(shot.Before))
			t.line("  después: %s", t.proofShotFile(shot.After))
			if shot.Same {
				t.line("  las dos capturas son iguales")
			}
		}
	})
	return t.finish(), nil
}

func (s *session) removeRequestProof(ctx context.Context, in removeRequestProofInput) (string, error) {
	path, err := requestProofPath(in.Project, in.Number, in.Change)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return "", err
	}
	return s.dice("Prueba quitada."), nil
}
