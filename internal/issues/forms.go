package issues

import (
	"bytes"
	"context"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"jighub/internal/ajeno"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/textos"
	"jighub/internal/yamlguard"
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
//	    value: "1. "         # input, textarea y dropdown: lo que el campo trae puesto
//	    required: true
//	  - type: checkboxes
//	    id: acepto
//	    label: Antes de enviar
//	    options:
//	      - Busqué un issue igual                  # una opción es un texto…
//	      - label: Leí las normas                  # …o `label` con `required`: esa hay que marcarla
//	        required: true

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
	namedRunes       = 80 // lo que de una opción obligatoria se repite en su error
	namedOptions     = 3  // y cuántas se nombran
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
	Value       string // input, textarea y dropdown: lo que el campo trae puesto
	Required    bool
	Options     []string // dropdown y checkboxes
	Multiple    bool     // dropdown: se pueden elegir varias
	// RequiredOptions son las casillas que hay que marcar una a una, en el orden de Options.
	RequiredOptions []string
}

// OptionRequired dice si esa casilla es de las que hay que marcar.
func (f Field) OptionRequired(o string) bool { return has(f.RequiredOptions, o) }

// Answerable dice si el campo recibe una respuesta (todos menos el texto informativo).
func (f Field) Answerable() bool { return f.Type != FieldMarkdown }

type rawTemplate struct {
	Name      string     `yaml:"name"`
	About     string     `yaml:"about"`
	Title     string     `yaml:"title"`
	Kind      string     `yaml:"kind"`
	Type      string     `yaml:"type"` // tipo de issue; si la organización no lo tiene, no se pone
	Labels    []string   `yaml:"labels"`
	Assignees []string   `yaml:"assignees"`
	Body      []rawField `yaml:"body"`
}

type rawField struct {
	Type        string      `yaml:"type"`
	ID          string      `yaml:"id"`
	Label       string      `yaml:"label"`
	Description string      `yaml:"description"`
	Placeholder string      `yaml:"placeholder"`
	Value       string      `yaml:"value"`
	Required    bool        `yaml:"required"`
	Options     []rawOption `yaml:"options"`
	Multiple    bool        `yaml:"multiple"`
}

// rawOption es una opción: un texto, o `label` con `required`.
type rawOption struct {
	Label    string
	Required bool
	problem  textos.IssuesEFrase
}

// UnmarshalYAML lee las claves a mano: el lector no rechaza las desconocidas dentro de un tipo que se lee solo.
func (o *rawOption) UnmarshalYAML(n *yaml.Node) error {
	shape := textos.IssuesEFormOpcion.T
	switch n.Kind {
	case yaml.ScalarNode:
		return n.Decode(&o.Label)
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if v.Kind == yaml.AliasNode {
				v = v.Alias
			}
			switch {
			case v.Kind != yaml.ScalarNode:
				o.problem = shape
			case k.Value == "label":
				if v.ShortTag() != "!!null" {
					o.Label = v.Value
				}
			case k.Value == "required":
				if v.Decode(&o.Required) != nil {
					o.problem = textos.IssuesEFormOpcionBool.T
				}
			default:
				o.problem = shape
			}
		}
	default:
		o.problem = shape
	}
	return nil
}

// ParseForm lee una plantilla con formulario. Si el archivo no vale, devuelve los problemas en español, uno por línea
// de texto, para mostrarlos a quien mantiene el proyecto; la plantilla no se ofrece.
func ParseForm(slug string, src []byte) (Template, []string) {
	t, problems := parseForm(slug, src)
	return t, textos.IssuesEEnEspanol(problems)
}

// parseForm es ParseForm con los problemas todavía sin idioma.
func parseForm(slug string, src []byte) (out Template, problems []textos.IssuesEFrase) {
	defer ajeno.Red("formulario", func(error) { out, problems = Template{}, []textos.IssuesEFrase{textos.IssuesEFormNoAnaliza.T} })
	return parseFormHere(slug, src)
}

