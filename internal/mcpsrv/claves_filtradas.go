package mcpsrv

// Las claves y contraseñas que jighub encontró en el código de un proyecto (GET …/secrets). Solo lectura: marcarlas y cambiar
// los ajustes lo hace una persona. Ninguna respuesta lleva el valor de una clave.

import (
	"context"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type leakedSecretsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	State   string `json:"state,omitempty" jsonschema:"open (por defecto), rotated, false_positive o all"`
	Path    string `json:"path,omitempty" jsonschema:"solo ese archivo"`
	Change  uint64 `json:"change,omitempty" jsonschema:"solo las que trajo ese @N"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type leakedSecret struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Tx     uint64 `json:"tx"`
	Agent  string `json:"agent"`
	Human  string `json:"human"`
	State  string `json:"state"`
	Held   bool   `json:"held"`
	Advice string `json:"advice"`
	URL    string `json:"url"`
}

var secretStates = map[string]string{"open": "abierta", "rotated": "rotada", "false_positive": "marcada como falsa"}

func registerLeakedSecrets(srv *mcp.Server, s *session) {
	add(srv, "leaked_secrets", "Claves filtradas", "Claves y contraseñas halladas en el código de un proyecto y su historia: tipo, archivo, línea, @N y qué hacer; nunca el valor. Pide poder entrar cambios. Marcarlas lo hace una persona.", true, s.leakedSecrets)
}

func (s *session) leakedSecrets(ctx context.Context, in leakedSecretsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/secrets"
	q := url.Values{"limit": {"30"}}
	switch in.State {
	case "":
		q.Set("state", "open")
	case "all":
	default:
		q.Set("state", in.State)
	}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	if in.Change > 0 {
		q.Set("tx", strconv.FormatUint(in.Change, 10))
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var found page[leakedSecret]
	if err := s.get(ctx, base+"?"+q.Encode(), &found); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(found.Data) == 0 {
		t.line("Ninguna clave que cumpla eso.")
		var set struct {
			Detect bool `json:"detect"`
		}
		if err := s.get(ctx, base+"/settings", &set); err == nil && !set.Detect {
			t.line("La búsqueda de claves está apagada en este proyecto: que no salga ninguna no dice nada. Encenderla es de una persona.")
		}
		return t.finish(), nil
	}
	t.open()
	for _, f := range found.Data {
		where := "sin entrar (el proyecto retuvo el cambio)"
		if f.Tx > 0 {
			where = "desde @" + strconv.FormatUint(f.Tx, 10)
		}
		state := secretStates[f.State]
		if state == "" {
			state = f.State
		}
		t.line("- %s en %s:%d · %s · %s · hallazgo %s", t.inline(f.Label, 80), t.path(f.Path), f.Line, where, t.inline(state, 30), t.inline(f.ID, 40))
		if f.Agent != "" || f.Human != "" {
			t.line("  la escribió %s (responde %s)", orDash(t.inline(f.Agent, 80)), orDash(t.inline(f.Human, 80)))
		}
		if f.State == "open" {
			t.line("  qué hacer: %s", t.inline(f.Advice, 400))
		}
		if f.URL != "" {
			t.line("  %s", t.inline(f.URL, 300))
		}
	}
	t.close()
	t.line("Quitarla del archivo no la borra de la historia: hay que rotarla donde se usa. Rotarla y marcarla (rotada o falsa) lo hace una persona que mantenga el proyecto, en %s/claves; pídelo con ask_question. Quedó cerrada cuando deja de salir con state=open.", s.projectPage(in.Project))
	depMore(t, found.Next)
	return t.finish(), nil
}
