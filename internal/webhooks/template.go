package webhooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Plantilla del cuerpo (docs/diseno/WEBHOOKS-PLANTILLA.md): quien integra con un sistema propio escribe el JSON que quiere
// recibir, con marcadores `{{campo}}`. No es un lenguaje: solo sustituye campos de una lista, en una pasada (lo sustituido no
// se vuelve a leer), sin bucles, condiciones ni funciones; lo único más es el recorte `{{campo|N}}`. Los valores salen del
// evento que ya recibe el webhook, así que no puede sacar nada que el formato json no entregue.

// Topes de la plantilla.
const (
	MaxTemplateBytes   = 4096     // tamaño de la plantilla
	MaxTemplateMarkers = 50       // marcadores por plantilla
	MaxTemplateCut     = 2000     // el recorte más largo que se puede pedir, en caracteres
	MaxTemplateBody    = 64 << 10 // tamaño del cuerpo que sale
	maxMarkerBytes     = 80       // lo que puede medir lo que va entre las llaves
)

// ErrTemplateFormat: la plantilla es del formato json propio; los de chat arman su mensaje.
var ErrTemplateFormat = errors.New("la plantilla solo vale con el formato JSON: quítala para usar un formato de chat")

// ErrTemplateBodySize: con los datos de ese evento el cuerpo no cabe.
var ErrTemplateBodySize = errors.New("el cuerpo que sale de la plantilla pasa de 64 KiB: recorta los campos largos con {{campo|N}}")

// TemplateError dice por qué no vale una plantilla.
type TemplateError struct{ Msg string }

func (e *TemplateError) Error() string { return "plantilla: " + e.Msg }

func badTemplate(format string, a ...any) error {
	return &TemplateError{Msg: fmt.Sprintf(format, a...)}
}

// TemplateFields son los únicos nombres que admite un marcador. Los de `data` son los que documenta Types (más `hidden_text`
// y los de la prueba); un campo que el evento no trae sale vacío.
var TemplateFields = []string{
	"id", "type", "created_at", "org", "actor",
	"project.slug", "project.name", "project.url",
	"summary.title", "summary.detail", "summary.severity",
	"data.action", "data.agent", "data.body", "data.by", "data.comment_id", "data.count", "data.critical", "data.duration_ms",
	"data.environment", "data.format", "data.from", "data.high",
	"data.hidden_text", "data.hook_id", "data.id", "data.kind", "data.message", "data.motive", "data.name", "data.number",
	"data.prerelease", "data.reason", "data.revert_tx", "data.rollback", "data.scope", "data.state", "data.subject.key",
	"data.subject.kind", "data.subject.title", "data.summary", "data.suspects", "data.task", "data.tests", "data.text", "data.tip",
	"data.title", "data.to", "data.tool", "data.trunk", "data.tx", "data.url", "data.version",
}

var templateFields = func() map[string]bool {
	m := make(map[string]bool, len(TemplateFields))
	for _, f := range TemplateFields {
		m[f] = true
	}
	return m
}()

// templatePart es un trozo fijo seguido de un marcador.
type templatePart struct {
	lit    string
	field  string
	cut    int  // 0: sin recorte
	quoted bool // el marcador va dentro de una cadena JSON
}

// Template es una plantilla ya validada.
type Template struct {
	parts []templatePart
	tail  string
}

