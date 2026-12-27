package mcpsrv

// Las claves y contraseñas que jighub encontró en el código de un proyecto (GET …/secrets) y el encendido de la revisión,
// que viene apagada. Marcarlas y cambiar la retención lo hace una persona (la API se lo niega a un agente); encender y apagar la búsqueda, también un agente con los ajustes del proyecto. Ninguna respuesta
// lleva el valor de una clave.

import (
	"context"
	"net/http"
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
	add(srv, "set_secret_scanning", "Revisión de claves", "Enseña o cambia si el proyecto busca claves en lo que entra y en su historia (viene apagado) y si retiene lo que entra por jighub con una. Encender y apagar la búsqueda (detect) pide project.settings y lo puede hacer un agente; hold lo cambia una persona. Cambia algo solo si te lo pidieron.", false, s.setSecretScanning)
}

type secretScanningInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Detect  *bool  `json:"detect,omitempty" jsonschema:"buscar claves y avisar; vacío no lo cambia"`
	Hold    *bool  `json:"hold,omitempty" jsonschema:"retener lo que entra por jighub con una clave (enciende detect); solo una persona; vacío no lo cambia"`
}

func (s *session) setSecretScanning(ctx context.Context, in secretScanningInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path += "/secrets/settings"
	body := map[string]any{}
	if in.Detect != nil {
		body["detect"] = *in.Detect
	}
	if in.Hold != nil {
		body["hold"] = *in.Hold
	}
	var v struct {
		Detect bool `json:"detect"`
		Hold   bool `json:"hold"`
	}
	if len(body) == 0 {
		err = s.get(ctx, path, &v)
	} else {
		err = s.call(ctx, http.MethodPut, path, body, &v)
	}
	if err != nil {
		return "", err
	}
	on := map[bool]string{true: "encendido", false: "apagado"}
	t := newText(ctx, textInput{})
	t.line(s.dice("Buscar claves: %s. Retener lo que las traiga: %s."), on[v.Detect], on[v.Hold])
	return t.finish(), nil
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
		if err := s.get(ctx, base+"/settings", &set); err != nil {
			t.line("No se pudo mirar si la revisión de claves está encendida en este proyecto: que no salga ninguna no quiere decir que no las haya.")
		} else if !set.Detect {
			t.line("La revisión de claves está apagada en este proyecto (viene así): que no salga ninguna no dice nada. La enciende quien tenga los ajustes del proyecto, persona o agente (set_secret_scanning con detect, o en la web).")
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
