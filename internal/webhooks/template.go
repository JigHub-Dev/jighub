package webhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/idioma"
	"jighub/internal/textos"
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
var ErrTemplateFormat = idioma.NuevoError(textos.EnjambreAccesoPlantillaFormato)

// ErrTemplateBodySize: con los datos de ese evento el cuerpo no cabe.
var ErrTemplateBodySize = idioma.NuevoError(textos.EnjambreAccesoPlantillaCuerpo)

// TemplateError dice por qué no vale una plantilla.
type TemplateError struct {
	say func(context.Context) string
}

// Error es el de la API, en español; la web usa Mensaje.
func (e *TemplateError) Error() string { return e.Mensaje(idioma.Con(context.Background(), "es")) }

// Mensaje es el error en el idioma de ctx.
func (e *TemplateError) Mensaje(ctx context.Context) string {
	return textos.EnjambreAccesoPlantilla.T(ctx, e.say(ctx))
}

func badTemplate(say func(context.Context) string) error { return &TemplateError{say: say} }

// TemplateFields son los únicos nombres que admite un marcador. Los de `data` son los que documenta Types (más `hidden_text`
// y los de la prueba); un campo que el evento no trae sale vacío.
var TemplateFields = []string{
	"id", "type", "created_at", "org", "actor",
	"project.slug", "project.name", "project.url",
	"summary.title", "summary.detail", "summary.severity",
	"data.action", "data.after", "data.agent", "data.alert", "data.answered_by", "data.before", "data.blocked", "data.body", "data.by", "data.category", "data.changed", "data.comment_id", "data.count", "data.critical", "data.declared_tokens", "data.derived_project", "data.derived_url", "data.detail", "data.discussion", "data.done", "data.duration_ms", "data.ends_at",
	"data.entries", "data.environment", "data.exhausted", "data.expires_at", "data.format", "data.freeze_id", "data.from", "data.grafted_to", "data.high",
	"data.failures", "data.hidden_text", "data.hook_id", "data.id", "data.issue", "data.key", "data.kind", "data.label", "data.limit", "data.max_minutes", "data.max_tokens", "data.max_tries", "data.message", "data.minutes", "data.motive", "data.moved_number", "data.moved_to", "data.name", "data.note_id", "data.number", "data.needs", "data.origin", "data.outcome", "data.page", "data.period",
	"data.prerelease", "data.priority", "data.question", "data.reason", "data.release", "data.released", "data.responsible", "data.revert_tx", "data.rollback", "data.scope", "data.since", "data.slug", "data.source_key", "data.source_kind", "data.source_project", "data.source_url", "data.starts_at", "data.state", "data.subject.key",
	"data.subject.kind", "data.subject.title", "data.summary", "data.suspects", "data.task", "data.tasks", "data.tests", "data.text", "data.tip",
	"data.title", "data.to", "data.tool", "data.total", "data.total_tokens", "data.tries", "data.trunk", "data.tx", "data.until", "data.url", "data.used", "data.verdict", "data.version", "data.what", "data.who", "data.who_kind",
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
		return t, badTemplate(textos.EnjambreAccesoPlantillaVacia.T)
	case len(src) > MaxTemplateBytes:
		return t, badTemplate(func(ctx context.Context) string { return textos.EnjambreAccesoPlantillaBytes.T(ctx, MaxTemplateBytes) })
	case !utf8.ValidString(src):
		return t, badTemplate(textos.EnjambreAccesoPlantillaUTF8.T)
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
				return t, badTemplate(textos.EnjambreAccesoPlantillaEscape.T)
			}
			i += n
		case strings.HasPrefix(src[i:], "{{"):
			rest := src[i+2:]
			rest = rest[:min(len(rest), maxMarkerBytes+2)]
			end := strings.Index(rest, "}}")
			if end < 0 {
				return t, badTemplate(func(ctx context.Context) string {
					return textos.EnjambreAccesoPlantillaSinCerrar.T(ctx, maxMarkerBytes)
				})
			}
			name, num, hasCut := strings.Cut(rest[:end], "|")
			name = strings.TrimSpace(name)
			if !templateFields[name] {
				return t, badTemplate(func(ctx context.Context) string { return textos.EnjambreAccesoPlantillaCampo.T(ctx, name) })
			}
			cut := 0
			if hasCut {
				n, err := strconv.Atoi(strings.TrimSpace(num))
				if err != nil || n < 1 || n > MaxTemplateCut {
					return t, badTemplate(func(ctx context.Context) string {
						return textos.EnjambreAccesoPlantillaRecorte.T(ctx, name, MaxTemplateCut)
					})
				}
				cut = n
			}
			if len(t.parts) == MaxTemplateMarkers {
				return t, badTemplate(func(ctx context.Context) string {
					return textos.EnjambreAccesoPlantillaMarcadores.T(ctx, MaxTemplateMarkers)
				})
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
		return t, badTemplate(textos.EnjambreAccesoPlantillaNoJSON.T)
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
		return nil, badTemplate(textos.EnjambreAccesoPlantillaResultado.T)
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
	Ping:                 "hook_id message",
	LandCreated:          "tx agent motive task url",
	HistoryUploaded:      "from to url",
	TrunkLand:            "trunk tx agent motive task url",
	TrunkGreen:           "trunk tip scope duration_ms url",
	TrunkRed:             "trunk tip scope duration_ms url",
	VerifyGreen:          "tip scope duration_ms url",
	VerifyRed:            "tip scope duration_ms url",
	IncidentOpened:       "id trunk summary tests suspects url",
	IncidentClosed:       "id trunk url",
	Revert:               "tx revert_tx trunk agent motive summary url",
	ReviewConcern:        "tx by text url",
	ApprovalPending:      "id agent motive url",
	ApprovalDecided:      "id state agent motive by tx url",
	FreezeCreated:        "id trunk starts_at ends_at reason url",
	FreezeEnded:          "id trunk starts_at ends_at reason url",
	FreezePassRequested:  "id freeze_id who url",
	FreezePassDecided:    "id freeze_id who state expires_at url",
	ReviewRequested:      "number title who who_kind subject url",
	ReviewRequestRemoved: "number title who who_kind subject url",
	ReviewSubmitted:      "number title verdict version subject url",
	ReviewDismissed:      "number title version subject url",
	ConcernResolved:      "tx subject url",
	AssigneeAdded:        "number title who who_kind subject url",
	AssigneeRemoved:      "number title who subject url",
	LabelAdded:           "number title label subject url",
	LabelRemoved:         "number title label subject url",
	IssueOpened:          "number title kind url",
	IssueClosed:          "number title reason url",
	IssueReopened:        "number title url",
	IssueTransferred:     "number title moved_to moved_number url",
	MilestoneClosed:      "id title url",
	MilestoneReopened:    "id title url",
	CommentCreated:       "subject comment_id body url",
	CommentEdited:        "subject comment_id url",
	CommentDeleted:       "subject comment_id url",

	DiscussionCreated:  "number title category question release url",
	DiscussionAnswered: "number title comment_id url",

	DiscussionUnanswered: "number title subject url",
	DiscussionClosed:     "number title reason subject url",
	DiscussionReopened:   "number title subject url",

	ConversationLocked:   "subject reason url",
	ConversationUnlocked: "subject url",
	InteractionLimited:   "limit until scope url",
	InteractionLifted:    "scope url",

	ContributorNew: "subject url",

	ProposalOpened:   "number title url",
	ProposalUpdated:  "number title url",
	ProposalMerged:   "number title tx url",
	ProposalClosed:   "number title reason url",
	ProposalReopened: "number title url",

	ProposalAutoMergeCanceled: "number title reason url",
	ReleasePublished:          "name title tx prerelease discussion url",
	ReleaseWithdrawn:          "name tx trunk reason url",
	ReleaseRestored:           "name tx trunk url",
	ReleaseEdited:             "name title tx prerelease changed url",
	TrunkCreated:              "name origin url",
	TrunkClosed:               "name grafted_to reason url",
	MarkerCreated:             "name kind tx trunk reason url",
	MarkerMoved:               "name tx trunk reason url",
	MarkerDeleted:             "name trunk reason url",
	CheckReported:             "tx name state summary url",
	PackagePublished:          "name format version tx url",
	PackageRetracted:          "name format version url",
	Deployment:                "id environment action state tx rollback url",
	EnvironmentLocked:         "environment reason url",
	EnvironmentUnlocked:       "environment url",
	AnalysisSecurity:          "tx count critical high tool url",
	AnalysisRegression:        "tx what count tool before after url",

	QuestionAsked:    "id agent blocked issue state url",
	QuestionAnswered: "id agent blocked issue state answered_by url",

	QueueAdded:      "number priority needs url",
	QueueExhausted:  "number agent tries max_tries url",
	QueueDrained:    "done exhausted url",
	AgentStopped:    "agent reason tx url",
	AgentErrandRead: "id agent by url",
	AgentStuck:      "agent url",
	SwarmStalled:    "alert title detail since url",
	SwarmRecovered:  "alert title since url",

	ProjectVisibility: "from to agent responsible url",
	ProjectArchived:   "agent responsible url",
	ProjectReopened:   "agent responsible url",
	ProjectRenamed:    "from to agent responsible url",
	ProjectForked:     "agent responsible url",
	SiteEnabled:       "agent responsible url",
	SiteDisabled:      "agent responsible url",

	ProjectCited:       "kind key source_project source_kind source_key source_url agent responsible url",
	TokenUsageReported: "entries total_tokens agent responsible url",
	TokenUsageDeleted:  "count agent responsible url",

	ProjectDerived: "derived_project derived_url agent responsible url",
	WikiCreated:    "page slug title agent responsible url",
	WikiEdited:     "page slug title agent responsible url",
	WikiDeleted:    "page agent responsible url",
	WikiRestored:   "page slug title agent responsible url",

	IncidentNoteAdded:   "id note_id trunk agent responsible url",
	IncidentNoteDeleted: "id note_id trunk agent responsible url",

	PlanCreated:    "number tasks url",
	PlanCompleted:  "number total url",
	TaskFinished:   "id task tx state url",
	TaskHeld:       "task tx url",
	QueueTaken:     "number agent until url",
	QueueReleased:  "number agent outcome tries max_tries url",
	QueueRelayed:   "number agent tries max_tries url",
	QueueFailed:    "number agent outcome tx tries max_tries url",
	QueueRemoved:   "number agent url",
	QueueUnmatched: "number reason url",
	QueueCapped:    "number agent declared_tokens max_tokens minutes max_minutes released url",
	AgentResumed:   "agent reason url",
	AgentContained: "agent url",

	WebhookPaused:    "id reason failures url",
	PushMirrorPaused: "reason url",
}

