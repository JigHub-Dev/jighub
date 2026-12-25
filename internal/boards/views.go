package boards

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// Tipos de vista.
const (
	LayoutTable   = "table"
	LayoutBoard   = "board"
	LayoutRoadmap = "roadmap"
)

// Layouts son los tipos de vista en el orden en que se ofrecen.
var Layouts = []string{LayoutTable, LayoutBoard, LayoutRoadmap}

// LayoutLabel es el tipo de vista en palabras.
func LayoutLabel(l string) string {
	switch l {
	case LayoutTable:
		return "Tabla"
	case LayoutBoard:
		return "Tablero"
	case LayoutRoadmap:
		return "Cronograma"
	}
	return l
}

// Columnas integradas: siempre están, no se guardan y no se editan en la celda.
const (
	ColTitle     = "titulo"
	ColRef       = "ref"
	ColStatus    = "estado"
	ColAssignees = "asignados"
	ColLabels    = "etiquetas"
	ColMilestone = "hito"
	ColProject   = "proyecto"
	ColKind      = "tipo"       // la clase; la clave es la que ya llevan las vistas guardadas
	ColType      = "tipo_issue" // el tipo de la organización
	ColColumn    = "columna"
)

// Builtins son las columnas integradas: la clave que se guarda, su nombre en la API, MCP y `jh`, y el de la interfaz.
var Builtins = []struct{ Key, Name, Label string }{
	{ColTitle, "title", "Título"},
	{ColStatus, "state", "Abierto o cerrado"},
	{ColAssignees, "assignees", "Asignados"},
	{ColLabels, "labels", "Etiquetas"},
	{ColMilestone, "milestone", "Hito"},
	{ColProject, "project", "Proyecto"},
	{ColType, "type", "Tipo"},
	{ColKind, "kind", "Clase"},
	{ColColumn, "column", "Columna del issue"},
}

// ViewConfig es lo que guarda una vista. Las claves de campo son las integradas o el id de un campo propio.
type ViewConfig struct {
	Columns []string `json:"columns,omitempty"` // Tabla: columnas visibles, en orden
	Sort    string   `json:"sort,omitempty"`    // Tabla: clave del campo por el que se ordena
	Desc    bool     `json:"desc,omitempty"`
	Group   string   `json:"group,omitempty"`  // Tabla: agrupar por una clave
	Filter  string   `json:"filter,omitempty"` // la sintaxis de búsqueda de issues más «campo:valor»
	Field   string   `json:"field,omitempty"`  // Tablero: campo de selección o iteración que da las columnas; Cronograma: campo de iteración
	Dates   string   `json:"dates,omitempty"`  // Cronograma: campo de fecha (fin) de cada ítem; «ninguno» no usa ninguno
	Start   string   `json:"start,omitempty"`  // Cronograma: campo de fecha de inicio de cada ítem; vacío, ninguno
	Scale   string   `json:"scale,omitempty"`  // Cronograma: weeks (por defecto) o months
}

// NoDates es el valor de ViewConfig.Dates para una hoja de ruta sin hitos.
const NoDates = "ninguno"

// JSON es la configuración lista para guardar.
func (c ViewConfig) JSON() []byte {
	b, _ := json.Marshal(c)
	return b
}

// View es una vista guardada.
type View struct {
	ID       uuid.UUID
	BoardID  uuid.UUID
	Name     string
	Layout   string
	Position int
	Config   ViewConfig
	// Personal es una vista propia de quien mira (mias.go): solo ella la ve.
	Personal bool
}

func viewOf(r store.BoardView) View {
	v := View{ID: r.ID, BoardID: r.BoardID, Name: r.Name, Layout: r.Layout, Position: int(r.Position)}
	_ = json.Unmarshal(r.Config, &v.Config)
	return v
}

// Views devuelve las vistas guardadas del tablero.
func (s *Service) Views(ctx context.Context, b Board) ([]View, error) {
	rows, err := s.q.ListBoardViews(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(rows))
	for _, r := range rows {
		out = append(out, viewOf(r))
	}
	return out, nil
}

func cleanViewName(n string) (string, error) {
	n = cleanName(n, 40)
	if n == "" {
		return "", ErrViewName
	}
	return n, nil
}

func validLayout(l string) bool {
	for _, x := range Layouts {
		if x == l {
			return true
		}
	}
	return false
}

// AddView guarda una vista nueva.
func (s *Service) AddView(ctx context.Context, b Board, name, layout string, cfg ViewConfig) (View, error) {
	if err := s.open(b); err != nil {
		return View{}, err
	}
	name, err := cleanViewName(name)
	if err != nil {
		return View{}, err
	}
	if !validLayout(layout) {
		return View{}, ErrLayout
	}
	if !ValidScale(cfg.Scale) {
		return View{}, ErrScale
	}
	r, err := s.q.InsertBoardView(ctx, store.InsertBoardViewParams{BoardID: b.ID, Name: name, Layout: layout, Config: cfg.JSON()})
	return viewOf(r), err
}

