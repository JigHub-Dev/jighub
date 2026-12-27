// Package notebook lee notebooks de Jupyter (nbformat 4) para mostrarlos sin ejecutar nada: texto, imágenes validadas y
// errores sin códigos de color. El HTML de las salidas no se interpreta: solo se avisa de que existe.
package notebook

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const (
	// MaxText es el tope de texto de una salida; lo que pasa de él se recorta con aviso.
	MaxText = 200 << 10
	// MaxImage es el tope de una imagen ya decodificada.
	MaxImage = 2 << 20
	// MaxImagesTotal es el tope de imágenes de todo el notebook.
	MaxImagesTotal = 6 << 20
	// MaxCells es cuántas celdas se leen; las demás se cuentan.
	MaxCells = 400
	// MaxOutputs es cuántas salidas se leen de cada celda; las demás se cuentan.
	MaxOutputs = 100
)

// maxRich es el tope del markdown o las fórmulas de una salida para pintarlos; más largo, sale como texto.
const maxRich = 50 << 10

// Kinds de salida.
const (
	OutText  = "texto" // stream, execute_result, display_data de texto
	OutImage = "imagen"
	OutError = "error"
	OutHTML  = "html"    // solo había HTML u otro formato que no se muestra
	OutOmit  = "omitida" // imagen demasiado grande o inválida
)

// Notebook es un cuaderno ya leído.
type Notebook struct {
	Lang    string // lenguaje del kernel, en minúsculas («python»), vacío si no lo dice
	Version string // «4.5»
	Cells   []Cell
	Total   int // celdas del archivo; Cells puede tener menos
}

// Cell es una celda de markdown, de código o cruda.
type Cell struct {
	Type        string // markdown | code | raw
	Source      string
	Exec        int // número de ejecución; 0 si no tiene
	Outputs     []Output
	MoreOutputs int               // salidas que pasan de MaxOutputs
	Attachments map[string]string // nombre → data: URI de imágenes pegadas en una celda markdown
}

// Output es una salida de una celda de código.
type Output struct {
	Kind      string
	Stream    string // stdout | stderr (solo texto de stream)
	Text      string
	Rich      string // «markdown»: Text es markdown (o fórmulas) que la web puede pintar; quien no, lo enseña como está
	Mime      string // de la imagen
	B64       string // imagen en base64 estándar, ya validada
	Name      string // error: nombre de la excepción
	Value     string // error: mensaje
	Exec      int    // execute_result: número de ejecución
	Note      string // «recortada», «no se muestra HTML»…
	Truncated bool
	Table     *Table // la tabla del HTML de la salida (tabla.go); Text lleva lo mismo como texto
}

// DataURI devuelve la imagen como data: URI.
func (o Output) DataURI() string { return "data:" + o.Mime + ";base64," + o.B64 }

var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b[@-Z\\\\-_]")

// StripANSI quita los códigos de color y de control de terminal.
func StripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

type rawNB struct {
	Cells    rawCells        `json:"cells"`
	Metadata json.RawMessage `json:"metadata"`
	Format   *int            `json:"nbformat"`
	Minor    int             `json:"nbformat_minor"`
}

type rawCell struct {
	Type        string                          `json:"cell_type"`
	Source      multiline                       `json:"source"`
	Exec        *int                            `json:"execution_count"`
	Outputs     rawOutputs                      `json:"outputs"`
	Attachments map[string]map[string]multiline `json:"attachments"`
}

type rawOutput struct {
	Type      string               `json:"output_type"`
	Name      string               `json:"name"`
	Text      multiline            `json:"text"`
	Data      map[string]multiline `json:"data"`
	Exec      *int                 `json:"execution_count"`
	EName     string               `json:"ename"`
	EValue    string               `json:"evalue"`
	Traceback traceback            `json:"traceback"`
}

// Las listas de celdas y de salidas no se decodifican enteras: en 8 MiB caben millones de `{}`, y cada uno ocupa en memoria
// muchas veces lo que en el archivo. Se guardan las primeras y las demás solo se cuentan.
type rawCells struct {
	list  []rawCell
	total int
}

