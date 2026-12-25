package boards

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// Item es una fila del tablero: un issue (con su estado vivo) o un borrador.
type Item struct {
	ID       uuid.UUID
	Position float64
	AddedBy  string
	AddedAt  time.Time

	Draft bool
	Title string // el del issue, o el del borrador
	Body  string // solo del borrador

	// Del issue (vacíos en un borrador).
	ProjectID   uuid.UUID
	ProjectSlug string
	ProjectName string
	Number      int
	State       string // open | closed
	CloseReason string
	Kind        string // issue | pregunta | idea
	Type        string // tipo de issue de la organización; vacío sin él
	TypeColor   string
	Status      string // todo | doing | review (abierto)
	Accepted    bool   // quien mantiene lo aceptó para contribuir
	Author      string
	AuthorKind  string // user | agent
	Milestone   string
	// El hito del issue y su fecha (cero si no tiene) y los issues abiertos que lo bloquean, todos de su proyecto.
	MilestoneID  uuid.UUID
	MilestoneDue time.Time
	Blockers     []int
	CreatedAt    time.Time
	UpdatedAt    time.Time
	ClosedAt     *time.Time
	Assignees    []issues.Assignee
	Labels       []labels.Label
	// Estimate son los puntos del issue y EstimateLabel cómo se escriben en la escala de su proyecto (internal/issues,
	// estimaciones.go); nil y vacío si está sin estimar o el proyecto no estima.
	Estimate      *int
	EstimateLabel string
	// Due es la fecha límite del issue, AAAA-MM-DD; vacía sin ella.
	Due string

	Values map[uuid.UUID]Value
}

// Open dice si el issue sigue abierto. Un borrador cuenta como abierto: todavía no es nada cerrable.
func (i Item) Open() bool { return i.Draft || i.State == "open" }

// Ref es cómo se escribe: «acuario#12», o «borrador».
func (i Item) Ref() string {
	if i.Draft {
		return "borrador"
	}
	return i.ProjectSlug + "#" + strconv.Itoa(i.Number)
}

// Path es la página del issue; vacío en un borrador.
func (i Item) Path(orgSlug string) string {
	if i.Draft {
		return ""
	}
	return "/" + orgSlug + "/" + i.ProjectSlug + "/issues/" + strconv.Itoa(i.Number)
}

// Data es todo lo que pinta una vista de un tablero: lo que quien mira puede leer.
type Data struct {
	Board  Board
	Fields []Field
	Views  []View
	// Default es la vista en la que quien mira eligió abrir el tablero (WithMine); uuid.Nil, la primera.
	Default uuid.UUID
	Rules   []Rule
	Items   []Item
	// Hidden cuenta los ítems de proyectos que quien mira no puede leer: no se muestran ni se cuentan en las cifras.
	Hidden int
	// visible son los proyectos del tablero que Head dejó ver (tanda.go).
	visible []uuid.UUID
}

// Field busca un campo propio por id.
func (d Data) Field(id uuid.UUID) (Field, bool) {
	for _, f := range d.Fields {
		if f.ID == id {
			return f, true
		}
	}
	return Field{}, false
}

// FieldByName busca un campo propio por nombre (sin distinguir mayúsculas).
func (d Data) FieldByName(name string) (Field, bool) {
	for _, f := range d.Fields {
		if strings.EqualFold(f.Name, name) {
			return f, true
		}
	}
	return Field{}, false
}

// View busca una vista por id.
func (d Data) View(id uuid.UUID) (View, bool) {
	for _, v := range d.Views {
		if v.ID == id {
			return v, true
		}
	}
	return View{}, false
}

// Load lee el tablero completo. readable dice qué proyectos puede leer quien mira: los ítems de los demás no salen.
// Antes de leer aplica las reglas pendientes (un issue que se cerró por un camino que nadie avisó).
func (s *Service) Load(ctx context.Context, b Board, readable func(projectID uuid.UUID) bool) (*Data, error) {
	if !b.Closed() {
		if err := s.Reconcile(ctx, b); err != nil {
			slog.WarnContext(ctx, "tableros: no se pudo poner al día el tablero", "tablero", b.ID, "error", err)
		}
	}
	return s.loadAsIs(ctx, b, readable)
}

