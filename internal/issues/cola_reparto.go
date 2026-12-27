package issues

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// A quién le toca cada issue de la cola (docs/diseno/COLA-DE-AGENTES.md): talla, nivel y carpetas. Lo que declara un agente al
// pedir solo reparte, no da permisos ni se comprueba. Las reglas que una persona fija por agente (QueueRules) sí obligan.

const (
	QueueFoldersMax    = 10 // carpetas que toca un issue
	QueueCanFoldersMax = 30 // carpetas que declara un agente al pedir
	QueueRuleMax       = 20 // etiquetas, y carpetas, en las reglas de un agente
	queueFolderLen     = 200
	queueLabelLen      = 50 // como el nombre de una etiqueta

	// QueueAskWindow es cuánto cuenta lo que declaró quien pidió, y cuánto espera un issue sin que nadie pida para decirlo.
	QueueAskWindow = 24 * time.Hour
	// queueAskGrace es cuánto espera lo recién puesto antes de decir que ninguno de los que piden puede tomarlo.
	queueAskGrace = time.Hour
	// QueueAskGrace es ese margen para quien busca dónde puede haber algo así antes de mirar proyecto a proyecto.
	QueueAskGrace = queueAskGrace
)

var (
	ErrQueueSize    = idioma.NuevoError(textos.IssuesETalla)
	ErrQueueLevel   = idioma.NuevoError(textos.IssuesENivel)
	ErrQueueFolder  = idioma.NuevoError(textos.IssuesECarpeta)
	ErrQueueFolders = idioma.NuevoError(textos.IssuesECarpetas)
	ErrQueueLabels  = idioma.NuevoError(textos.IssuesEReglasEtiquetas)

	// La posición es el número que se guarda; la primera, sin decir.
	queueSizes  = []string{"", "pequeña", "mediana", "grande"}
	queueLevels = []string{"", "bajo", "medio", "alto"}
)

func queueStep(words []string, s string, bad error) (int, error) {
	if n := slices.Index(words, strings.ToLower(strings.TrimSpace(s))); n >= 0 {
		return n, nil
	}
	return 0, bad
}

func queueWord(words []string, n int) string {
	if n < 0 || n >= len(words) {
		return ""
	}
	return words[n]
}

// ParseSize lee una talla en palabras; "" es sin decir (0).
func ParseSize(s string) (int, error) { return queueStep(queueSizes, s, ErrQueueSize) }

// ParseLevel lee un nivel en palabras; "" es sin decir (0).
func ParseLevel(s string) (int, error) { return queueStep(queueLevels, s, ErrQueueLevel) }

// SizeLabel es la talla en palabras; "" sin decir.
func SizeLabel(n int) string { return queueWord(queueSizes, n) }

// LevelLabel es el nivel en palabras; "" sin decir.
func LevelLabel(n int) string { return queueWord(queueLevels, n) }

