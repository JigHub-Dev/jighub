package boards

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// Tipos de campo propio.
const (
	KindText      = "text"
	KindNumber    = "number"
	KindDate      = "date"
	KindSelect    = "select"
	KindIteration = "iteration"
)

// Kinds son los tipos de campo, en el orden en que se ofrecen.
var Kinds = []string{KindText, KindNumber, KindDate, KindSelect, KindIteration}

// KindLabel es el tipo de campo en palabras.
func KindLabel(k string) string {
	switch k {
	case KindText:
		return "Texto"
	case KindNumber:
		return "Número"
	case KindDate:
		return "Fecha"
	case KindSelect:
		return "Selección"
	case KindIteration:
		return "Iteración"
	}
	return k
}

// Palette son los colores que se reparten a las opciones nuevas cuando no se elige uno.
var Palette = []string{"2f6fed", "1a8754", "b7791f", "c2410c", "7c3aed", "0e7490", "be185d", "6b7280"}

var hexColor = regexp.MustCompile(`^[0-9a-f]{6}$`)

// Option es una opción de un campo de selección.
type Option struct {
	ID          uuid.UUID
	FieldID     uuid.UUID
	Name        string
	Color       string
	Description string
	Position    int
	Limit       int  // elementos que caben en la columna antes de avisar; 0: sin límite
	ClosesIssue bool // llegar a esta columna cierra el issue (llegada.go)
}

// Iteration es un tramo de tiempo de un campo de iteración.
type Iteration struct {
	ID       uuid.UUID
	FieldID  uuid.UUID
	Title    string
	Start    time.Time
	Days     int
	Position int
	Limit    int // como Option.Limit
}

// End es el último día de la iteración (incluido).
func (i Iteration) End() time.Time { return i.Start.AddDate(0, 0, i.Days-1) }

// After es el primer día de la iteración siguiente.
func (i Iteration) After() time.Time { return i.Start.AddDate(0, 0, i.Days) }

// Contains dice si el día cae dentro de la iteración.
func (i Iteration) Contains(day time.Time) bool {
	d := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
	return !d.Before(i.Start) && d.Before(i.After())
}

// Field es un campo propio con sus opciones o iteraciones.
type Field struct {
	ID         uuid.UUID
	BoardID    uuid.UUID
	Name       string
	Kind       string
	Position   int
	IterDays   int
	IterStart  time.Time
	Options    []Option
	Iterations []Iteration
}

// Option busca una opción por id.
func (f Field) Option(id uuid.UUID) (Option, bool) {
	for _, o := range f.Options {
		if o.ID == id {
			return o, true
		}
	}
	return Option{}, false
}

// Iteration busca una iteración por id.
func (f Field) Iteration(id uuid.UUID) (Iteration, bool) {
	for _, i := range f.Iterations {
		if i.ID == id {
			return i, true
		}
	}
	return Iteration{}, false
}

// Selectable dice si el campo reparte los ítems en columnas (selección o iteración).
func (f Field) Selectable() bool { return f.Kind == KindSelect || f.Kind == KindIteration }

// Value es el valor de un campo en un ítem. Sin valor, el ítem no tiene fila.
type Value struct {
	Kind        string
	Text        string
	Number      float64
	Date        time.Time
	OptionID    uuid.UUID
	IterationID uuid.UUID
}

func fieldOf(r store.BoardField) Field {
	f := Field{ID: r.ID, BoardID: r.BoardID, Name: r.Name, Kind: r.Kind, Position: int(r.Position), IterStart: dateOf(r.IterStart)}
	if r.IterDays != nil {
		f.IterDays = int(*r.IterDays)
	}
	return f
}

func optionOf(r store.BoardOption) Option {
	return Option{ID: r.ID, FieldID: r.FieldID, Name: r.Name, Color: r.Color, Description: r.Description, Position: int(r.Position), Limit: limitOf(r.ItemLimit), ClosesIssue: r.ClosesIssue}
}

// limitOf es el límite de una columna; 0 si no tiene.
func limitOf(v *int32) int {
	if v == nil {
		return 0
	}
	return int(*v)
}