// loadAsIs es Load sin ponerse antes al día (reglas y archivado pendientes): no escribe nada.
func (s *Service) loadAsIs(ctx context.Context, b Board, readable func(projectID uuid.UUID) bool) (*Data, error) {
	d, err := s.loadMeta(ctx, b)
	if err != nil {
		return nil, err
	}
	if err := s.loadItems(ctx, d, nil, readable); err != nil {
		return nil, err
	}
	return d, nil
}

// loadMeta lee del tablero todo menos los ítems.
func (s *Service) loadMeta(ctx context.Context, b Board) (*Data, error) {
	d := &Data{Board: b}
	var err error
	if d.Fields, err = s.Fields(ctx, b); err != nil {
		return nil, err
	}
	if d.Views, err = s.Views(ctx, b); err != nil {
		return nil, err
	}
	if d.Rules, err = s.Rules(ctx, b); err != nil {
		return nil, err
	}
	return d, nil
}

// loadItems añade a d los ítems del tablero (only nil: todos), en el orden manual, y cuenta en Hidden los que readable no
// deja ver.
func (s *Service) loadItems(ctx context.Context, d *Data, only []uuid.UUID, readable func(projectID uuid.UUID) bool) error {
	b := d.Board
	rows, err := s.q.ListBoardItems(ctx, store.ListBoardItemsParams{BoardID: b.ID, Solo: only})
	if err != nil {
		return err
	}
	as, err := s.q.ListBoardItemAssignees(ctx, store.ListBoardItemAssigneesParams{BoardID: b.ID, Solo: only})
	if err != nil {
		return err
	}
	byItem := map[uuid.UUID][]issues.Assignee{}
	for _, a := range as {
		byItem[a.ItemID] = append(byItem[a.ItemID], issues.Assignee{Name: a.Name, Kind: a.Kind})
	}
	bl, err := s.q.ListBoardItemBlockers(ctx, store.ListBoardItemBlockersParams{BoardID: b.ID, Solo: only})
	if err != nil {
		return err
	}
	blockers := map[uuid.UUID][]int{}
	for _, x := range bl {
		blockers[x.ItemID] = append(blockers[x.ItemID], int(x.BlockerNumber))
	}
	vals, err := s.q.ListBoardValues(ctx, store.ListBoardValuesParams{BoardID: b.ID, Solo: only})
	if err != nil {
		return err
	}
	values := map[uuid.UUID]map[uuid.UUID]Value{}
	kinds := map[uuid.UUID]string{}
	for _, f := range d.Fields {
		kinds[f.ID] = f.Kind
	}
	for _, v := range vals {
		val := Value{Kind: kinds[v.FieldID]}
		switch {
		case v.TextValue != nil:
			val.Text = *v.TextValue
		case v.NumberValue != nil:
			val.Number = *v.NumberValue
		case v.DateValue.Valid:
			val.Date = dateOf(v.DateValue)
		case v.OptionID != nil:
			val.OptionID = *v.OptionID
		case v.IterationID != nil:
			val.IterationID = *v.IterationID
		}
		if values[v.ItemID] == nil {
			values[v.ItemID] = map[uuid.UUID]Value{}
		}
		values[v.ItemID][v.FieldID] = val
	}
	keys := map[uuid.UUID][]string{} // issues visibles por proyecto, para pedir sus etiquetas de una vez
	for _, r := range rows {
		it := Item{ID: r.ID, Position: r.Position, AddedBy: r.AddedBy, AddedAt: r.AddedAt.Time, Values: values[r.ID]}
		if it.Values == nil {
			it.Values = map[uuid.UUID]Value{}
		}
		if r.ProjectID == nil {
			it.Draft, it.Title, it.Body = true, r.DraftTitle, r.DraftBody
			d.Items = append(d.Items, it)
			continue
		}
		if readable != nil && !readable(*r.ProjectID) {
			d.Hidden++
			continue
		}
		it.ProjectID, it.Number = *r.ProjectID, int(*r.IssueNumber)
		it.ProjectSlug, it.ProjectName = deref(r.ProjectSlug), deref(r.ProjectName)
		it.Title, it.State, it.CloseReason = deref(r.IssueTitle), deref(r.IssueState), deref(r.CloseReason)
		it.Kind, it.Status, it.Author, it.Milestone = deref(r.IssueKind), deref(r.IssueStatus), deref(r.IssueAuthor), deref(r.MilestoneTitle)
		it.AuthorKind, it.Accepted = deref(r.IssueAuthorKind), r.IssueAccepted
		it.Type, it.TypeColor = deref(r.TypeName), deref(r.TypeColor)
		it.CreatedAt, it.UpdatedAt = r.IssueCreatedAt.Time, r.IssueUpdatedAt.Time
		if r.IssueClosedAt.Valid {
			t := r.IssueClosedAt.Time
			it.ClosedAt = &t
		}
		if r.IssueDue.Valid {
			it.Due = r.IssueDue.Time.Format(time.DateOnly)
		}
		if r.EstimateScale != nil && r.IssueEstimate != nil {
			v := int(*r.IssueEstimate)
			it.Estimate, it.EstimateLabel = &v, issues.EstimateLabel(*r.EstimateScale, v)
		}
		it.Assignees = byItem[r.ID]
		it.Blockers = blockers[r.ID]
		if r.MilestoneID != nil {
			it.MilestoneID, it.MilestoneDue = *r.MilestoneID, dateOf(r.MilestoneDue)
		}
		keys[it.ProjectID] = append(keys[it.ProjectID], strconv.Itoa(it.Number))
		d.Items = append(d.Items, it)
	}
	for pid, ks := range keys {
		ls, err := s.labels.ForSubjects(ctx, conv.Project{ID: pid, OrgID: b.OrgID}, "issue", ks)
		if err != nil {
			return err
		}
		for i := range d.Items {
			if d.Items[i].ProjectID == pid && !d.Items[i].Draft {
				d.Items[i].Labels = ls[strconv.Itoa(d.Items[i].Number)]
			}
		}
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ---------- añadir, quitar, convertir ----------

// NewValue es el valor de un campo propio para un ítem que se está añadiendo: entra en la misma transacción que el ítem.
type NewValue struct {
	Field uuid.UUID
	Raw   string
}

func (s *Service) putNew(ctx context.Context, q store.Querier, boardID, itemID uuid.UUID, values []NewValue, by string) error {
	for _, v := range values {
		f, err := q.GetBoardField(ctx, store.GetBoardFieldParams{BoardID: boardID, ID: v.Field})
		if err != nil {
			return ErrField
		}
		if err := s.setValue(ctx, q, boardID, itemID, f, v.Raw, by); err != nil {
			return err
		}
	}
	return nil
}

// AddIssue añade un issue del tablero a la organización. Quien llama comprueba antes que puede leer ese proyecto. Aplica la
// regla «al añadir» y devuelve el id del ítem.
func (s *Service) AddIssue(ctx context.Context, b Board, projectID uuid.UUID, number int, actor conv.Actor, values ...NewValue) (uuid.UUID, error) {
	if err := s.open(b); err != nil {
		return uuid.Nil, err
	}
	if _, err := s.q.ProjectIssueByRef(ctx, store.ProjectIssueByRefParams{ProjectID: projectID, Number: int32(number)}); errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrIssue
	} else if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		max, err := q.BoardMaxPosition(ctx, b.ID)
		if err != nil {
			return err
		}
		n := int32(number)
		row, err := q.InsertBoardIssueItem(ctx, store.InsertBoardIssueItemParams{BoardID: b.ID, ProjectID: &projectID, IssueNumber: &n, Position: max + 1, AddedBy: actor.Name})
		if errors.Is(err, pgx.ErrNoRows) { // ya está: si estaba archivado, añadirlo lo devuelve
			if id, err = s.restore(ctx, b.ID, projectID, number); err != nil {
				return err
			}
			return s.putNew(ctx, q, b.ID, id, values, actor.Name)
		}
		if err != nil {
			return err
		}
		id = row.ID
		if err := s.applyRule(ctx, q, b.ID, row.ID, TriggerAdded, actor.Name); err != nil {
			return err
		}
		return s.putNew(ctx, q, b.ID, row.ID, values, actor.Name)
	})
	if err == nil {
		s.touch(ctx, b)
	}
	return id, err
}