// sample arma el evento de muestra de un tipo.
func (s *Service) sample(event string) Envelope {
	url := s.baseURL + "/tu-org/muestra"
	values := map[string]any{
		"alert": "no_land", "detail": "Mira en Enjambre lo atascado.", "since": "2026-01-02T03:00:00Z", // idioma: no
		"action": "requested", "agent": "agente-de-muestra", "answered_by": "persona-de-muestra", "blocked": true, "issue": 7, "body": "Comentario de muestra con \"comillas\"\ny dos líneas.", // idioma: no
		"by": "revisora-de-muestra", "comment_id": "00000000-0000-0000-0000-000000000002", "duration_ms": 5300, "environment": "produccion",
		"format": "npm", "from": 2, "to": 142, "hook_id": "00000000-0000-0000-0000-000000000001", "id": "muestra-1", "kind": "bug", "message": "Prueba de jighub", // idioma: no
		"motive": "Arregla el cálculo del total", "name": "muestra", "number": 7, "prerelease": false, "reason": "completed", // idioma: no
		"revert_tx": 143, "rollback": false, "scope": "affected", "state": "success",
		"subject": map[string]any{"kind": "issue", "key": "7", "title": "El total no cuadra"}, // idioma: no
		"needs":   []string{"go"}, "priority": "normal", "tries": 3, "max_tries": 3,
		"summary": "Falló una prueba del total", "suspects": []int{141, 142}, "task": "Total del pedido", "tests": []string{"TestTotal"}, // idioma: no
		"responsible": "persona-de-muestra", "entries": 3, "total_tokens": 12000, "key": "7",
		"source_project": "tu-org/otro", "source_kind": "issue", "source_key": "4", "source_url": url,
		"text": "Falta una prueba para el redondeo.", "tip": 142, "title": "El total no cuadra", "tx": 142, // idioma: no
		"url": url, "version": "1.2.0", "count": 2, "page": 3, "slug": "muestra", "derived_project": "otra-org/copia", "derived_url": url, "critical": 1, "high": 1, "tool": "herramienta de muestra", // idioma: no
	}
	values["who"], values["who_kind"], values["verdict"], values["label"] = "revisora-de-muestra", "user", "approve", "urgente"
	values["changed"] = []string{"title", "notes"}
	values["note_id"] = 5
	values["tasks"], values["total"], values["outcome"], values["until"] = 4, 4, "soltado", "2026-01-02T15:00:00Z"
	values["moved_to"], values["moved_number"] = "tu-org/destino", 12
	values["done"], values["exhausted"] = 12, 1
	values["failures"] = 5
	values["declared_tokens"], values["max_tokens"], values["minutes"], values["max_minutes"], values["released"] = 52000, 50000, 34, 60, false
	values["starts_at"], values["ends_at"] = "2026-01-02T18:00:00Z", "2026-01-05T08:00:00Z"
	switch event {
	case WebhookPaused:
		values["reason"] = PausedFailures
	case PushMirrorPaused:
		values["reason"] = "auth"
	case IncidentOpened, IncidentClosed, Revert:
		values["trunk"] = ""
	case TrunkLand, TrunkGreen, TrunkRed:
		values["trunk"] = "v1"
	case ApprovalDecided:
		values["state"] = "landed"
	case ReleaseWithdrawn:
		values["reason"] = "Pierde datos al actualizar" // idioma: no
	case TrunkCreated, TrunkClosed:
		values["name"], values["origin"], values["grafted_to"], values["reason"] = "v1", "principal@142", "principal", "Se publicó la 1.0" // idioma: no
	case MarkerCreated, MarkerMoved, MarkerDeleted:
		values["name"], values["kind"], values["trunk"], values["reason"] = "estable", "moving", "", "Probado en preproducción" // idioma: no
	case FreezeCreated, FreezeEnded:
		values["trunk"], values["reason"] = "", "Fin de semana largo" // idioma: no
	case FreezePassRequested:
		values["freeze_id"] = "00000000-0000-0000-0000-0000000000bb"
	case FreezePassDecided:
		values["freeze_id"], values["state"] = "00000000-0000-0000-0000-0000000000bb", "approved"
		values["expires_at"] = "2026-01-02T19:00:00Z"
	case DiscussionCreated:
		values["release"] = "v1.2.0"
	case ReleasePublished:
		values["discussion"] = 8
	case InteractionLimited:
		values["limit"], values["until"], values["scope"] = "miembros", "2026-01-02T15:00:00Z", "organization"
	case InteractionLifted:
		values["scope"] = "organization"
	case ProjectVisibility:
		values["from"], values["to"] = "private", "public"
	case ProjectRenamed:
		values["from"], values["to"] = "antes", "muestra"
	case AgentStopped:
		values["reason"] = StopBudget
	case QuestionAsked:
		values["state"] = "waiting"
	case QuestionAnswered:
		values["state"] = "answered"
	}
	data := map[string]any{}
	for _, k := range strings.Fields(sampleKeys[event]) {
		data[k] = values[k]
	}
	return Envelope{ID: "00000000-0000-0000-0000-0000000000aa", Type: event, CreatedAt: s.now().UTC(), Org: "tu-org", Actor: "persona-de-muestra",
		Project: &ProjectRef{Slug: "muestra", Name: "Proyecto de muestra", URL: url}, Data: data} // idioma: no
}