func iterationOf(r store.BoardIteration) Iteration {
	return Iteration{ID: r.ID, FieldID: r.FieldID, Title: r.Title, Start: dateOf(r.StartOn), Days: int(r.Days), Position: int(r.Position), Limit: limitOf(r.ItemLimit)}
}

// Fields devuelve los campos propios del tablero, con sus opciones e iteraciones.
func (s *Service) Fields(ctx context.Context, b Board) ([]Field, error) {
	rows, err := s.q.ListBoardFields(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	opts, err := s.q.ListBoardOptions(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	its, err := s.q.ListBoardIterations(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Field, 0, len(rows))
	idx := map[uuid.UUID]int{}
	for _, r := range rows {
		idx[r.ID] = len(out)
		out = append(out, fieldOf(r))
	}
	for _, o := range opts {
		if i, ok := idx[o.FieldID]; ok {
			out[i].Options = append(out[i].Options, optionOf(o))
		}
	}
	for _, it := range its {
		if i, ok := idx[it.FieldID]; ok {
			out[i].Iterations = append(out[i].Iterations, iterationOf(it))
		}
	}
	return out, nil
}

// OptionInput describe una opción nueva.
type OptionInput struct {
	Name        string
	Color       string // seis cifras hexadecimales; vacío reparte la paleta
	Description string
	Closes      *bool // solo al cambiarla: si llegar a ella cierra el issue; nil lo deja como está
}

// FieldInput describe un campo nuevo.
type FieldInput struct {
	Name    string
	Kind    string
	Options []OptionInput // selección
	// Iteración: la primera empieza en IterStart, cada una dura IterDays y se generan IterCount seguidas (por defecto 6).
	IterStart time.Time
	IterDays  int
	IterCount int
}

func cleanName(n string, max int) string {
	n = strings.Join(strings.Fields(n), " ")
	if len([]rune(n)) > max {
		n = string([]rune(n)[:max])
	}
	return n
}

func validFieldName(n string) bool {
	return n != "" && len([]rune(n)) <= 40 && !strings.ContainsAny(n, "\":\r\n\t")
}

func isUnique(err error) bool { return store.IsUnique(err) }

// AddField crea un campo propio. Una selección puede nacer con opciones; una iteración nace con sus primeras iteraciones.
func (s *Service) AddField(ctx context.Context, b Board, in FieldInput) (Field, error) {
	if err := s.open(b); err != nil {
		return Field{}, err
	}
	in.Name = cleanName(in.Name, 40)
	if !validFieldName(in.Name) {
		return Field{}, ErrFieldName
	}
	var days *int32
	var start = in.IterStart
	switch in.Kind {
	case KindText, KindNumber, KindDate, KindSelect:
	case KindIteration:
		if in.IterDays < 1 || in.IterDays > 90 {
			return Field{}, ErrIterDays
		}
		d := int32(in.IterDays)
		days = &d
		if start.IsZero() {
			start = s.Now()
		}
		start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	default:
		return Field{}, ErrFieldKind
	}
	var out Field
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		r, err := q.InsertBoardField(ctx, store.InsertBoardFieldParams{BoardID: b.ID, Name: in.Name, Kind: in.Kind, IterDays: days, IterStart: date(start)})
		if err != nil {
			return err
		}
		out = fieldOf(r)
		for i, o := range in.Options {
			if strings.TrimSpace(o.Name) == "" {
				continue
			}
			opt, err := insertOption(ctx, q, r.ID, i, o)
			if isUnique(err) {
				return ErrOptionTaken
			}
			if err != nil {
				return err
			}
			out.Options = append(out.Options, optionOf(opt))
		}
		// Un campo nuevo aparece como columna en las tablas que ya tienen columnas elegidas.
		views, err := q.ListBoardViews(ctx, b.ID)
		if err != nil {
			return err
		}
		for _, row := range views {
			v := viewOf(row)
			if v.Layout != LayoutTable || len(v.Config.Columns) == 0 {
				continue
			}
			v.Config.Columns = append(v.Config.Columns, r.ID.String())
			if _, err := q.UpdateBoardView(ctx, store.UpdateBoardViewParams{BoardID: b.ID, ID: v.ID, Name: v.Name, Layout: v.Layout, Config: v.Config.JSON()}); err != nil {
				return err
			}
		}
		if in.Kind == KindIteration {
			n := in.IterCount
			if n <= 0 {
				n = 6
			}
			if n > 26 {
				n = 26
			}
			for k := 0; k < n; k++ {
				it, err := q.InsertBoardIteration(ctx, store.InsertBoardIterationParams{
					FieldID: r.ID, Title: "Iteración " + strconv.Itoa(k+1), StartOn: date(start.AddDate(0, 0, k*in.IterDays)), Days: int32(in.IterDays)})
				if err != nil {
					return err
				}
				out.Iterations = append(out.Iterations, iterationOf(it))
			}
		}
		return nil
	})
	if isUnique(err) {
		return Field{}, ErrFieldTaken
	}
	if err == nil {
		s.touch(ctx, b)
	}
	return out, err
}