// AddDraft añade un ítem borrador: solo un título (y, si se quiere, unas líneas) que se puede convertir en issue.
func (s *Service) AddDraft(ctx context.Context, b Board, title, body string, actor conv.Actor, values ...NewValue) (uuid.UUID, error) {
	return s.addDraft(ctx, b, title, body, actor, func(ctx context.Context, q store.Querier, id uuid.UUID) error {
		return s.putNew(ctx, q, b.ID, id, values, actor.Name)
	})
}

// addDraft crea el borrador; then corre en la misma transacción, después de la regla «al añadir».
func (s *Service) addDraft(ctx context.Context, b Board, title, body string, actor conv.Actor, then func(context.Context, store.Querier, uuid.UUID) error) (uuid.UUID, error) {
	if err := s.open(b); err != nil {
		return uuid.Nil, err
	}
	title = strings.Join(strings.Fields(title), " ")
	if n := len([]rune(title)); n < 1 || n > 200 {
		return uuid.Nil, ErrDraftTitle
	}
	body = strings.TrimSpace(body)
	if len(body) > conv.MaxBody {
		return uuid.Nil, conv.ErrTooLong
	}
	var id uuid.UUID
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := s.charge(ctx, q, actor, len(title)+len(body)); err != nil {
			return err
		}
		max, err := q.BoardMaxPosition(ctx, b.ID)
		if err != nil {
			return err
		}
		row, err := q.InsertBoardDraftItem(ctx, store.InsertBoardDraftItemParams{BoardID: b.ID, Title: title, Body: body, Position: max + 1, AddedBy: actor.Name})
		if err != nil {
			return err
		}
		id = row.ID
		if err := s.applyRule(ctx, q, b.ID, row.ID, TriggerAdded, actor.Name); err != nil || then == nil {
			return err
		}
		return then(ctx, q, row.ID)
	})
	if err == nil {
		s.touch(ctx, b)
	}
	return id, err
}

