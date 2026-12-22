package issues

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"jighub/internal/conv"
)

// Plantillas con formulario: `.jighub/ISSUE_TEMPLATE/<nombre>.yml`. Al abrir el issue, la página pinta un campo por cada
// elemento de `body` y, al enviar, compone el cuerpo markdown (ver Compose). Ejemplo:
//
//	name: Algo no funciona
//	about: Cuenta qué hiciste, qué esperabas y qué pasó.
//	title: "[fallo] "        # prefijo del título
//	kind: issue              # issue | pregunta | idea
//	labels: [bug]            # las pone la plantilla, las elija quien las elija
//	assignees: [robot]       # idem; solo se asignan los que existen
//	body:
//	  - type: textarea       # input | textarea | dropdown | checkboxes | markdown
//	    id: que-paso
//	    label: Qué pasó
//	    required: true

// Tipos de campo de un formulario.
const (
	FieldInput      = "input"
	FieldTextarea   = "textarea"
	FieldDropdown   = "dropdown"
	FieldCheckboxes = "checkboxes"
	FieldMarkdown   = "markdown"
)

var fieldTypes = []string{FieldInput, FieldTextarea, FieldDropdown, FieldCheckboxes, FieldMarkdown}

// Topes de una respuesta.
const (
	maxInputRunes    = 500
	maxTextareaRunes = 20000
	maxFields        = 40
	maxOptions       = 60
)

// EmptyAnswer es lo que se escribe en el cuerpo cuando un campo no requerido queda vacío.
const EmptyAnswer = "_Sin respuesta_"

var fieldID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// Field es un elemento del formulario de una plantilla.
type Field struct {
	Type        string
	ID          string // vacío solo en `markdown`
	Label       string
	Description string
	Placeholder string
	Text        string // `markdown`: el texto informativo
	Required    bool
	Options     []string // dropdown y checkboxes
	Multiple    bool     // dropdown: se pueden elegir varias
}

// Answerable dice si el campo recibe una respuesta (todos menos el texto informativo).
func (f Field) Answerable() bool { return f.Type != FieldMarkdown }

type rawTemplate struct {
	Name      string     `yaml:"name"`
	About     string     `yaml:"about"`
	Title     string     `yaml:"title"`
	Kind      string     `yaml:"kind"`
	Labels    []string   `yaml:"labels"`
	Assignees []string   `yaml:"assignees"`
	Body      []rawField `yaml:"body"`
}

type rawField struct {
	Type        string   `yaml:"type"`
	ID          string   `yaml:"id"`
	Label       string   `yaml:"label"`
	Description string   `yaml:"description"`
	Placeholder string   `yaml:"placeholder"`
	Value       string   `yaml:"value"`
	Required    bool     `yaml:"required"`
	Options     []string `yaml:"options"`
	Multiple    bool     `yaml:"multiple"`
}