func insertOption(ctx context.Context, q *store.Queries, fieldID uuid.UUID, i int, o OptionInput) (store.BoardOption, error) {
	name := cleanName(o.Name, 40)
	if name == "" {
		return store.BoardOption{}, ErrOptionName
	}
	color := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(o.Color), "#"))
	if color == "" {
		color = Palette[i%len(Palette)]
	}
	if !hexColor.MatchString(color) {
		return store.BoardOption{}, ErrColor
	}
	return q.InsertBoardOption(ctx, store.InsertBoardOptionParams{FieldID: fieldID, Name: name, Color: color, Description: strings.TrimSpace(o.Description)})
}

// RenameField cambia el nombre de un campo.
func (s *Service) RenameField(ctx context.Context, b Board, fieldID uuid.UUID, name string) error {
	if err := s.open(b); err != nil {
		return err
	}
	name = cleanName(name, 40)
	if !validFieldName(name) {
		return ErrFieldName
	}
	_, err := s.q.RenameBoardField(ctx, store.RenameBoardFieldParams{BoardID: b.ID, ID: fieldID, Name: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrField
	}
	if isUnique(err) {
		return ErrFieldTaken
	}
	return err
}

// DeleteField borra un campo con todos sus valores (y las reglas que lo usaban). Lo de un agente queda en la papelera.
func (s *Service) DeleteField(ctx context.Context, b Board, by authz.Actor, fieldID uuid.UUID) error {
	if err := s.open(b); err != nil {
		return err
	}
	if _, err := s.q.GetBoardField(ctx, store.GetBoardFieldParams{BoardID: b.ID, ID: fieldID}); err != nil {
		return ErrField
	}
	s.touch(ctx, b)
	return s.discard(ctx, b, by, papelera.BoardField, fieldID, func(ctx context.Context, q *store.Queries) error {
		return q.DeleteBoardField(ctx, store.DeleteBoardFieldParams{BoardID: b.ID, ID: fieldID})
	})
}

// AddOption añade una opción a un campo de selección.
func (s *Service) AddOption(ctx context.Context, b Board, fieldID uuid.UUID, in OptionInput) (Option, error) {
	if err := s.open(b); err != nil {
		return Option{}, err
	}
	f, err := s.q.GetBoardField(ctx, store.GetBoardFieldParams{BoardID: b.ID, ID: fieldID})
	if err != nil || f.Kind != KindSelect {
		return Option{}, ErrField
	}
	n, _ := s.q.ListBoardOptions(ctx, b.ID)
	cnt := 0
	for _, o := range n {
		if o.FieldID == fieldID {
			cnt++
		}
	}
	return s.addOption(ctx, fieldID, cnt, in)
}

func (s *Service) addOption(ctx context.Context, fieldID uuid.UUID, i int, in OptionInput) (Option, error) {
	var out store.BoardOption
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		var err error
		out, err = insertOption(ctx, q, fieldID, i, in)
		return err
	})
	if isUnique(err) {
		return Option{}, ErrOptionTaken
	}
	return optionOf(out), err
}