// UpdateDraft cambia el título y el texto de un borrador.
func (s *Service) UpdateDraft(ctx context.Context, b Board, itemID uuid.UUID, title, body string, actor conv.Actor) error {
	if err := s.open(b); err != nil {
		return err
	}
	title = strings.Join(strings.Fields(title), " ")
	if n := len([]rune(title)); n < 1 || n > 200 {
		return ErrDraftTitle
	}
	body = strings.TrimSpace(body)
	if len(body) > conv.MaxBody {
		return conv.ErrTooLong
	}
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		// Orden de bloqueo: la fila de origen y después el cupo, como en ConvertDraft y en la purga (conv/purga.go, lockChain).
		if _, err := q.LockBoardItem(ctx, store.LockBoardItemParams{BoardID: b.ID, ID: itemID}); err != nil {
			return err
		}
		if err := s.charge(ctx, q, actor, len(title)+len(body)); err != nil {
			return err
		}
		_, err := q.UpdateBoardDraft(ctx, store.UpdateBoardDraftParams{BoardID: b.ID, ID: itemID, Title: title, Body: body})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotDraft
	}
	return err
}

// ConvertDraft abre un issue en el proyecto con el título y el texto del borrador, y el ítem pasa a ser ese issue (con sus valores).
// Quien llama comprueba antes que puede abrir issues en ese proyecto.
func (s *Service) ConvertDraft(ctx context.Context, b Board, itemID uuid.UUID, p conv.Project, actor conv.Actor) (issues.Issue, error) {
	if err := s.open(b); err != nil {
		return issues.Issue{}, err
	}
	it, err := s.q.GetBoardItem(ctx, store.GetBoardItemParams{BoardID: b.ID, ID: itemID})
	if err != nil {
		return issues.Issue{}, ErrItem
	}
	if it.ProjectID != nil {
		return issues.Issue{}, ErrNotDraft
	}
	// El issue y el paso del ítem a ser ese issue van en la misma transacción: de dos conversiones a la vez, también en dos
	// réplicas, la segunda espera en la fila del ítem y no crea nada.
	iss, err := s.issues.Create(ctx, p, actor, issues.CreateInput{Title: it.Title, Body: it.Body,
		// Orden de bloqueo: la fila de origen la primera, como en la purga (conv/purga.go, lockChain).
		Lock: func(ctx context.Context, q store.Querier) error {
			row, err := q.LockBoardItem(ctx, store.LockBoardItemParams{BoardID: b.ID, ID: itemID})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrItem
			} else if err != nil {
				return err
			}
			if row.ProjectID != nil {
				return ErrNotDraft
			}
			// El título y el texto del issue se leyeron antes de la transacción: si editaron el borrador entretanto, no se
			// abre nada con lo viejo.
			if row.Title != it.Title || row.Body != it.Body {
				return ErrDraftChanged
			}
			return nil
		},
		InTx: func(ctx context.Context, q store.Querier, number int) error {
			n := int32(number)
			_, err := q.ConvertBoardDraft(ctx, store.ConvertBoardDraftParams{BoardID: b.ID, ID: itemID, ProjectID: &p.ID, IssueNumber: &n})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotDraft
			}
			return err
		}})
	if err != nil {
		return iss, err
	}
	s.touch(ctx, b)
	return iss, nil
}

