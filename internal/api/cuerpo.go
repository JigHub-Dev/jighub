package api

// El cuerpo JSON de una petición se lee aquí, y cuando no sirve se dice por qué: vacío, sintaxis (línea y columna), campo que
// la ruta no tiene (y cuáles sí), tipo equivocado o tope pasado. Nunca se repite un valor de los que llegaron: puede ser un
// secreto. Los nombres de campo sí, si tienen pinta de nombre.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// bodyRules es lo que cambia de una ruta a otra al leer su cuerpo.
type bodyRules struct {
	max      int64               // tope en bytes; 0: ya llega limitado
	strict   bool                // un campo que la ruta no tiene se rechaza
	optional bool                // un cuerpo vacío vale
	tooBig   string              // en vez del mensaje común al pasar el tope
	unknown  map[string]bodyHint // campos ajenos que merecen su propia respuesta
}

type bodyHint struct{ code, msg string }

// bodyDetails es `error.details` de un cuerpo que no sirve: solo lo que se sabe.
type bodyDetails struct {
	Field    string `json:"field,omitempty"`
	Expected string `json:"expected,omitempty"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Limit    int64  `json:"limit_bytes,omitempty"`
}

// shapeError es para los UnmarshalJSON propios: qué campo y qué se esperaba.
type shapeError struct{ field, expected string }

func (e shapeError) Error() string { return e.field + " es " + e.expected }

var errExtraBody = errors.New("sobra algo después del cuerpo")

// msgNUL es el «no» a un texto con U+0000: la base no lo guarda y sin esto la escritura acababa en un 500.
const msgNUL = "El texto trae un carácter nulo (U+0000), que no se puede guardar: quítalo y repite. Suele colarse al pegar la salida de un programa o un archivo binario."

// msgBadPath es el «no» a una ruta de archivo que cleanPath no admite, venga de donde venga.
const msgBadPath = "path no es una ruta válida: va desde la raíz del proyecto, con «/» y sin tramos «.», «..» ni vacíos."

// readBody decodifica el cuerpo en v; si no se puede, contesta diciendo por qué.
func readBody(w http.ResponseWriter, r *http.Request, v any, rules bodyRules) bool {
	if rules.max > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, rules.max)
	}
	return decodeFrom(w, r, r.Body, v, rules)
}

// decodeFrom es readBody para lo que ya se recibió aparte (imágenes).
func decodeFrom(w http.ResponseWriter, r *http.Request, src io.Reader, v any, rules bodyRules) bool {
	pos := &posReader{r: src}
	dec := json.NewDecoder(pos)
	if rules.strict {
		dec.DisallowUnknownFields()
	}
	err := dec.Decode(v)
	if err == nil && pos.nul {
		fail(w, http.StatusUnprocessableEntity, "invalid", msgNUL)
		return false
	}
	if err == nil || rules.optional && errors.Is(err, io.EOF) {
		return true
	}
	badBody(w, r, v, err, rules, pos)
	return false
}

// badBody escribe el «no» de un cuerpo que no se pudo decodificar.
func badBody(w http.ResponseWriter, r *http.Request, v any, err error, rules bodyRules, pos *posReader) {
	status, code, msg, d := explainBody(r, v, err, rules, pos)
	var details any
	if d != (bodyDetails{}) {
		details = d
	}
	failDetails(w, status, code, msg, details)
}

func explainBody(r *http.Request, v any, err error, rules bodyRules, pos *posReader) (status int, code, msg string, d bodyDetails) {
	status, code = http.StatusBadRequest, "invalid_request"
	var tooBig *http.MaxBytesError
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	var date *time.ParseError
	var shape shapeError
	switch {
	case errors.As(err, &tooBig):
		d.Limit = tooBig.Limit
		msg = rules.tooBig
		if msg == "" {
			msg = "El cuerpo pasa del tope de esta ruta: " + sizeText(tooBig.Limit) + "."
		}
		return http.StatusRequestEntityTooLarge, "too_large", msg, d
	case errors.Is(err, io.EOF):
		msg = "El cuerpo está vacío: esta ruta espera un objeto JSON." + fieldsNote(v)
	case errors.Is(err, io.ErrUnexpectedEOF):
		msg = "El JSON está incompleto: se acaba antes de cerrar. Revisa llaves, corchetes y comillas."
	case errors.As(err, &syntax):
		msg = "El cuerpo no es JSON válido"
		if d.Line, d.Column = pos.at(syntax.Offset); d.Line > 0 {
			msg += ": la sintaxis se rompe en la línea " + strconv.Itoa(d.Line) + ", columna " + strconv.Itoa(d.Column)
		}
		msg += ". Las claves y los textos van entre comillas dobles y no sobra ninguna coma."
		if notJSONType(r) {
			msg += " El Content-Type que llegó no es de JSON: manda «Content-Type: application/json»."
		}
	case errors.As(err, &typ):
		d.Field, d.Expected = fieldPath(typ.Field), kindText(typ.Type)
		what := "El cuerpo"
		if d.Field != "" {
			what = "El campo «" + d.Field + "»"
		}
		msg = what + " no tiene el tipo que toca"
		if d.Expected != "" {
			msg = what + " tiene que ser " + d.Expected
			got, _, _ := strings.Cut(typ.Value, " ") // detrás puede venir el valor
			switch got {
			case "string":
				msg += ", y llegó texto"
			case "number":
				if strings.HasPrefix(d.Expected, "un número") {
					msg += ", y llegó un número que no vale (decimales o fuera de rango)"
				} else {
					msg += ", y llegó un número"
				}
			case "bool":
				msg += ", y llegó true o false"
			case "array":
				msg += ", y llegó una lista"
			case "object":
				msg += ", y llegó un objeto"
			}
		}
		msg += "."
	case errors.As(err, &shape):
		d.Field, d.Expected = shape.field, shape.expected
		msg = "El campo «" + shape.field + "» tiene que ser " + shape.expected + "."
	case errors.As(err, &date):
		d.Expected = "una fecha en RFC 3339"
		msg = "Una fecha del cuerpo no se entiende: va en RFC 3339, como 2026-01-31T15:04:05Z."
	case errors.Is(err, errExtraBody):
		msg = "Sobra algo después del objeto JSON: el cuerpo es uno solo."
	default:
		if quoted, found := strings.CutPrefix(err.Error(), "json: unknown field "); found {
			name, _ := strconv.Unquote(quoted)
			if hint, ok := rules.unknown[name]; ok {
				d.Field = name
				return status, hint.code, hint.msg, d
			}
			fields := bodyFields(v)
			msg = "El cuerpo trae un campo que esta ruta no admite."
			if safeName.MatchString(name) {
				d.Field = name
				msg = "El campo «" + name + "» no se acepta en esta ruta."
			}
			if len(fields) > 0 {
				d.Expected = strings.Join(fields, ", ")
				msg += " Admite: " + d.Expected + "."
			}
			return status, code, msg, d
		}
		msg = "El cuerpo no se pudo leer como JSON: revisa el formato de cada campo." + fieldsNote(v)
	}
	return status, code, msg, d
}

func notJSONType(r *http.Request) bool {
	v := r.Header.Get("Content-Type")
	if v == "" {
		return false
	}
	got, _, err := mime.ParseMediaType(v)
	return err != nil || got != "application/json" && !strings.HasSuffix(got, "+json")
}

var safeName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// fieldPath convierte «files.0.path» en «files[0].path». Un tramo que no parece un nombre (la clave de un mapa la elige quien
// llama) no se repite.
func fieldPath(p string) string {
	if p == "" {
		return ""
	}
	var out strings.Builder
	for i, part := range strings.Split(p, ".") {
		if _, err := strconv.Atoi(part); err == nil {
			out.WriteString("[" + part + "]")
			continue
		}
		if i > 0 {
			out.WriteByte('.')
		}
		if !safeName.MatchString(part) {
			part = "…"
		}
		out.WriteString(part)
	}
	return out.String()
}

func kindText(t reflect.Type) string {
	if t == nil {
		return ""
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.String() {
	case "time.Time":
		return "una fecha en RFC 3339"
	case "uuid.UUID":
		return "un identificador (UUID)"
	}
	switch t.Kind() {
	case reflect.Bool:
		return "true o false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "un número entero"
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "un número entero desde 0"
	case reflect.Float32, reflect.Float64:
		return "un número"
	case reflect.String:
		return "texto"
	case reflect.Slice, reflect.Array:
		return "una lista"
	case reflect.Map, reflect.Struct:
		return "un objeto"
	}
	return ""
}

func fieldsNote(v any) string {
	fields := bodyFields(v)
	if len(fields) == 0 {
		return ""
	}
	return " Campos: " + strings.Join(fields, ", ") + "."
}

// mostFields es cuántos nombres se listan como mucho.
const mostFields = 40

// bodyFields son los campos que admite el tipo de un cuerpo, con los de dentro como «files[].path».
func bodyFields(v any) []string {
	var out []string
	var walk func(t reflect.Type, prefix string, depth int)
	walk = func(t reflect.Type, prefix string, depth int) {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		switch t.Kind() {
		case reflect.Slice:
			if depth < 3 {
				walk(t.Elem(), prefix+"[]", depth+1)
			}
		case reflect.Struct:
			if depth >= 3 {
				return
			}
			for i := range t.NumField() {
				f := t.Field(i)
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if f.Anonymous && name == "" {
					walk(f.Type, prefix, depth)
					continue
				}
				if name == "-" || !f.IsExported() {
					continue
				}
				if name == "" {
					name = f.Name
				}
				if prefix != "" {
					name = prefix + "." + name
				}
				if !slices.Contains(out, name) {
					out = append(out, name)
				}
				walk(f.Type, name, depth+1)
			}
		}
	}
	if v == nil {
		return nil
	}
	walk(reflect.TypeOf(v), "", 0)
	if len(out) > mostFields {
		out = append(out[:mostFields], "…")
	}
	return out
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return strconv.FormatInt(n>>20, 10) + " MiB"
	case n >= 1<<10:
		return strconv.FormatInt(n>>10, 10) + " KiB"
	}
	return strconv.FormatInt(n, 10) + " bytes"
}

// posReader recuerda lo justo para decir en qué línea y columna se rompió el JSON sin guardar el cuerpo: cuántas líneas
// quedaron atrás y el último tramo leído, que es donde el decodificador encuentra el fallo.
type posReader struct {
	r      io.Reader
	off    int64 // bytes ya contados, los de antes de win
	lines  int   // saltos de línea en ellos
	col    int   // bytes desde el último de esos saltos
	window []byte

	nul    bool // vino un \u0000 en algún texto
	escape bool // el byte anterior abre una secuencia de escape
	zeros  int  // ceros vistos de un \u, más uno; 0 fuera de él
}

// seekNUL busca el escape \u0000 (un NUL suelto ya es un JSON inválido), aunque llegue partido entre dos lecturas.
func (p *posReader) seekNUL(b []byte) {
	for _, c := range b {
		switch {
		case p.zeros > 0 && c == '0':
			if p.zeros++; p.zeros == 5 {
				p.nul, p.zeros = true, 0
			}
		case p.escape:
			p.escape = false
			if c == 'u' {
				p.zeros = 1
			}
		default:
			p.zeros, p.escape = 0, c == '\\'
		}
	}
}

const (
	posChunk = 32 << 10
	posTail  = 1 << 10
)

func (p *posReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b[:min(len(b), posChunk)])
	if n > 0 {
		if drop := len(p.window) - posTail; drop > 0 {
			p.off += int64(drop)
			p.lines, p.col = advance(p.lines, p.col, p.window[:drop])
			p.window = p.window[:copy(p.window, p.window[drop:])]
		}
		p.window = append(p.window, b[:n]...)
		p.seekNUL(b[:n])
	}
	return n, err
}

func advance(lines, col int, b []byte) (int, int) {
	if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
		return lines + bytes.Count(b, []byte{'\n'}), len(b) - i - 1
	}
	return lines, col + len(b)
}

// at dice la línea y la columna (desde 1, en bytes) del byte número offset (desde 1); 0, 0 si ya no se puede saber.
func (p *posReader) at(offset int64) (line, column int) {
	if p == nil {
		return 0, 0
	}
	k := offset - p.off
	if k < 1 || len(p.window) == 0 {
		return 0, 0
	}
	before := p.window[:min(k-1, int64(len(p.window)))]
	lines, col := advance(p.lines, p.col, before)
	return lines + 1, col + 1
}