// ParseTemplate valida una plantilla y la deja lista para rellenar. Recorre el texto una sola vez. La garantía de que salga
// JSON válido es esta: dentro de una cadena el valor se escapa; fuera, se pone un valor JSON completo, y la plantilla solo se
// admite si con `null` en cada uno de esos huecos ya es JSON válido (así no queda pegado a un número ni en lugar de una clave).
func ParseTemplate(src string) (Template, error) {
	var t Template
	switch {
	case src == "":
		return t, badTemplate("está vacía")
	case len(src) > MaxTemplateBytes:
		return t, badTemplate("pasa de %d bytes", MaxTemplateBytes)
	case !utf8.ValidString(src):
		return t, badTemplate("no es texto UTF-8")
	}
	var skeleton strings.Builder
	inString := false
	start := 0
	for i := 0; i < len(src); {
		switch {
		case src[i] == '"':
			inString = !inString
			i++
		case src[i] == '\\' && inString:
			// Un escape entero: así un marcador no puede completar uno a medias.
			n := 2
			if i+1 < len(src) && src[i+1] == 'u' {
				n = 6
			}
			if i+n > len(src) || src[i+1] == '{' || n == 6 && !isHex(src[i+2:i+6]) {
				return t, badTemplate("hay un escape \\ incompleto")
			}
			i += n
		case strings.HasPrefix(src[i:], "{{"):
			rest := src[i+2:]
			rest = rest[:min(len(rest), maxMarkerBytes+2)]
			end := strings.Index(rest, "}}")
			if end < 0 {
				return t, badTemplate("hay un marcador {{ sin cerrar (o de más de %d caracteres)", maxMarkerBytes)
			}
			name, num, hasCut := strings.Cut(rest[:end], "|")
			name = strings.TrimSpace(name)
			if !templateFields[name] {
				return t, badTemplate("el campo %q no existe", name)
			}
			cut := 0
			if hasCut {
				n, err := strconv.Atoi(strings.TrimSpace(num))
				if err != nil || n < 1 || n > MaxTemplateCut {
					return t, badTemplate("el recorte de %s debe ser un número de 1 a %d", name, MaxTemplateCut)
				}
				cut = n
			}
			if len(t.parts) == MaxTemplateMarkers {
				return t, badTemplate("tiene más de %d marcadores", MaxTemplateMarkers)
			}
			lit := src[start:i]
			t.parts = append(t.parts, templatePart{lit: lit, field: name, cut: cut, quoted: inString})
			skeleton.WriteString(lit)
			if !inString {
				skeleton.WriteString("null")
			}
			i += 2 + end + 2
			start = i
		default:
			i++
		}
	}
	t.tail = src[start:]
	skeleton.WriteString(t.tail)
	if !json.Valid([]byte(skeleton.String())) {
		return t, badTemplate("con los marcadores puestos no queda JSON válido (revisa comas y comillas; un marcador fuera de comillas solo puede ir donde va un valor)")
	}
	return t, nil
}

func isHex(s string) bool {
	_, err := strconv.ParseUint(s, 16, 32)
	return err == nil
}

// Render rellena la plantilla con un evento (la carga guardada de la entrega). El coste es lineal: como mucho
// MaxTemplateMarkers valores del evento, y se corta en cuanto el resultado pasa del tope.
func (t Template) Render(payload []byte) ([]byte, error) {
	root, err := templateValues(payload)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	asText := map[string]string{} // cada campo compuesto se pasa a texto una sola vez
	for _, p := range t.parts {
		out.WriteString(p.lit)
		v := lookupField(root, p.field)
		s, isString := v.(string)
		switch {
		case isString:
		case v == nil && p.quoted:
			s = ""
		default:
			c, ok := asText[p.field]
			if !ok {
				c = string(encodeJSON(v))
				asText[p.field] = c
			}
			s = c
		}
		// Fuera de comillas, un número, un booleano, una lista o nada (null) van como el valor JSON que son.
		if !p.quoted && !isString {
			if out.Len()+len(s) > MaxTemplateBody {
				return nil, ErrTemplateBodySize
			}
			out.WriteString(s)
			continue
		}
		s = truncate(s, p.cut)
		if out.Len()+len(s) > MaxTemplateBody { // escapado nunca es más corto
			return nil, ErrTemplateBodySize
		}
		b := encodeJSON(s)
		if p.quoted {
			b = b[1 : len(b)-1]
		}
		out.Write(b)
		if out.Len() > MaxTemplateBody {
			return nil, ErrTemplateBodySize
		}
	}
	out.WriteString(t.tail)
	switch {
	case out.Len() > MaxTemplateBody:
		return nil, ErrTemplateBodySize
	case !json.Valid(out.Bytes()): // no puede pasar (ParseTemplate); si pasara, no sale
		return nil, badTemplate("el resultado no es JSON válido")
	}
	return out.Bytes(), nil
}

// encodeJSON codifica un valor que ya vino de JSON (o una cadena): no puede fallar.
func encodeJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// truncate deja como mucho n caracteres, contando los puntos suspensivos; 0 no recorta.
func truncate(s string, n int) string {
	if n <= 0 {
		return s
	}
	seen, last := 0, 0
	for i := range s {
		if seen == n {
			return s[:last] + "…"
		}
		last = i
		seen++
	}
	return s
}

// templateValues lee la carga y le añade `summary` (el resumen que usan los formatos de chat, sacado del mismo evento).
func templateValues(payload []byte) (map[string]any, error) {
	var env Envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return nil, err
	}
	var root map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber() // los números salen como llegaron
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	s := chatSummary(env)
	root["summary"] = map[string]any{"title": s.Title, "detail": s.Detail, "severity": s.Severity}
	return root, nil
}