// Remove quita un ítem del tablero. El issue sigue donde estaba. Si quita una persona, el borrador y los valores de la
// tarjeta se pierden; lo que quita un agente queda en la papelera del tablero.
func (s *Service) Remove(ctx context.Context, b Board, by authz.Actor, itemID uuid.UUID) error {
	if err := s.open(b); err != nil {
		return err
	}
	if _, err := s.q.GetBoardItem(ctx, store.GetBoardItemParams{BoardID: b.ID, ID: itemID}); err != nil {
		return ErrItem
	}
	s.touch(ctx, b)
	return s.discard(ctx, b, by, papelera.BoardItem, itemID, func(ctx context.Context, q *store.Queries) error {
		return q.DeleteBoardItem(ctx, store.DeleteBoardItemParams{BoardID: b.ID, ID: itemID})
	})
}

// ItemRow devuelve el ítem tal como está guardado (para saber de qué proyecto es antes de decidir un permiso).
func (s *Service) ItemRow(ctx context.Context, b Board, itemID uuid.UUID) (store.BoardItem, error) {
	it, err := s.q.GetBoardItem(ctx, store.GetBoardItemParams{BoardID: b.ID, ID: itemID})
	if err != nil {
		return it, ErrItem
	}
	return it, nil
}

// ---------- búsqueda de issues para añadir ----------

// Match es un issue encontrado al buscar para añadirlo.
type Match struct {
	ProjectID   uuid.UUID
	ProjectSlug string
	ProjectName string
	Number      int
	Title       string
	State       string
	Kind        string
}

// Ref es «proyecto#12».
func (m Match) Ref() string { return m.ProjectSlug + "#" + strconv.Itoa(m.Number) }

var (
	refURL  = regexp.MustCompile(`/([^/\s]+)/([^/\s]+)/issues/(\d+)`)
	refFull = regexp.MustCompile(`^([\w.-]+)#(\d+)$`)
	refOrg  = regexp.MustCompile(`^([\w.-]+)/([\w.-]+)#(\d+)$`) // como se cita desde fuera del proyecto
	refBare = regexp.MustCompile(`^#?(\d+)$`)
)