// ParseForm lee una plantilla con formulario. Si el archivo no vale, devuelve los problemas en español, uno por línea
// de texto, para mostrarlos a quien mantiene el proyecto; la plantilla no se ofrece.
func ParseForm(slug string, src []byte) (Template, []string) {
	var raw rawTemplate
	dec := yaml.NewDecoder(bytes.NewReader(src))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return Template{}, []string{"el archivo está vacío"}
		}
		return Template{}, yamlProblems(err)
	}
	var probs []string
	bad := func(format string, a ...any) { probs = append(probs, fmt.Sprintf(format, a...)) }

	t := Template{Slug: slug, Name: strings.TrimSpace(raw.Name), About: strings.TrimSpace(raw.About), Title: raw.Title,
		Kind: strings.ToLower(strings.TrimSpace(raw.Kind)), Form: true}
	if t.Name == "" {
		bad("falta `name`, el nombre que se ve al elegir la plantilla")
	}
	if t.Kind == "" {
		t.Kind = "issue"
	}
	if !has(Kinds, t.Kind) {
		bad("`kind` es «%s»; debe ser issue, pregunta o idea", raw.Kind)
	}
	t.Labels = cleanList(raw.Labels)
	t.Assignees = cleanList(raw.Assignees)

	if len(raw.Body) == 0 {
		bad("falta `body`: la lista de campos del formulario")
	}
	if len(raw.Body) > maxFields {
		bad("`body` tiene %d campos; el máximo es %d", len(raw.Body), maxFields)
	}
	seen := map[string]bool{}
	answerable := 0
	for i, r := range raw.Body {
		at := fmt.Sprintf("campo %d de `body`", i+1)
		typ := strings.ToLower(strings.TrimSpace(r.Type))
		if typ == "" {
			bad("%s: falta `type` (%s)", at, strings.Join(fieldTypes, ", "))
			continue
		}
		if !has(fieldTypes, typ) {
			bad("%s: `type` «%s» no existe; usa %s", at, r.Type, strings.Join(fieldTypes, ", "))
			continue
		}
		f := Field{Type: typ, ID: strings.TrimSpace(r.ID), Label: oneLine(r.Label), Description: strings.TrimSpace(r.Description),
			Placeholder: r.Placeholder, Required: r.Required, Multiple: r.Multiple}
		if typ == FieldMarkdown {
			f.Text = strings.TrimSpace(r.Value)
			if f.Text == "" {
				bad("%s (markdown): falta `value`, el texto que se muestra", at)
			}
			if r.Required {
				bad("%s (markdown): `required` no tiene sentido en un texto informativo", at)
			}
			t.Fields = append(t.Fields, f)
			continue
		}
		answerable++
		if f.Label == "" {
			bad("%s (%s): falta `label`", at, typ)
		} else {
			at = fmt.Sprintf("campo «%s»", f.Label)
		}
		switch {
		case f.ID == "":
			bad("%s: falta `id` (letras, números, - y _)", at)
		case !fieldID.MatchString(f.ID):
			bad("%s: `id` «%s» no vale; usa solo letras, números, - y _ (hasta 40)", at, f.ID)
		case seen[f.ID]:
			bad("%s: el `id` «%s» está repetido", at, f.ID)
		default:
			seen[f.ID] = true
		}
		if r.Value != "" {
			bad("%s: `value` solo se usa en los campos markdown", at)
		}
		if typ == FieldDropdown || typ == FieldCheckboxes {
			f.Options = cleanList(r.Options)
			switch {
			case len(r.Options) == 0:
				bad("%s: faltan `options`", at)
			case len(f.Options) != len(r.Options):
				bad("%s: hay opciones vacías o repetidas en `options`", at)
			case len(f.Options) > maxOptions:
				bad("%s: hay %d opciones; el máximo es %d", at, len(f.Options), maxOptions)
			}
			if f.Placeholder != "" {
				bad("%s: `placeholder` no se usa en %s", at, typ)
			}
		} else if len(r.Options) > 0 {
			bad("%s: `options` solo vale en dropdown y checkboxes", at)
		}
		if r.Multiple && typ != FieldDropdown {
			bad("%s: `multiple` solo vale en dropdown (las casillas ya admiten varias)", at)
		}
		t.Fields = append(t.Fields, f)
	}
	if answerable == 0 && len(raw.Body) > 0 {
		bad("`body` necesita al menos un campo que se pueda responder, además del texto markdown")
	}
	if len(probs) > 0 {
		return Template{}, probs
	}
	return t, nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// cleanList quita blancos, vacíos y repetidos (sin distinguir mayúsculas).
func cleanList(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = oneLine(s)
		k := strings.ToLower(s)
		if s == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
	}
	return out
}

var (
	yamlLine    = regexp.MustCompile(`^(?:yaml: )?line (\d+): (.*)$`)
	yamlUnknown = regexp.MustCompile(`^field (\S+) not found in type .*$`)
	yamlCannot  = regexp.MustCompile("^cannot unmarshal !!(\\w+) `?(.*?)`? into (.*)$")
)

// yamlProblems traduce los errores del lector de YAML a frases con número de línea.
func yamlProblems(err error) []string {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	var out []string
	for _, line := range strings.Split(msg, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "unmarshal errors:" {
			continue
		}
		where := ""
		if m := yamlLine.FindStringSubmatch(line); m != nil {
			where, line = "línea "+m[1]+": ", m[2]
		}
		out = append(out, where+yamlText(line))
	}
	if len(out) == 0 {
		out = []string{"no es un YAML válido"}
	}
	return out
}