func (c *rawCells) UnmarshalJSON(b []byte) (err error) {
	c.list, c.total, err = firstOf[rawCell](b, MaxCells)
	return err
}

type rawOutputs struct {
	list  []rawOutput
	total int
}

func (o *rawOutputs) UnmarshalJSON(b []byte) (err error) {
	o.list, o.total, err = firstOf[rawOutput](b, MaxOutputs)
	return err
}

// firstOf decodifica los primeros limit elementos de una lista y cuenta todos.
func firstOf[T any](b []byte, limit int) (list []T, total int, err error) {
	var skip json.RawMessage // reutiliza su memoria de un elemento al siguiente
	err = each(b, func(dec *json.Decoder) error {
		total++
		if len(list) >= limit {
			return dec.Decode(&skip)
		}
		var v T
		if err := dec.Decode(&v); err != nil {
			return err
		}
		list = append(list, v)
		return nil
	})
	return list, total, err
}

// each recorre una lista JSON; item consume un elemento. `null` es una lista vacía.
func each(b []byte, item func(*json.Decoder) error) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	t, err := dec.Token()
	if err != nil || t == nil {
		return err
	}
	if t != json.Delim('[') {
		return errNotList
	}
	for dec.More() {
		if err := item(dec); err != nil {
			return err
		}
	}
	return nil
}

// joinStrings une una lista de cadenas sin guardarla como lista.
func joinStrings(b []byte, sep string) (string, error) {
	var out strings.Builder
	n := 0
	err := each(b, func(dec *json.Decoder) error {
		var s string
		if err := dec.Decode(&s); err != nil {
			return err
		}
		if n > 0 {
			out.WriteString(sep)
		}
		n++
		out.WriteString(s)
		return nil
	})
	return out.String(), err
}

// traceback es la lista de líneas de un error, ya unidas.
type traceback string

func (t *traceback) UnmarshalJSON(b []byte) error {
	s, err := joinStrings(b, "\n")
	*t = traceback(s)
	return err
}

// multiline es el texto de nbformat: una cadena o una lista de cadenas que se concatenan.
type multiline string

func (m *multiline) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if len(b) > 0 && b[0] == '[' {
		if s, err := joinStrings(b, ""); err == nil {
			*m = multiline(s)
			return nil
		}
	}
	var s string
	if len(b) > 0 && b[0] == '"' {
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
	} else {
		// `application/json` y los widgets traen un objeto o una lista, no texto: se guarda su JSON.
		s = string(b)
	}
	*m = multiline(s)
	return nil
}

var (
	es         = idioma.Con(context.Background(), "es")
	errNotList = idioma.NuevoError(textos.CodigoEditarEsperabaLista)
)

// readError es un motivo, con datos, por el que no se lee un notebook.
type readError struct{ say func(context.Context) string }

func (e *readError) Error() string { return e.say(es) }