func parseFormHere(slug string, src []byte) (Template, []textos.IssuesEFrase) {
	var raw rawTemplate
	if _, err := yamlguard.Parse(src, maxYAMLKeys); err != nil {
		return Template{}, yamlProblems(err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(src))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil {
		if errors.Is(err, io.EOF) {
			return Template{}, []textos.IssuesEFrase{textos.IssuesEFormVacio.T}
		}
		return Template{}, yamlProblems(err)
	}
	var probs []textos.IssuesEFrase
	bad := func(problem textos.IssuesEFrase) { probs = append(probs, problem) }

	t := Template{Slug: slug, Name: strings.TrimSpace(raw.Name), About: strings.TrimSpace(raw.About), Title: raw.Title,
		Kind: strings.ToLower(strings.TrimSpace(raw.Kind)), Type: strings.TrimSpace(raw.Type), Form: true}
	if t.Name == "" {
		bad(textos.IssuesEFormSinNombre.T)
	}
	if t.Kind == "" {
		t.Kind = "issue"
	}
	if !has(Kinds, t.Kind) {
		bad(func(ctx context.Context) string { return textos.IssuesEFormKind.T(ctx, raw.Kind) })
	}
	t.Labels = cleanList(raw.Labels)
	t.Assignees = cleanList(raw.Assignees)

	if len(raw.Body) == 0 {
		bad(textos.IssuesEFormSinBody.T)
	}
	if len(raw.Body) > maxFields {
		bad(func(ctx context.Context) string {
			return textos.IssuesEFormMuchosCampos.T(ctx, len(raw.Body), maxFields)
		})
	}
	seen := map[string]bool{}
	answerable := 0
	for i, r := range raw.Body {
		at := textos.IssuesEFrase(func(ctx context.Context) string { return textos.IssuesEFormCampoN.T(ctx, i+1) })
		typ := strings.ToLower(strings.TrimSpace(r.Type))
		if typ == "" {
			bad(func(ctx context.Context) string {
				return textos.IssuesEFormSinType.T(ctx, at(ctx), strings.Join(fieldTypes, ", "))
			})
			continue
		}
		if !has(fieldTypes, typ) {
			bad(func(ctx context.Context) string {
				return textos.IssuesEFormType.T(ctx, at(ctx), r.Type, strings.Join(fieldTypes, ", "))
			})
			continue
		}
		f := Field{Type: typ, ID: strings.TrimSpace(r.ID), Label: oneLine(r.Label), Description: strings.TrimSpace(r.Description),
			Placeholder: r.Placeholder, Required: r.Required, Multiple: r.Multiple}
		if typ == FieldMarkdown {
			f.Text = strings.TrimSpace(r.Value)
			if f.Text == "" {
				bad(func(ctx context.Context) string { return textos.IssuesEFormSinValue.T(ctx, at(ctx)) })
			}
			if r.Required {
				bad(func(ctx context.Context) string { return textos.IssuesEFormRequiredTexto.T(ctx, at(ctx)) })
			}
			t.Fields = append(t.Fields, f)
			continue
		}
		answerable++
		if f.Label == "" {
			bad(func(ctx context.Context) string { return textos.IssuesEFormSinLabel.T(ctx, at(ctx), typ) })
		} else {
			label := f.Label
			at = func(ctx context.Context) string { return textos.IssuesEFormCampo.T(ctx, label) }
		}
		switch {
		case f.ID == "":
			bad(func(ctx context.Context) string { return textos.IssuesEFormSinID.T(ctx, at(ctx)) })
		case !fieldID.MatchString(f.ID):
			bad(func(ctx context.Context) string { return textos.IssuesEFormID.T(ctx, at(ctx), f.ID) })
		case seen[f.ID]:
			bad(func(ctx context.Context) string { return textos.IssuesEFormIDRepetido.T(ctx, at(ctx), f.ID) })
		default:
			seen[f.ID] = true
		}
		if typ == FieldDropdown || typ == FieldCheckboxes {
			labels := make([]string, len(r.Options))
			var required []string
			for i, o := range r.Options {
				labels[i] = o.Label
				if o.problem != nil {
					bad(inField(at, o.problem))
				}
				if o.Required {
					required = append(required, oneLine(o.Label))
				}
			}
			f.Options = cleanList(labels)
			if typ == FieldCheckboxes {
				for _, o := range f.Options {
					if has(required, o) {
						f.RequiredOptions = append(f.RequiredOptions, o)
					}
				}
			} else if len(required) > 0 {
				bad(func(ctx context.Context) string { return textos.IssuesEFormRequiredOpcion.T(ctx, at(ctx)) })
			}
			switch {
			case len(r.Options) == 0:
				bad(func(ctx context.Context) string { return textos.IssuesEFormSinOptions.T(ctx, at(ctx)) })
			case len(f.Options) != len(r.Options):
				bad(func(ctx context.Context) string { return textos.IssuesEFormOpcionesVacias.T(ctx, at(ctx)) })
			case len(f.Options) > maxOptions:
				options := len(f.Options)
				bad(func(ctx context.Context) string {
					return textos.IssuesEFormMuchasOpciones.T(ctx, at(ctx), options, maxOptions)
				})
			}
			if f.Placeholder != "" {
				bad(func(ctx context.Context) string { return textos.IssuesEFormPlaceholder.T(ctx, at(ctx), typ) })
			}
		} else if len(r.Options) > 0 {
			bad(func(ctx context.Context) string { return textos.IssuesEFormOptions.T(ctx, at(ctx)) })
		}
		if r.Multiple && typ != FieldDropdown {
			bad(func(ctx context.Context) string { return textos.IssuesEFormMultiple.T(ctx, at(ctx)) })
		}
		if r.Value != "" {
			var problem textos.IssuesEFrase
			if f.Value, problem = f.initial(r.Value); problem != nil {
				bad(inField(at, problem))
			}
		}
		t.Fields = append(t.Fields, f)
	}
	if answerable == 0 && len(raw.Body) > 0 {
		bad(textos.IssuesEFormSinRespuestas.T)
	}
	if len(probs) > 0 {
		return Template{}, probs
	}
	return t, nil
}

// initial es el valor inicial de un campo tal como se pone en la página, o lo que tiene de malo. Lo que alguien va a firmar al
// enviar no lleva caracteres que no se ven.
func (f Field) initial(raw string) (string, textos.IssuesEFrase) {
	switch f.Type {
	case FieldDropdown:
		if v := oneLine(raw); has(f.Options, v) {
			return v, nil
		}
		return "", textos.IssuesEFormValueOpcion.T
	case FieldCheckboxes:
		return "", textos.IssuesEFormValueCasillas.T
	}
	v, _ := md.CopyableText(raw)
	limit := maxTextareaRunes
	if f.Type == FieldInput {
		v, limit = oneLine(v), maxInputRunes
	} else {
		v = strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
	}
	if utf8.RuneCountInString(v) > limit {
		return "", func(ctx context.Context) string { return textos.IssuesEFormValueLargo.T(ctx, limit) }
	}
	return v, nil
}

// inField dice de qué campo del formulario es un problema.
func inField(at, problem textos.IssuesEFrase) textos.IssuesEFrase {
	return func(ctx context.Context) string { return textos.IssuesEFormEn.T(ctx, at(ctx), problem(ctx)) }
}

// InitialAnswers son las respuestas con las que se pinta el formulario la primera vez.
func (t Template) InitialAnswers() Answers {
	a := Answers{}
	for _, f := range t.Fields {
		if f.Value != "" {
			a[f.ID] = []string{f.Value}
		}
	}
	return a
}

// Untouched es la respuesta de un campo que nadie toca: su valor inicial; sin él, sin respuesta, o las casillas sin marcar.
func (f Field) Untouched() string {
	if f.Value != "" {
		return f.Value
	}
	return f.blank(nil)
}

// blank es lo que se escribe de un campo sin contestación que valga; las casillas, con las que estén marcadas.
func (f Field) blank(vals []string) string {
	if f.Type != FieldCheckboxes {
		return EmptyAnswer
	}
	lines := make([]string, 0, len(f.Options))
	for _, o := range f.Options {
		mark := " "
		if has(vals, o) {
			mark = "x"
		}
		lines = append(lines, "- ["+mark+"] "+o)
	}
	return strings.Join(lines, "\n")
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
func yamlProblems(err error) []textos.IssuesEFrase {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	var out []textos.IssuesEFrase
	for _, line := range strings.Split(msg, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "unmarshal errors:" {
			continue
		}
		m := yamlLine.FindStringSubmatch(line)
		if m == nil {
			out = append(out, yamlText(line))
			continue
		}
		number, said := m[1], yamlText(m[2])
		out = append(out, func(ctx context.Context) string { return textos.IssuesEYAMLLinea.T(ctx, number, said(ctx)) })
	}
	if len(out) == 0 {
		out = []textos.IssuesEFrase{textos.IssuesEYAMLNoVale.T}
	}
	return out
}

func yamlText(s string) textos.IssuesEFrase {
	if m := yamlUnknown.FindStringSubmatch(s); m != nil {
		field := m[1]
		return func(ctx context.Context) string { return textos.IssuesEYAMLDesconocido.T(ctx, field) }
	}
	if m := yamlCannot.FindStringSubmatch(s); m != nil {
		want := map[string]idioma.Texto{"bool": textos.IssuesEYAMLBool, "string": textos.IssuesEYAMLTexto, "int": textos.IssuesEYAMLNumero,
			"[]string": textos.IssuesEYAMLLista, "[]issues.rawOption": textos.IssuesEYAMLLista, "[]issues.rawField": textos.IssuesEYAMLCampos,
			"struct": textos.IssuesEYAMLBloque}
		found, value, goType := m[1], m[2], m[3]
		return func(ctx context.Context) string {
			w := goType
			if x, ok := want[w]; ok {
				w = x.T(ctx)
			}
			switch found {
			case "seq":
				return textos.IssuesEYAMLHayLista.T(ctx, w)
			case "map":
				return textos.IssuesEYAMLHayBloque.T(ctx, w)
			}
			return textos.IssuesEYAMLValor.T(ctx, value, w)
		}
	}
	switch {
	case strings.Contains(s, "found character that cannot start any token"):
		return textos.IssuesEYAMLTabulador.T
	case strings.Contains(s, "did not find expected key"):
		return textos.IssuesEYAMLSangria.T
	case strings.Contains(s, "mapping values are not allowed"):
		return textos.IssuesEYAMLDosPuntos.T
	case strings.Contains(s, "did not find expected '-' indicator"):
		return textos.IssuesEYAMLGuion.T
	case strings.Contains(s, "did not find expected node content"), strings.Contains(s, "did not find expected ',' or ']'"):
		return textos.IssuesEYAMLCierre.T
	}
	return func(context.Context) string { return s }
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
	return t.ComposeIn(textos.IssuesEEspanol(), a)
}

// ComposeIn es Compose en el idioma de ctx: los errores y lo que se escribe de un campo sin respuesta.
func (t Template) ComposeIn(ctx context.Context, a Answers) (string, map[string]string) {
	body, errs := t.DraftIn(ctx, a)
	if len(errs) > 0 {
		return "", errs
	}
	return body, nil
}

// Draft arma el cuerpo como Compose aunque algo no valga: es lo que enseña la vista previa. Un campo que no vale sale sin
// respuesta; si todo junto no cabe, no hay cuerpo.
func (t Template) Draft(a Answers) (string, map[string]string) {
	return t.DraftIn(textos.IssuesEEspanol(), a)
}

// DraftIn es Draft con los errores en el idioma de ctx.
func (t Template) DraftIn(ctx context.Context, a Answers) (string, map[string]string) {
	errs := map[string]string{}
	var sections []string
	for _, f := range t.Fields {
		if !f.Answerable() {
			continue
		}
		vals := a[f.ID]
		answer, msg := f.answer(vals)
		if msg != nil {
			errs[f.ID] = msg(ctx)
			answer = f.blank(vals)
		}
		if answer == EmptyAnswer {
			answer = textos.IssuesERespVacia.T(ctx)
		}
		sections = append(sections, "### "+f.Label+"\n\n"+answer)
	}
	body := strings.Join(sections, "\n\n") + "\n"
	if len(body) > conv.MaxBody {
		errs[""] = textos.IssuesERespLargas.T(ctx)
		return "", errs
	}
	return body, errs
}

// answer valida los valores de un campo y devuelve su texto markdown, o un mensaje de error.
func (f Field) answer(vals []string) (string, textos.IssuesEFrase) {
	switch f.Type {
	case FieldInput:
		v := oneLine(strings.Join(vals, " "))
		if v == "" {
			return f.empty()
		}
		if utf8.RuneCountInString(v) > maxInputRunes {
			return "", func(ctx context.Context) string { return textos.IssuesERespMaximo.T(ctx, maxInputRunes) }
		}
		return v, nil
	case FieldTextarea:
		v := strings.TrimSpace(strings.ReplaceAll(strings.Join(vals, "\n"), "\r\n", "\n"))
		if v == "" {
			return f.empty()
		}
		if utf8.RuneCountInString(v) > maxTextareaRunes {
			return "", func(ctx context.Context) string { return textos.IssuesERespMaximo.T(ctx, maxTextareaRunes) }
		}
		return v, nil
	case FieldDropdown:
		var chosen []string
		for _, v := range vals {
			if v = strings.TrimSpace(v); v == "" {
				continue
			}
			if !has(f.Options, v) {
				return "", textos.IssuesERespDeLaLista.T
			}
			if !has(chosen, v) {
				chosen = append(chosen, v)
			}
		}
		if len(chosen) == 0 {
			return f.empty()
		}
		if len(chosen) > 1 && !f.Multiple {
			return "", textos.IssuesERespSoloUna.T
		}
		return strings.Join(chosen, ", "), nil
	case FieldCheckboxes:
		for _, v := range vals {
			if !has(f.Options, v) {
				return "", textos.IssuesERespSoloCasillas.T
			}
		}
		var missing []string
		for _, o := range f.RequiredOptions {
			if !has(vals, o) {
				missing = append(missing, o)
			}
		}
		if len(missing) > 0 {
			return "", missingBoxes(missing)
		}
		if f.Required && len(vals) == 0 {
			if len(f.Options) == 1 {
				return "", textos.IssuesERespMarca.T
			}
			return "", textos.IssuesERespMarcaUna.T
		}
		return f.blank(vals), nil
	}
	return "", nil
}

// missingBoxes nombra las casillas obligatorias sin marcar.
func missingBoxes(missing []string) textos.IssuesEFrase {
	var names []string
	for _, o := range missing[:min(len(missing), namedOptions)] {
		if r := []rune(o); len(r) > namedRunes {
			o = string(r[:namedRunes]) + "…"
		}
		names = append(names, o)
	}
	rest := len(missing) - len(names)
	return func(ctx context.Context) string {
		quoted := make([]string, len(names))
		for i, o := range names {
			quoted[i] = textos.IssuesERespComillas.T(ctx, o)
		}
		list := strings.Join(quoted, ", ")
		if rest > 0 {
			list = textos.IssuesERespYMas.T(ctx, list, rest)
		}
		return textos.IssuesERespFalta.T(ctx, list)
	}
}

func (f Field) empty() (string, textos.IssuesEFrase) {
	if f.Required {
		return "", textos.IssuesERespObligatorio.T
	}
	return EmptyAnswer, nil
}