func yamlText(s string) string {
	if m := yamlUnknown.FindStringSubmatch(s); m != nil {
		return "«" + m[1] + "» no es un campo que conozca (revisa cómo está escrito)"
	}
	if m := yamlCannot.FindStringSubmatch(s); m != nil {
		want := map[string]string{"bool": "verdadero o falso (true o false)", "string": "un texto", "int": "un número",
			"[]string": "una lista", "[]issues.rawField": "una lista de campos", "struct": "un bloque de campos"}
		w := m[3]
		if x, ok := want[w]; ok {
			w = x
		}
		switch m[1] {
		case "seq":
			return "aquí hay una lista y se esperaba " + w
		case "map":
			return "aquí hay un bloque y se esperaba " + w
		}
		return fmt.Sprintf("«%s» no vale aquí; se esperaba %s", m[2], w)
	}
	switch {
	case strings.Contains(s, "found character that cannot start any token"):
		return "hay un carácter que YAML no admite; si es un tabulador, sangra con espacios"
	case strings.Contains(s, "did not find expected key"):
		return "la sangría no cuadra (cada nivel lleva dos espacios más) o falta un `:`"
	case strings.Contains(s, "mapping values are not allowed"):
		return "hay un `:` donde no toca; si es parte de un texto, ponlo entre comillas"
	case strings.Contains(s, "did not find expected '-' indicator"):
		return "falta un `-` al empezar un elemento de la lista"
	case strings.Contains(s, "did not find expected node content"), strings.Contains(s, "did not find expected ',' or ']'"):
		return "falta cerrar un corchete o una comilla"
	}
	return s
}

// Answers son las respuestas de un formulario: los valores enviados de cada campo, por su id.
type Answers map[string][]string

// Compose valida las respuestas y arma el cuerpo markdown del issue: una sección `### etiqueta` por campo. Los errores
// salen por id de campo; la clave "" es un error de todo el formulario (cuerpo demasiado largo).
//
//   - input: una línea. textarea: tal cual, con saltos normalizados.
//   - dropdown: la opción elegida (varias, separadas por coma).
//   - checkboxes: cada opción como `- [x]` o `- [ ]`, siempre en el orden de la plantilla.
//   - vacío y no requerido: EmptyAnswer. Los campos markdown no entran en el cuerpo.
func (t Template) Compose(a Answers) (string, map[string]string) {
	errs := map[string]string{}
	var sections []string
	for _, f := range t.Fields {
		if !f.Answerable() {
			continue
		}
		vals := a[f.ID]
		answer, msg := f.answer(vals)
		if msg != "" {
			errs[f.ID] = msg
			continue
		}
		sections = append(sections, "### "+f.Label+"\n\n"+answer)
	}
	if len(errs) > 0 {
		return "", errs
	}
	body := strings.Join(sections, "\n\n") + "\n"
	if len(body) > conv.MaxBody {
		errs[""] = "Las respuestas juntas son demasiado largas. Acórtalas o pásalas a un comentario."
		return "", errs
	}
	return body, nil
}

// answer valida los valores de un campo y devuelve su texto markdown, o un mensaje de error.
func (f Field) answer(vals []string) (string, string) {
	switch f.Type {
	case FieldInput:
		v := oneLine(strings.Join(vals, " "))
		if v == "" {
			return f.empty()
		}
		if utf8.RuneCountInString(v) > maxInputRunes {
			return "", fmt.Sprintf("Máximo %d caracteres.", maxInputRunes)
		}
		return v, ""
	case FieldTextarea:
		v := strings.TrimSpace(strings.ReplaceAll(strings.Join(vals, "\n"), "\r\n", "\n"))
		if v == "" {
			return f.empty()
		}
		if utf8.RuneCountInString(v) > maxTextareaRunes {
			return "", fmt.Sprintf("Máximo %d caracteres.", maxTextareaRunes)
		}
		return v, ""
	case FieldDropdown:
		var chosen []string
		for _, v := range vals {
			if v = strings.TrimSpace(v); v == "" {
				continue
			}
			if !has(f.Options, v) {
				return "", "Elige una de las opciones de la lista."
			}
			if !has(chosen, v) {
				chosen = append(chosen, v)
			}
		}
		if len(chosen) == 0 {
			return f.empty()
		}
		if len(chosen) > 1 && !f.Multiple {
			return "", "Elige solo una opción."
		}
		return strings.Join(chosen, ", "), ""
	case FieldCheckboxes:
		on := map[string]bool{}
		for _, v := range vals {
			if !has(f.Options, v) {
				return "", "Marca solo las casillas que ofrece el formulario."
			}
			on[v] = true
		}
		if f.Required && len(on) == 0 {
			if len(f.Options) == 1 {
				return "", "Marca la casilla para continuar."
			}
			return "", "Marca al menos una casilla."
		}
		lines := make([]string, 0, len(f.Options))
		for _, o := range f.Options {
			mark := " "
			if on[o] {
				mark = "x"
			}
			lines = append(lines, "- ["+mark+"] "+o)
		}
		return strings.Join(lines, "\n"), ""
	}
	return "", ""
}

func (f Field) empty() (string, string) {
	if f.Required {
		return "", "Este campo es obligatorio."
	}
	return EmptyAnswer, ""
}