// UpdateOption cambia nombre, color y descripción de una opción.
func (s *Service) UpdateOption(ctx context.Context, b Board, optionID uuid.UUID, in OptionInput) (Option, error) {
	if err := s.open(b); err != nil {
		return Option{}, err
	}
	cur, err := s.q.GetBoardOption(ctx, store.GetBoardOptionParams{BoardID: b.ID, ID: optionID})
	if err != nil {
		return Option{}, ErrOption
	}
	name := cleanName(in.Name, 40)
	if name == "" {
		return Option{}, ErrOptionName
	}
	color := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(in.Color), "#"))
	if color == "" {
		color = cur.Color
	}
	if !hexColor.MatchString(color) {
		return Option{}, ErrColor
	}
	var o Option
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		r, err := q.UpdateBoardOption(ctx, store.UpdateBoardOptionParams{ID: optionID, Name: name, Color: color, Description: strings.TrimSpace(in.Description)})
		if isUnique(err) {
			return ErrOptionTaken
		}
		if err != nil {
			return err
		}
		o = optionOf(r)
		if in.Closes == nil {
			return nil
		}
		o.ClosesIssue = *in.Closes
		return q.SetBoardOptionCloses(ctx, store.SetBoardOptionClosesParams{ID: optionID, ClosesIssue: *in.Closes})
	})
	if err != nil {
		return Option{}, err
	}
	if in.Closes != nil {
		s.touch(ctx, b)
	}
	return o, nil
}

// DeleteOption borra una opción: los ítems que la tenían quedan sin valor en ese campo.
func (s *Service) DeleteOption(ctx context.Context, b Board, by authz.Actor, optionID uuid.UUID) error {
	if err := s.open(b); err != nil {
		return err
	}
	if _, err := s.q.GetBoardOption(ctx, store.GetBoardOptionParams{BoardID: b.ID, ID: optionID}); err != nil {
		return ErrOption
	}
	return s.discard(ctx, b, by, papelera.BoardOption, optionID, func(ctx context.Context, q *store.Queries) error {
		return q.DeleteBoardOption(ctx, optionID)
	})
}

// AddIterations añade n iteraciones seguidas a continuación de la última (o desde el inicio del campo si no hay ninguna).
func (s *Service) AddIterations(ctx context.Context, b Board, fieldID uuid.UUID, n int) ([]Iteration, error) {
	if err := s.open(b); err != nil {
		return nil, err
	}
	f, err := s.q.GetBoardField(ctx, store.GetBoardFieldParams{BoardID: b.ID, ID: fieldID})
	if err != nil || f.Kind != KindIteration || f.IterDays == nil {
		return nil, ErrField
	}
	if n < 1 {
		n = 1
	}
	if n > 26 {
		n = 26
	}
	all, err := s.q.ListBoardIterations(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	next := dateOf(f.IterStart)
	count := 0
	for _, it := range all {
		if it.FieldID == fieldID {
			count++
			if after := dateOf(it.StartOn).AddDate(0, 0, int(it.Days)); after.After(next) {
				next = after
			}
		}
	}
	var out []Iteration
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		for k := 0; k < n; k++ {
			it, err := q.InsertBoardIteration(ctx, store.InsertBoardIterationParams{
				FieldID: fieldID, Title: "Iteración " + strconv.Itoa(count+k+1), StartOn: date(next), Days: *f.IterDays})
			if err != nil {
				return err
			}
			out = append(out, iterationOf(it))
			next = next.AddDate(0, 0, int(*f.IterDays))
		}
		return nil
	})
	return out, err
}

// UpdateIteration cambia título, inicio y duración de una iteración.
func (s *Service) UpdateIteration(ctx context.Context, b Board, id uuid.UUID, title string, start time.Time, days int) (Iteration, error) {
	if err := s.open(b); err != nil {
		return Iteration{}, err
	}
	if _, err := s.q.GetBoardIteration(ctx, store.GetBoardIterationParams{BoardID: b.ID, ID: id}); err != nil {
		return Iteration{}, ErrIteration
	}
	title = cleanName(title, 60)
	if title == "" {
		return Iteration{}, ErrIteration
	}
	if days < 1 || days > 90 {
		return Iteration{}, ErrIterDays
	}
	if start.IsZero() {
		return Iteration{}, ErrDate
	}
	r, err := s.q.UpdateBoardIteration(ctx, store.UpdateBoardIterationParams{ID: id, Title: title, StartOn: date(start), Days: int32(days)})
	return iterationOf(r), err
}