// UpdateView cambia nombre, tipo y configuración de una vista.
func (s *Service) UpdateView(ctx context.Context, b Board, id uuid.UUID, name, layout string, cfg ViewConfig) (View, error) {
	if err := s.open(b); err != nil {
		return View{}, err
	}
	name, err := cleanViewName(name)
	if err != nil {
		return View{}, err
	}
	if !validLayout(layout) {
		return View{}, ErrLayout
	}
	if !ValidScale(cfg.Scale) {
		return View{}, ErrScale
	}
	r, err := s.q.UpdateBoardView(ctx, store.UpdateBoardViewParams{BoardID: b.ID, ID: id, Name: name, Layout: layout, Config: cfg.JSON()})
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, ErrView
	}
	return viewOf(r), err
}

// DeleteView borra una vista. Siempre queda al menos una. La que borra un agente queda en la papelera.
func (s *Service) DeleteView(ctx context.Context, b Board, by authz.Actor, id uuid.UUID) error {
	if err := s.open(b); err != nil {
		return err
	}
	vs, err := s.q.ListBoardViews(ctx, b.ID)
	if err != nil {
		return err
	}
	isIt := func(v store.BoardView) bool { return v.ID == id }
	if !slices.ContainsFunc(vs, isIt) {
		return nil // no es de este tablero o ya no está: borrar no cambia nada
	}
	return s.discard(ctx, b, by, papelera.BoardView, id, func(ctx context.Context, q *store.Queries) error {
		// Se cuenta con el tablero bloqueado: de dos borrados a la vez, el segundo ve lo que dejó el primero.
		if _, err := q.LockBoardRow(ctx, b.ID); err != nil {
			return err
		}
		left, err := q.ListBoardViews(ctx, b.ID)
		if err != nil {
			return err
		}
		if len(left) <= 1 && slices.ContainsFunc(left, isIt) {
			return ErrLastView
		}
		return q.DeleteBoardView(ctx, store.DeleteBoardViewParams{BoardID: b.ID, ID: id})
	})
}

// ---------- automatización ----------

// Eventos de la automatización.
const (
	TriggerAdded    = "added"
	TriggerClosed   = "closed"
	TriggerReopened = "reopened"
	TriggerAssigned = "assigned"
	TriggerProposed = "proposed" // se abre una propuesta que lo cerraría
)

// Triggers son los eventos en el orden en que se ofrecen.
var Triggers = []string{TriggerAdded, TriggerAssigned, TriggerProposed, TriggerClosed, TriggerReopened}

// TriggerLabel dice el evento en palabras.
func TriggerLabel(t string) string {
	switch t {
	case TriggerAdded:
		return "Cuando se añade un issue"
	case TriggerClosed:
		return "Cuando se cierra un issue (también por un «fixes #N»)"
	case TriggerReopened:
		return "Cuando se reabre un issue"
	case TriggerAssigned:
		return "Cuando se asigna un issue abierto"
	case TriggerProposed:
		return "Cuando se abre una propuesta que lo cerraría («fixes #N»)"
	}
	return t
}

// Rule es una regla: ante un evento, un campo de selección pasa a una opción.
type Rule struct {
	Trigger  string
	FieldID  uuid.UUID
	OptionID uuid.UUID
}

// Rules devuelve las reglas del tablero.
func (s *Service) Rules(ctx context.Context, b Board) ([]Rule, error) {
	rows, err := s.q.ListBoardRules(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Rule, 0, len(rows))
	for _, r := range rows {
		out = append(out, Rule{Trigger: r.Trigger, FieldID: r.FieldID, OptionID: r.OptionID})
	}
	return out, nil
}

// SetRule fija la regla de un evento. La opción debe ser del campo y el campo de selección.
func (s *Service) SetRule(ctx context.Context, b Board, trigger string, fieldID, optionID uuid.UUID) error {
	if err := s.open(b); err != nil {
		return err
	}
	if !has(Triggers, trigger) {
		return ErrTrigger
	}
	f, err := s.q.GetBoardField(ctx, store.GetBoardFieldParams{BoardID: b.ID, ID: fieldID})
	if err != nil || f.Kind != KindSelect {
		return ErrRule
	}
	o, err := s.q.GetBoardOption(ctx, store.GetBoardOptionParams{BoardID: b.ID, ID: optionID})
	if err != nil || o.FieldID != fieldID {
		return ErrRule
	}
	return s.q.UpsertBoardRule(ctx, store.UpsertBoardRuleParams{BoardID: b.ID, Trigger: trigger, FieldID: fieldID, OptionID: optionID})
}

