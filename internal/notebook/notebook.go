// Package notebook lee notebooks de Jupyter (nbformat 4) para mostrarlos sin ejecutar nada: texto, imágenes validadas y
// errores sin códigos de color. El HTML de las salidas no se interpreta: solo se avisa de que existe.
package notebook

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"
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
)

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
	Attachments map[string]string // nombre → data: URI de imágenes pegadas en una celda markdown
}

// Output es una salida de una celda de código.
type Output struct {
	Kind      string
	Stream    string // stdout | stderr (solo texto de stream)
	Text      string
	Mime      string // de la imagen
	B64       string // imagen en base64 estándar, ya validada
	Name      string // error: nombre de la excepción
	Value     string // error: mensaje
	Exec      int    // execute_result: número de ejecución
	Note      string // «recortada», «no se muestra HTML»…
	Truncated bool
}

// DataURI devuelve la imagen como data: URI.
func (o Output) DataURI() string { return "data:" + o.Mime + ";base64," + o.B64 }

var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|\x1b[@-Z\\\\-_]")

// StripANSI quita los códigos de color y de control de terminal.
func StripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

type rawNB struct {
	Cells    []rawCell       `json:"cells"`
	Metadata json.RawMessage `json:"metadata"`
	Format   *int            `json:"nbformat"`
	Minor    int             `json:"nbformat_minor"`
}

type rawCell struct {
	Type        string                          `json:"cell_type"`
	Source      multiline                       `json:"source"`
	Exec        *int                            `json:"execution_count"`
	Outputs     []rawOutput                     `json:"outputs"`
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
	Traceback []string             `json:"traceback"`
}

// multiline es el texto de nbformat: una cadena o una lista de cadenas que se concatenan.
type multiline string

func (m *multiline) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if len(b) > 0 && b[0] == '[' {
		var parts []string
		if err := json.Unmarshal(b, &parts); err != nil {
			return err
		}
		*m = multiline(strings.Join(parts, ""))
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*m = multiline(s)
	return nil
}

// Parse lee un notebook. Un archivo que no es JSON, o que no es nbformat 4, es un error con un texto para mostrar.
func Parse(data []byte) (*Notebook, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var raw rawNB
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("no es JSON válido: %v", err)
	}
	if raw.Format == nil {
		return nil, fmt.Errorf("falta nbformat: no parece un notebook de Jupyter")
	}
	if *raw.Format < 4 {
		return nil, fmt.Errorf("nbformat %d: solo se leen los notebooks de la versión 4 en adelante", *raw.Format)
	}
	nb := &Notebook{Version: fmt.Sprintf("%d.%d", *raw.Format, raw.Minor), Total: len(raw.Cells), Lang: language(raw.Metadata)}
	images := 0
	for i, rc := range raw.Cells {
		if i >= MaxCells {
			break
		}
		c := Cell{Type: rc.Type, Source: string(rc.Source)}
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
		for _, ro := range rc.Outputs {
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
			o.Note = "Salida recortada a los primeros 200 KB."
		}
		return o, o.Text != ""
	case "error":
		o := Output{Kind: OutError, Name: ro.EName, Value: ro.EValue}
		tb := StripANSI(strings.Join(ro.Traceback, "\n"))
		o.Text, o.Truncated = clip(tb)
		if o.Truncated {
			o.Note = "Traceback recortado a los primeros 200 KB."
		}
		o.Value = StripANSI(o.Value)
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
					return Output{Kind: OutOmit, Exec: exec, Note: "Imagen omitida: es inválida o demasiado grande."}, true
				}
				return Output{Kind: OutImage, Mime: m, B64: b64, Exec: exec}, true
			}
		}
		if v, ok := ro.Data["text/plain"]; ok {
			o := Output{Kind: OutText, Exec: exec}
			o.Text, o.Truncated = clip(StripANSI(string(v)))
			if o.Truncated {
				o.Note = "Salida recortada a los primeros 200 KB."
			}
			if _, html := ro.Data["text/html"]; html {
				o.Note = strings.TrimSpace(o.Note + " También trae HTML, que no se muestra.")
			}
			return o, true
		}
		if len(ro.Data) > 0 {
			return Output{Kind: OutHTML, Exec: exec, Note: "Esta salida es HTML u otro formato que no se muestra."}, true
		}
	}
	return Output{}, false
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
	s = s[:MaxText]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s, true
}
