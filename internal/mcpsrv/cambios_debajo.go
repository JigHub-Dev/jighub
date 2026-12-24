package mcpsrv

// Qué entró desde un @N en lo que uno vigila (GET …/changed). Todo lo decide /api/v1.

import (
	"context"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/firmado"
)

type changesSinceInput struct {
	Project     string   `json:"project" jsonschema:"org/proyecto"`
	Since       uint64   `json:"since" jsonschema:"el @N desde el que preguntas: tu base, o el «sigue con» de la respuesta anterior"`
	Paths       []string `json:"paths,omitempty" jsonschema:"archivos, carpetas/ o archivo:10-40 (líneas en since); sin paths ni symbols, todo"`
	Symbols     []string `json:"symbols,omitempty" jsonschema:"Nombre, archivo#Nombre o archivo#Tipo.Método: se siguen las líneas que ocupaba en since"`
	Trunk       string   `json:"trunk,omitempty" jsonschema:"otro tronco; sin decirlo, principal"`
	ExceptAgent string   `json:"except_agent,omitempty" jsonschema:"tu nombre de agente en jig, para que tus cambios no cuenten"`
	WaitSeconds int      `json:"wait_seconds,omitempty" jsonschema:"hasta 30: aguarda dentro de la llamada a que entre algo de lo vigilado"`
	Limit       int      `json:"limit,omitempty" jsonschema:"cuántos cambios como mucho (50 si no dices)"`
	textInput
}

type underAnswer struct {
	Since   uint64 `json:"since"`
	Tip     uint64 `json:"tip"`
	Next    uint64 `json:"next"`
	Verdict string `json:"verdict"`
	Changes []struct {
		Tx        uint64  `json:"tx"`
		Kind      string  `json:"kind"`
		Agent     string  `json:"agent"`
		Human     *string `json:"human"`
		Motive    string  `json:"motive"`
		MoreFiles int     `json:"more_files"`
		firmado.Otros
		Files []struct {
			Path    string   `json:"path"`
			Op      string   `json:"op"`
			Lines   string   `json:"lines"`
			Symbols []string `json:"symbols"`
		} `json:"files"`
	} `json:"changes"`
	Total      int               `json:"total"`
	More       bool              `json:"more"`
	Incomplete bool              `json:"incomplete"`
	Unlisted   []uint64          `json:"unlisted"`
	Unresolved []string          `json:"unresolved"`
	LinesNow   map[string]string `json:"lines_now"`
}

var underSays = map[string]string{
	"clear":       "nada de lo que vigilas cambió",
	"other_lines": "cambiaron esos archivos, lejos de tus líneas",
	"same_file":   "cambiaron archivos que vigilas",
	"unknown":     "no se puede asegurar que no choques: míralo",
	"near_lines":  "cambiaron líneas pegadas a las tuyas: al unir puede chocar",
	"same_lines":  "cambiaron TUS líneas",
}

var underLines = map[string]string{"apart": " (lejos de tus líneas)", "near": " (pegado a tus líneas)", "same": " (TUS LÍNEAS)", "unknown": " (no se sabe si tus líneas)"}

// underSay es la frase del veredicto con su código al lado, que es lo que un agente compara; uno desconocido sale como llegó.
func underSay(verdict string) string {
	if says := underSays[verdict]; says != "" {
		return says + " [" + verdict + "]"
	}
	return verdict
}

// underText escribe la respuesta de …/changed; lo que escribieron otros va entre las marcas de texto ajeno.
func underText(t *text, d underAnswer) {
	at := func(n uint64) string { return "@" + strconv.FormatUint(n, 10) }
	t.line("Desde %s hasta %s: %s.", at(d.Since), at(d.Tip), underSay(d.Verdict))
	if len(d.Changes) > 0 || len(d.Unresolved) > 0 {
		t.open()
		for _, c := range d.Changes {
			who := t.path(c.Junto(c.Agent))
			if c.Human != nil && *c.Human != "" && *c.Human != c.Agent {
				who += " (" + t.inline(*c.Human, 80) + ")"
			}
			kind := ""
			if c.Kind == "revert" {
				kind = " [reversión]"
			}
			t.line("%s%s %s: %s", at(c.Tx), kind, who, t.inline(c.Motive, changeLine))
			for _, f := range c.Files {
				names := ""
				if len(f.Symbols) > 0 {
					names = " " + t.inline(strings.Join(f.Symbols, ", "), 200)
				}
				t.line("  %s %s%s%s", f.Op, t.path(f.Path), underLines[f.Lines], names)
			}
			if c.MoreFiles > 0 {
				t.line("  y %d archivo(s) más", c.MoreFiles)
			}
		}
		for _, s := range d.Unresolved {
			t.line("Símbolo sin encontrar en %s: %s (da archivo#Nombre)", at(d.Since), t.inline(s, 200))
		}
		t.close()
	}
	for _, f := range slices.Sorted(maps.Keys(d.LinesNow)) {
		if len(d.Changes) > 0 {
			t.line("Tus líneas en %s quedan ahora en %s:%s.", at(d.Tip), t.path(f), d.LinesNow[f])
		}
	}
	if d.More {
		t.line("Van %d de %d cambios: sube limit o sigue desde el último.", len(d.Changes), d.Total)
	}
	if d.Incomplete {
		t.line("Quedó algo sin mirar (demasiado desde %s).", at(d.Since))
	}
	for _, n := range d.Unlisted {
		t.line("%s tocó más de 1000 archivos: no se sabe si alguno es de los tuyos.", at(n))
	}
	t.line("Para seguir: since=%d.", d.Next)
}

func (s *session) changesSince(ctx context.Context, in changesSinceInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{"since": {strconv.FormatUint(in.Since, 10)}}
	for _, p := range in.Paths {
		q.Add("path", p)
	}
	for _, p := range in.Symbols {
		q.Add("symbol", p)
	}
	if in.Trunk != "" {
		q.Set("trunk", in.Trunk)
	}
	if in.ExceptAgent != "" {
		q.Set("except_agent", in.ExceptAgent)
	}
	if in.WaitSeconds > 0 {
		q.Set("wait", strconv.Itoa(in.WaitSeconds))
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	var d underAnswer
	if err := s.get(ctx, base+"/changed?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	underText(t, d)
	return t.finish(), nil
}