// SearchIssues busca issues en los proyectos dados (los que quien mira puede leer). El texto puede ser parte del título,
// «#12», «proyecto#12» o la dirección de un issue (por si se arrastra o se pega de otra pestaña).
func (s *Service) SearchIssues(ctx context.Context, projects []store.Project, text string, limit int) ([]Match, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	text = strings.TrimSpace(text)
	ids := make([]uuid.UUID, 0, len(projects))
	bySlug := map[string]store.Project{}
	for _, p := range projects {
		ids = append(ids, p.ID)
		bySlug[strings.ToLower(p.Slug)] = p
	}
	arg := store.SearchIssuesInProjectsParams{ProjectIds: ids, MaxRows: int32(limit)}
	switch {
	case refURL.MatchString(text), refOrg.MatchString(text):
		m := refURL.FindStringSubmatch(text)
		if m == nil {
			m = refOrg.FindStringSubmatch(text)
		}
		p, ok := bySlug[strings.ToLower(m[2])]
		if !ok {
			return nil, nil
		}
		// La dirección (u «organización/proyecto#12») dice su organización: la de otra no nombra el proyecto del mismo nombre de esta.
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(org.Slug, m[1]) {
			return nil, nil
		}
		n, _ := strconv.Atoi(m[3])
		arg.OnlyProject, arg.OnlyNumber = p.ID, int32(n)
	case refFull.MatchString(text):
		m := refFull.FindStringSubmatch(text)
		p, ok := bySlug[strings.ToLower(m[1])]
		if !ok {
			return nil, nil
		}
		n, _ := strconv.Atoi(m[2])
		arg.OnlyProject, arg.OnlyNumber = p.ID, int32(n)
	case refBare.MatchString(text):
		n, _ := strconv.Atoi(refBare.FindStringSubmatch(text)[1])
		arg.OnlyNumber = int32(n)
	default:
		arg.Text = text
	}
	rows, err := s.q.SearchIssuesInProjects(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := make([]Match, 0, len(rows))
	for _, r := range rows {
		out = append(out, Match{ProjectID: r.ProjectID, ProjectSlug: r.ProjectSlug, ProjectName: r.ProjectName, Number: int(r.Number), Title: r.Title, State: r.State, Kind: r.Kind})
	}
	return out, nil
}

// LocalRef quita a «organización/proyecto#12» la organización del tablero, que es como se nombran sus ítems. La de otra se
// queda puesta y no encaja con ninguno.
func (s *Service) LocalRef(ctx context.Context, b Board, ref string) string {
	m := refOrg.FindStringSubmatch(ref)
	if m == nil {
		return ref
	}
	if org, err := s.q.GetOrg(ctx, b.OrgID); err != nil || !strings.EqualFold(org.Slug, m[1]) {
		return ref
	}
	return m[2] + "#" + m[3]
}

// ResolveRefs lee una lista de referencias separadas por espacios o comas («acuario#12, #3, /equipo/jig/issues/7») y devuelve
// los issues que existen y los problemas de las que no: un «#3» suelto que existe en varios proyectos es ambiguo.
func (s *Service) ResolveRefs(ctx context.Context, projects []store.Project, text string) (found []Match, problems []string, err error) {
	seen := map[string]bool{}
	for _, tok := range strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ',' || r == ';' || r == '\n' || r == '\t' }) {
		if !refURL.MatchString(tok) && !refOrg.MatchString(tok) && !refFull.MatchString(tok) && !refBare.MatchString(tok) {
			problems = append(problems, tok+" no es una referencia: escribe #12, proyecto#12 o la dirección del issue")
			continue
		}
		ms, err := s.SearchIssues(ctx, projects, tok, 50)
		if err != nil {
			return nil, nil, err
		}
		switch {
		case len(ms) == 0:
			problems = append(problems, tok+" no existe o no puedes verlo")
		case len(ms) > 1 && refBare.MatchString(tok):
			problems = append(problems, tok+" existe en varios proyectos: escribe proyecto"+"#"+strings.TrimPrefix(tok, "#"))
		case len(ms) > 1:
			problems = append(problems, tok+" es ambiguo")
		default:
			if !seen[ms[0].Ref()] {
				seen[ms[0].Ref()] = true
				found = append(found, ms[0])
			}
		}
	}
	return found, problems, nil
}