// Message es lo que hay que enseñar de err en el idioma de ctx; err.Error() sigue en español.
func Message(ctx context.Context, err error) string {
	var re *readError
	if errors.As(err, &re) {
		return re.say(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

// NoteIn es un Output.Note en el idioma de ctx. Note va en español, que es lo que leen la API y jh.
func NoteIn(ctx context.Context, note string) string {
	also := textos.CodigoEditarNbTraeHTML
	if head, ok := strings.CutSuffix(note, " "+also.En(idioma.ES)); ok {
		return NoteIn(ctx, head) + " " + also.T(ctx)
	}
	for _, t := range []idioma.Texto{also, textos.CodigoEditarNbSalida, textos.CodigoEditarNbError, textos.CodigoEditarNbImagen, textos.CodigoEditarNbEsHTML} {
		if note == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	return note
}

// Parse lee un notebook. Un archivo que no es JSON, o que no es nbformat 4, es un error con un texto para mostrar (Message).
func Parse(data []byte) (*Notebook, error) {
	return ajeno.Analizar(context.Background(), "notebook", len(data), ajeno.Tope, ajeno.Plazo, func() (*Notebook, error) { return parseHere(data) })
}

func parseHere(data []byte) (*Notebook, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var raw rawNB
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, &readError{func(ctx context.Context) string { return textos.CodigoEditarNoJSON.T(ctx, Message(ctx, err)) }}
	}
	if raw.Format == nil {
		return nil, idioma.NuevoError(textos.CodigoEditarFaltaNbformat)
	}
	if *raw.Format < 4 {
		format := *raw.Format
		return nil, &readError{func(ctx context.Context) string { return textos.CodigoEditarNbformatViejo.T(ctx, format) }}
	}
	nb := &Notebook{Version: fmt.Sprintf("%d.%d", *raw.Format, raw.Minor), Total: raw.Cells.total, Lang: language(raw.Metadata)}
	images := 0
	for _, rc := range raw.Cells.list {
		c := Cell{Type: rc.Type, Source: string(rc.Source), MoreOutputs: rc.Outputs.total - len(rc.Outputs.list)}
		if rc.Exec != nil {
			c.Exec = *rc.Exec
		}
		if rc.Type == "markdown" && len(rc.Attachments) > 0 {
			c.Attachments = map[string]string{}
			for name, mimes := range rc.Attachments {
				for mime, v := range mimes {
					if mime != "image/png" && mime != "image/jpeg" && mime != "image/gif" {
						continue
					}
					if m, b64, ok := checkImage(mime, string(v), &images); ok {
						c.Attachments[name] = "data:" + m + ";base64," + b64
						break
					}
				}
			}
		}
		for _, ro := range rc.Outputs.list {
			if o, ok := output(ro, &images); ok {
				c.Outputs = append(c.Outputs, o)
			}
		}
		nb.Cells = append(nb.Cells, c)
	}
	return nb, nil
}

func language(meta json.RawMessage) string {
	var m struct {
		LanguageInfo struct {
			Name string `json:"name"`
		} `json:"language_info"`
		Kernelspec struct {
			Language string `json:"language"`
			Name     string `json:"name"`
		} `json:"kernelspec"`
	}
	_ = json.Unmarshal(meta, &m)
	for _, s := range []string{m.LanguageInfo.Name, m.Kernelspec.Language, m.Kernelspec.Name} {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			return s
		}
	}
	return ""
}

func output(ro rawOutput, images *int) (Output, bool) {
	switch ro.Type {
	case "stream":
		o := Output{Kind: OutText, Stream: ro.Name}
		o.Text, o.Truncated = clip(StripANSI(string(ro.Text)))
		if o.Truncated {
			o.Note = textos.CodigoEditarNbSalida.En(idioma.ES)
		}
		return o, o.Text != ""
	case "error":
		o := Output{Kind: OutError}
		var cutName, cutValue, cutText bool
		o.Name, cutName = clip(ro.EName)
		o.Value, cutValue = clip(StripANSI(ro.EValue))
		o.Text, cutText = clip(StripANSI(string(ro.Traceback)))
		if o.Truncated = cutName || cutValue || cutText; o.Truncated {
			o.Note = textos.CodigoEditarNbError.En(idioma.ES)
		}
		return o, true
	case "execute_result", "display_data", "update_display_data":
		exec := 0
		if ro.Exec != nil {
			exec = *ro.Exec
		}
		for _, mime := range []string{"image/png", "image/jpeg", "image/gif"} {
			if v, ok := ro.Data[mime]; ok {
				m, b64, ok := checkImage(mime, string(v), images)
				if !ok {
					return Output{Kind: OutOmit, Exec: exec, Note: textos.CodigoEditarNbImagen.En(idioma.ES)}, true
				}
				return Output{Kind: OutImage, Mime: m, B64: b64, Exec: exec}, true
			}
		}
		// Un SVG va en un <img>: ahí no ejecuta nada ni pide nada de fuera.
		if v, ok := ro.Data["image/svg+xml"]; ok {
			if b64, ok := checkSVG(string(v), images); ok {
				return Output{Kind: OutImage, Mime: "image/svg+xml", B64: b64, Exec: exec}, true
			}
		}
		if o, ok := richOutput(ro.Data); ok {
			o.Exec = exec
			return o, true
		}
		table := htmlTable(string(ro.Data["text/html"]))
		if v, ok := ro.Data["text/plain"]; ok {
			o := Output{Kind: OutText, Exec: exec, Table: table}
			o.Text, o.Truncated = clip(StripANSI(string(v)))
			if o.Truncated {
				o.Note = textos.CodigoEditarNbSalida.En(idioma.ES)
			}
			if _, html := ro.Data["text/html"]; html && table == nil {
				o.Note = strings.TrimSpace(o.Note + " " + textos.CodigoEditarNbTraeHTML.En(idioma.ES))
			}
			return o, true
		}
		if table != nil {
			o := Output{Kind: OutText, Exec: exec, Table: table}
			o.Text, o.Truncated = clip(table.Plain())
			return o, true
		}
		if len(ro.Data) > 0 {
			return Output{Kind: OutHTML, Exec: exec, Note: textos.CodigoEditarNbEsHTML.En(idioma.ES)}, true
		}
	}
	return Output{}, false
}

// richOutput elige, antes que el texto plano, el markdown, las fórmulas o el JSON de una salida: el texto plano que los
// acompaña suele ser solo «<IPython.core.display.Markdown object>».
func richOutput(data map[string]multiline) (Output, bool) {
	if v, ok := data["text/markdown"]; ok && v != "" && len(v) <= maxRich {
		return Output{Kind: OutText, Rich: "markdown", Text: string(v)}, true
	}
	if v, ok := data["text/latex"]; ok && len(v) <= maxRich {
		if s := strings.TrimSpace(string(v)); s != "" {
			if !strings.HasPrefix(s, "$") {
				s = "$$\n" + s + "\n$$"
			}
			return Output{Kind: OutText, Rich: "markdown", Text: s}, true
		}
	}
	if v, ok := data["application/json"]; ok && len(v) <= MaxText {
		var b bytes.Buffer
		if json.Indent(&b, []byte(v), "", "  ") == nil {
			o := Output{Kind: OutText}
			o.Text, o.Truncated = clip(b.String())
			if o.Truncated {
				o.Note = textos.CodigoEditarNbSalida.En(idioma.ES)
			}
			return o, true
		}
	}
	return Output{}, false
}

// checkSVG mira que sea un SVG y que quepa en los topes de las imágenes.
func checkSVG(s string, total *int) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) == 0 || len(s) > MaxImage || *total+len(s) > MaxImagesTotal || s[0] != '<' || !strings.Contains(s[:min(len(s), 4096)], "<svg") {
		return "", false
	}
	*total += len(s)
	return base64.StdEncoding.EncodeToString([]byte(s)), true
}

// checkImage valida el base64 y el tipo real de la imagen: no se confía en lo que dice el notebook.
func checkImage(mime, b64 string, total *int) (string, string, bool) {
	b64 = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, b64)
	if len(b64) > MaxImage*4/3+8 {
		return "", "", false
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) == 0 || len(raw) > MaxImage || *total+len(raw) > MaxImagesTotal {
		return "", "", false
	}
	got := http.DetectContentType(raw)
	if got != "image/png" && got != "image/jpeg" && got != "image/gif" {
		return "", "", false
	}
	*total += len(raw)
	return got, base64.StdEncoding.EncodeToString(raw), true
}

// clip recorta a MaxText sin partir un carácter UTF-8.
func clip(s string) (string, bool) {
	if len(s) <= MaxText {
		return s, false
	}
	// Lo que no es texto en un campo de texto se guarda como su JSON, con los bytes que traiga: lo que no sea UTF-8 se quita de
	// una pasada (ir quitando del final hasta que valga cuesta el cuadrado).
	return strings.ToValidUTF8(s[:MaxText], ""), true
}