// ClearRule quita la regla de un evento.
func (s *Service) ClearRule(ctx context.Context, b Board, trigger string) error {
	if err := s.open(b); err != nil {
		return err
	}
	if !has(Triggers, trigger) {
		return ErrTrigger
	}
	return s.q.DeleteBoardRule(ctx, store.DeleteBoardRuleParams{BoardID: b.ID, Trigger: trigger})
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

type noRulesKey struct{}

// WithoutRules marca lo que hace una regla automática (internal/automations): a eso no se le aplican las reglas del tablero,
// para que una regla no dispare otra.
func WithoutRules(ctx context.Context) context.Context {
	return context.WithValue(ctx, noRulesKey{}, true)
}

// applyRule pone el valor que dice la regla del evento, si hay.
func (s *Service) applyRule(ctx context.Context, q store.Querier, boardID, itemID uuid.UUID, trigger, by string) error {
	if off, _ := ctx.Value(noRulesKey{}).(bool); off {
		return nil
	}
	rules, err := q.ListBoardRules(ctx, boardID)
	if err != nil {
		return err
	}
	for _, r := range rules {
		if r.Trigger != trigger {
			continue
		}
		opt := r.OptionID
		return q.UpsertBoardValue(ctx, store.UpsertBoardValueParams{ItemID: itemID, FieldID: r.FieldID, OptionID: &opt, UpdatedBy: by})
	}
	return nil
}

const automation = "automatización"

// OnIssueState lo llama el servicio de issues cuando un issue se cierra o se reabre (a mano, por lote o por un land:
// los ítems que lo tienen en tableros abiertos aplican la regla «al cerrar» o «al reabrir», una sola vez por cambio.
func (s *Service) OnIssueState(ctx context.Context, projectID uuid.UUID, number int, state string) error {
	rows, err := s.q.ItemsOfIssue(ctx, store.ItemsOfIssueParams{ProjectID: &projectID, IssueNumber: ptrInt(number)})
	if err != nil {
		return err
	}
	var errs []error // un ítem que falla no deja sin regla a los de los demás tableros
	for _, r := range rows {
		errs = append(errs, s.react(ctx, r.BoardID, r.ID, r.SeenState, state))
	}
	return errors.Join(errs...)
}

func ptrInt(n int) *int32 { v := int32(n); return &v }

// OnIssueAssigned aplica la regla «al asignar» a los ítems del issue en tableros abiertos. Las reglas de un tablero solo
// cambian valores del tablero, nunca el issue: no se encadenan.
func (s *Service) OnIssueAssigned(ctx context.Context, projectID uuid.UUID, number int) error {
	return s.onIssue(ctx, projectID, number, TriggerAssigned)
}

// OnIssueProposed aplica la regla «al proponer»: se abrió una propuesta que cerraría el issue. Quién puede moverlo así lo
// decide quien llama.
func (s *Service) OnIssueProposed(ctx context.Context, projectID uuid.UUID, number int) error {
	return s.onIssue(ctx, projectID, number, TriggerProposed)
}

func (s *Service) onIssue(ctx context.Context, projectID uuid.UUID, number int, trigger string) error {
	rows, err := s.q.ItemsOfIssue(ctx, store.ItemsOfIssueParams{ProjectID: &projectID, IssueNumber: ptrInt(number)})
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range rows {
		errs = append(errs, s.applyRule(ctx, s.q, r.BoardID, r.ID, trigger, automation))
	}
	return errors.Join(errs...)
}

func (s *Service) react(ctx context.Context, boardID, itemID uuid.UUID, seen *string, state string) error {
	if seen != nil && *seen == state {
		return nil
	}
	trig := TriggerReopened
	if state == "closed" {
		trig = TriggerClosed
	}
	if trig == TriggerReopened {
		if err := s.unarchive(ctx, itemID); err != nil {
			return err
		}
	}
	// La primera vez que se ve un ítem (sin estado visto) solo se anota; no hay cambio que aplicar.
	if seen != nil {
		if err := s.applyRule(ctx, s.q, boardID, itemID, trig, automation); err != nil {
			return err
		}
	}
	return s.q.SetItemSeenState(ctx, store.SetItemSeenStateParams{ID: itemID, SeenState: &state})
}

// Reconcile aplica las reglas a los ítems cuyo issue cambió de estado sin que nadie avisara (red de seguridad de OnIssueState).
func (s *Service) Reconcile(ctx context.Context, b Board) error {
	rows, err := s.q.ItemsToReconcile(ctx, b.ID)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range rows {
		errs = append(errs, s.react(ctx, b.ID, r.ID, r.SeenState, r.IssueState))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return s.archiveOld(ctx, b) // después de las reglas: lo recién cerrado primero cambia de columna
}

// ---------- fecha de hoy ----------

// Today es hoy a medianoche UTC (las iteraciones se piensan en días, no en horas).
func (s *Service) Today() time.Time {
	n := s.Now().UTC()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

var _ = strings.TrimSpace