// DeleteIteration borra una iteración: sus ítems quedan sin iteración.
func (s *Service) DeleteIteration(ctx context.Context, b Board, by authz.Actor, id uuid.UUID) error {
	if err := s.open(b); err != nil {
		return err
	}
	if _, err := s.q.GetBoardIteration(ctx, store.GetBoardIterationParams{BoardID: b.ID, ID: id}); err != nil {
		return ErrIteration
	}
	return s.discard(ctx, b, by, papelera.BoardIteration, id, func(ctx context.Context, q *store.Queries) error {
		return q.DeleteBoardIteration(ctx, id)
	})
}

// ParseDate lee AAAA-MM-DD.
func ParseDate(v string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(v))
	if err != nil {
		return time.Time{}, ErrDate
	}
	return t, nil
}

// ParseNumber lee un número con punto o coma decimal.
func ParseNumber(v string) (float64, error) {
	n, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(v), ",", "."), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > 1e15 {
		return 0, ErrNumber
	}
	return n, nil
}

// SetValue pone el valor de un campo en un ítem. raw se lee según el tipo del campo: texto, número («2,5»), fecha (AAAA-MM-DD),
// selección (id o nombre de la opción) o iteración (id o título). Vacío quita el valor.
func (s *Service) SetValue(ctx context.Context, b Board, itemID, fieldID uuid.UUID, raw, by string) error {
	if err := s.open(b); err != nil {
		return err
	}
	if _, err := s.q.GetBoardItem(ctx, store.GetBoardItemParams{BoardID: b.ID, ID: itemID}); err != nil {
		return ErrItem
	}
	f, err := s.q.GetBoardField(ctx, store.GetBoardFieldParams{BoardID: b.ID, ID: fieldID})
	if err != nil {
		return ErrField
	}
	return s.setValue(ctx, s.q, b.ID, itemID, f, raw, by)
}

func (s *Service) setValue(ctx context.Context, q store.Querier, boardID, itemID uuid.UUID, f store.BoardField, raw, by string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return q.DeleteBoardValue(ctx, store.DeleteBoardValueParams{ItemID: itemID, FieldID: f.ID})
	}
	p := store.UpsertBoardValueParams{ItemID: itemID, FieldID: f.ID, UpdatedBy: by}
	switch f.Kind {
	case KindText:
		if len([]rune(raw)) > 2000 {
			return ErrValue
		}
		p.TextValue = &raw
	case KindNumber:
		n, err := ParseNumber(raw)
		if err != nil {
			return err
		}
		p.NumberValue = &n
	case KindDate:
		t, err := ParseDate(raw)
		if err != nil {
			return err
		}
		p.DateValue = date(t)
	case KindSelect:
		id, err := s.optionByRaw(ctx, q, boardID, f.ID, raw)
		if err != nil {
			return err
		}
		p.OptionID = &id
	case KindIteration:
		id, err := s.iterationByRaw(ctx, q, boardID, f.ID, raw)
		if err != nil {
			return err
		}
		p.IterationID = &id
	default:
		return ErrFieldKind
	}
	return q.UpsertBoardValue(ctx, p)
}

func (s *Service) optionByRaw(ctx context.Context, q store.Querier, boardID, fieldID uuid.UUID, raw string) (uuid.UUID, error) {
	opts, err := q.ListBoardOptions(ctx, boardID)
	if err != nil {
		return uuid.Nil, err
	}
	id, idErr := uuid.Parse(raw)
	for _, o := range opts {
		if o.FieldID != fieldID {
			continue
		}
		if (idErr == nil && o.ID == id) || strings.EqualFold(o.Name, raw) {
			return o.ID, nil
		}
	}
	return uuid.Nil, ErrOption
}

func (s *Service) iterationByRaw(ctx context.Context, q store.Querier, boardID, fieldID uuid.UUID, raw string) (uuid.UUID, error) {
	its, err := q.ListBoardIterations(ctx, boardID)
	if err != nil {
		return uuid.Nil, err
	}
	id, idErr := uuid.Parse(raw)
	for _, it := range its {
		if it.FieldID != fieldID {
			continue
		}
		if (idErr == nil && it.ID == id) || strings.EqualFold(it.Title, raw) {
			return it.ID, nil
		}
	}
	return uuid.Nil, ErrIteration
}