// lookupField sigue un nombre con puntos; nil si no está.
func lookupField(root map[string]any, field string) any {
	var v any = root
	for _, k := range strings.Split(field, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// RenderTemplate valida y rellena una plantilla con la carga de un evento.
func RenderTemplate(src string, payload []byte) ([]byte, error) {
	t, err := ParseTemplate(src)
	if err != nil {
		return nil, err
	}
	return t.Render(payload)
}

// Preview rellena una plantilla con un evento de muestra, inventado: no lee nada de la base ni envía nada. `event` vacío es
// «entró un land».
func (s *Service) Preview(src, event string) ([]byte, error) {
	if event == "" {
		event = LandCreated
	}
	if event == Wildcard || !KnownType(event) {
		return nil, &UnknownEventError{Name: event}
	}
	src = normalizeTemplate(src)
	raw, err := json.Marshal(s.sample(event))
	if err != nil {
		return nil, err
	}
	return RenderTemplate(src, raw)
}

// normalizeTemplate deja los saltos de línea como los guarda la base (un formulario manda \r\n).
func normalizeTemplate(src string) string {
	return strings.TrimSpace(strings.ReplaceAll(src, "\r\n", "\n"))
}

// sampleKeys son los campos de `data` que trae la muestra de cada tipo.
var sampleKeys = map[string]string{
	Ping:             "hook_id message",
	LandCreated:      "tx agent motive task url",
	HistoryUploaded:  "from to url",
	VerifyGreen:      "tip scope duration_ms url",
	VerifyRed:        "tip scope duration_ms url",
	IncidentOpened:   "id summary tests suspects url",
	IncidentClosed:   "id url",
	Revert:           "tx revert_tx agent motive summary url",
	ReviewConcern:    "tx by text url",
	ApprovalPending:  "id agent motive url",
	IssueOpened:      "number title kind url",
	IssueClosed:      "number title reason url",
	IssueReopened:    "number title url",
	CommentCreated:   "subject comment_id body url",
	ProposalOpened:   "number title url",
	ProposalUpdated:  "number title url",
	ProposalMerged:   "number title tx url",
	ProposalClosed:   "number title reason url",
	ProposalReopened: "number title url",
	ReleasePublished: "name title tx prerelease url",
	CheckReported:    "tx name state summary url",
	PackagePublished: "name format version tx url",
	PackageRetracted: "name format version url",
	Deployment:       "id environment action state tx rollback url",
	AnalysisSecurity: "tx count critical high tool url",
}

// sample arma el evento de muestra de un tipo.
func (s *Service) sample(event string) Envelope {
	url := s.baseURL + "/tu-org/muestra"
	values := map[string]any{
		"action": "requested", "agent": "agente-de-muestra", "body": "Comentario de muestra con \"comillas\"\ny dos líneas.",
		"by": "revisora-de-muestra", "comment_id": "00000000-0000-0000-0000-000000000002", "duration_ms": 5300, "environment": "produccion",
		"format": "npm", "from": 2, "to": 142, "hook_id": "00000000-0000-0000-0000-000000000001", "id": "muestra-1", "kind": "bug", "message": "Prueba de jighub",
		"motive": "Arregla el cálculo del total", "name": "muestra", "number": 7, "prerelease": false, "reason": "completed",
		"revert_tx": 143, "rollback": false, "scope": "affected", "state": "success",
		"subject": map[string]any{"kind": "issue", "key": "7", "title": "El total no cuadra"},
		"summary": "Falló una prueba del total", "suspects": []int{141, 142}, "task": "Total del pedido", "tests": []string{"TestTotal"},
		"text": "Falta una prueba para el redondeo.", "tip": 142, "title": "El total no cuadra", "tx": 142,
		"url": url, "version": "1.2.0", "count": 2, "critical": 1, "high": 1, "tool": "herramienta de muestra",
	}
	data := map[string]any{}
	for _, k := range strings.Fields(sampleKeys[event]) {
		data[k] = values[k]
	}
	return Envelope{ID: "00000000-0000-0000-0000-0000000000aa", Type: event, CreatedAt: s.now().UTC(), Org: "tu-org", Actor: "persona-de-muestra",
		Project: &ProjectRef{Slug: "muestra", Name: "Proyecto de muestra", URL: url}, Data: data}
}