// ParseFolders deja las carpetas como rutas sin barras en los extremos, sin repetir y en orden; vale hasta max. Nunca devuelve
// nil sin error.
func ParseFolders(list []string, max int) ([]string, error) {
	out := []string{}
	for _, v := range list {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		v = strings.Trim(strings.TrimPrefix(v, "./"), "/")
		if v == "" || utf8.RuneCountInString(v) > queueFolderLen || strings.ContainsAny(v, "\\,") || strings.ContainsFunc(v, unicode.IsControl) {
			return nil, ErrQueueFolder
		}
		for _, part := range strings.Split(v, "/") {
			if part == "" || part == "." || part == ".." {
				return nil, ErrQueueFolder
			}
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	if len(out) > max {
		return nil, ErrQueueFolders
	}
	slices.Sort(out)
	return out, nil
}

// SplitList parte lo que se escribe en un campo de carpetas o etiquetas: una por línea o separadas por comas (pueden llevar
// espacios). Nunca devuelve nil.
func SplitList(s string) []string {
	return append([]string{}, strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' })...)
}

// foldersInside dice si todas las carpetas pedidas caen dentro de alguna de las que caben (como jighub_carpetas_dentro).
func foldersInside(asked, allowed []string) bool {
	return !slices.ContainsFunc(asked, func(f string) bool {
		return !slices.ContainsFunc(allowed, func(a string) bool { return f == a || strings.HasPrefix(f, a+"/") })
	})
}

// QueueWants es lo que un issue pide al ponerlo en la cola. Un campo nil deja lo que ya pedía.
type QueueWants struct {
	Needs, Folders []string
	Size, Level    *int
}

// QueueRules es lo que una persona fija a un agente: solo le toca un issue con alguna de esas etiquetas y cuyas carpetas caigan
// todas dentro de esas. Una lista vacía no limita.
type QueueRules struct{ Labels, Folders []string }

// Set dice si hay alguna regla.
func (r QueueRules) Set() bool { return len(r.Labels) > 0 || len(r.Folders) > 0 }

// Text es la regla en una frase; "" sin reglas.
func (r QueueRules) Text() string { return r.TextIn(textos.IssuesEEspanol()) }

// TextIn es Text en el idioma de ctx.
func (r QueueRules) TextIn(ctx context.Context) string {
	var parts []string
	if len(r.Labels) > 0 {
		parts = append(parts, textos.IssuesEReglaEtiquetas.T(ctx, strings.Join(r.Labels, ", ")))
	}
	if len(r.Folders) > 0 {
		parts = append(parts, textos.IssuesEReglaCarpetas.T(ctx, strings.Join(r.Folders, ", ")))
	}
	return strings.Join(parts, textos.IssuesEReglaY.T(ctx))
}

// ParseQueueRules lee las reglas escritas en sus dos campos.
func ParseQueueRules(labels, folders string) (QueueRules, error) {
	r := QueueRules{Labels: []string{}}
	for _, v := range SplitList(labels) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || slices.Contains(r.Labels, v) {
			continue
		}
		if utf8.RuneCountInString(v) > queueLabelLen {
			return r, ErrQueueLabels
		}
		r.Labels = append(r.Labels, v)
	}
	if len(r.Labels) > QueueRuleMax {
		return r, ErrQueueLabels
	}
	slices.Sort(r.Labels)
	var err error
	r.Folders, err = ParseFolders(SplitList(folders), QueueRuleMax)
	return r, err
}

// AgentQueueRules son las reglas de un agente; vacías si no tiene. Las listas nunca son nil.
func (s *Service) AgentQueueRules(ctx context.Context, agent uuid.UUID) (QueueRules, error) {
	none := QueueRules{Labels: []string{}, Folders: []string{}}
	row, err := s.q.AgentQueueRulesGet(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	return QueueRules{Labels: append(none.Labels, row.Labels...), Folders: append(none.Folders, row.Folders...)}, nil
}

// SetAgentQueueRules guarda las reglas de un agente; vacías, las quita. Quién puede (quien gestiona el agente, una persona) lo
// comprueba quien llama.
func (s *Service) SetAgentQueueRules(ctx context.Context, agent, by uuid.UUID, r QueueRules) error {
	if !r.Set() {
		return s.q.AgentQueueRulesDelete(ctx, agent)
	}
	return s.q.AgentQueueRulesPut(ctx, store.AgentQueueRulesPutParams{AgentID: agent, Labels: append([]string{}, r.Labels...),
		Folders: append([]string{}, r.Folders...), UpdatedBy: &by})
}

// Declared deja lo que declara quien pide en su forma y le pone las reglas que le fijó una persona, que no las trae él.
func (s *Service) Declared(ctx context.Context, t Taker) (Taker, error) {
	var err error
	if t.Can, err = ParseSkills(t.Can, QueueCanMax); err != nil {
		return t, err
	}
	if t.Folders, err = ParseFolders(t.Folders, QueueCanFoldersMax); err != nil {
		return t, err
	}
	if t.MaxSize < 0 || t.MaxSize >= len(queueSizes) {
		return t, ErrQueueSize
	}
	if t.Level < 0 || t.Level >= len(queueLevels) {
		return t, ErrQueueLevel
	}
	t.Rules = QueueRules{Labels: []string{}, Folders: []string{}}
	if t.Assignee != nil {
		t.Rules, err = s.AgentQueueRules(ctx, *t.Assignee)
	}
	return t, err
}

// fits dice si el issue encaja con lo que declaró t y con sus reglas (las mismas condiciones que QueueNext).
func (i QueueItem) fits(t Taker) bool {
	if slices.ContainsFunc(i.Needs, func(n string) bool { return !slices.Contains(t.Can, n) }) {
		return false
	}
	if len(t.Folders) > 0 && !foldersInside(i.Folders, t.Folders) {
		return false
	}
	if t.MaxSize > 0 && i.Size > t.MaxSize || i.Level > t.Level {
		return false
	}
	if len(t.Rules.Folders) > 0 && (len(i.Folders) == 0 || !foldersInside(i.Folders, t.Rules.Folders)) {
		return false
	}
	return len(t.Rules.Labels) == 0 || slices.ContainsFunc(i.Labels, func(l string) bool { return slices.Contains(t.Rules.Labels, l) })
}

// QueueAsked anota lo que declaró quien pide en este proyecto, para saber qué issues no puede tomar nadie. t ya pasó por
// Declared.
func (s *Service) QueueAsked(ctx context.Context, p conv.Project, t Taker) error {
	if t.Actor.UserID == nil {
		return ErrQueueAgent
	}
	now := s.Now()
	if err := s.q.QueueAskersForget(ctx, store.QueueAskersForgetParams{ProjectID: p.ID, Since: queueTime(now.Add(-QueueAskWindow))}); err != nil {
		return err
	}
	return s.q.QueueAskedPut(ctx, store.QueueAskedPutParams{ProjectID: p.ID, UserID: *t.Actor.UserID, Agent: strings.ToLower(t.Agent), AssigneeID: t.Assignee,
		Can: append([]string{}, t.Can...), Folders: append([]string{}, t.Folders...), MaxSize: int16(t.MaxSize), Level: int16(t.Level), Now: queueTime(now)})
}

// Asker es alguien que pidió tarea hace poco: lo que declaró (Taker, sin Actor, Owner ni Assignee) y con qué cuenta.
type Asker struct {
	Taker    Taker
	User     uuid.UUID  // la cuenta con la que pidió
	Assignee *uuid.UUID // la cuenta de su agente, si la tiene
}

// Askers son quienes pidieron tarea en la última QueueAskWindow, con las reglas que tenga ahora su agente.
func (s *Service) Askers(ctx context.Context, project uuid.UUID) ([]Asker, error) {
	return askersOf(ctx, s.q, project, s.Now())
}

func askersOf(ctx context.Context, q store.Querier, project uuid.UUID, now time.Time) ([]Asker, error) {
	rows, err := q.QueueAskers(ctx, store.QueueAskersParams{ProjectID: project, Since: queueTime(now.Add(-QueueAskWindow))})
	if err != nil {
		return nil, err
	}
	out := make([]Asker, len(rows))
	for k, r := range rows {
		out[k] = Asker{User: r.UserID, Assignee: r.AssigneeID, Taker: Taker{Agent: r.Agent, Can: r.Can, Folders: r.Folders,
			MaxSize: int(r.MaxSize), Level: int(r.Level), Rules: QueueRules{Labels: r.RuleLabels, Folders: r.RuleFolders}}}
	}
	return out, nil
}

// Lo que se pone en Unmatched; UnmatchedIn lo dice en otro idioma.
const (
	unmatchedNobody  = "ningún agente ha pedido tarea en 24 horas"
	unmatchedNoneCan = "ninguno de los agentes que han pedido en 24 horas puede tomarlo"
)

// askerOff dice si a quien pidió ya no se le reparte, por lo mismo que mira internal/porque: su agente está desactivado o la
// cuenta con la que pidió no puede trabajar en el proyecto.
func askerOff(ctx context.Context, q store.Querier, access AccessCheck, project uuid.UUID, a Asker) (bool, error) {
	if a.Assignee != nil {
		u, err := q.GetUser(ctx, *a.Assignee)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if err == nil && AccountOff(u) {
			return true, nil
		}
	}
	return !access.Works(ctx, a.User, project), nil
}

// markUnmatched pone Unmatched en lo libre que ninguno de los que han pedido hace poco puede tomar. Quien ya no puede trabajar
// aquí (askerOff) no puede tomarlo, pero sí pidió: no es «nadie ha pedido».
func markUnmatched(ctx context.Context, q store.Querier, access AccessCheck, project uuid.UUID, items []QueueItem, now time.Time) error {
	asked, err := askersOf(ctx, q, project, now)
	if err != nil {
		return err
	}
	// Solo se comprueba a quien podría llevarse algo, y una vez.
	off := map[int]bool{}
	anyTakes := func(i QueueItem) (bool, error) {
		for k, a := range asked {
			if !i.TakeableBy(a.Taker) {
				continue
			}
			gone, known := off[k]
			if !known {
				var err error
				if gone, err = askerOff(ctx, q, access, project, a); err != nil {
					return false, err
				}
				off[k] = gone
			}
			if !gone {
				return true, nil
			}
		}
		return false, nil
	}
	for k := range items {
		i := &items[k]
		// Lo tomado o lo que ya no se reparte por otra causa tiene su propio motivo.
		if i.Holder != "" || i.Waiting() != "" {
			continue
		}
		switch waited := now.Sub(i.AddedAt); {
		case len(asked) == 0:
			if waited >= QueueAskWindow {
				i.Unmatched = unmatchedNobody
			}
		case waited >= queueAskGrace:
			takes, err := anyTakes(*i)
			if err != nil {
				return err
			}
			if !takes {
				i.Unmatched = unmatchedNoneCan
			}
		}
	}
	return nil
}

// QueueUnmatched son los issues de la cola de un proyecto que nadie puede tomar (para «me toca revisar»). Solo lee: lo caducado
// lo devuelve quien mira o toca la cola, y aquí no cuentan los bloqueos puestos desde otro proyecto.
func QueueUnmatched(ctx context.Context, q store.Querier, access AccessCheck, project uuid.UUID, now time.Time) ([]QueueItem, error) {
	rows, err := q.QueueList(ctx, store.QueueListParams{ProjectID: project, CrossReadable: []uuid.UUID{}})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	limits, err := queueLimits(ctx, q, project)
	if err != nil {
		return nil, err
	}
	items := queueItems(rows, limits)
	if err := markPlanPauses(ctx, q, project, items); err != nil {
		return nil, err
	}
	if err := markCaps(ctx, q, project, items, now); err != nil {
		return nil, err
	}
	if err := markUnmatched(ctx, q, access, project, items, now); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(i QueueItem) bool { return i.Unmatched == "" }), nil
}
