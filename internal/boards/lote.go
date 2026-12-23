package boards

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Edición en bloque (docs/TABLEROS.md, «Cambiar varios a la vez»): un mismo cambio sobre varios ítems marcados. La comparten la
// web y la API.
//
// Cada ítem pasa por lo mismo que si se cambiara solo: un campo del tablero pide poder cambiar el tablero (lo comprueba quien
// llama) y ver el ítem; lo que toca el issue pide además project.land en su proyecto y que no esté archivado, y va por
// issues.Service.Bulk, el lote de la lista de issues. Lo que quien pide no ve no se cambia, no se cuenta y no se nombra.

// MaxBulk son los ítems que se pueden cambiar de una vez.
const MaxBulk = 200

// Las acciones en bloque.
const (
	BulkField           = "field" // un campo propio del tablero; vacío quita el valor
	BulkClose           = "close"
	BulkCloseNotPlanned = "close_not_planned"
	BulkReopen          = "reopen"
	BulkStatus          = "status" // columna del issue: todo, doing, review
	BulkLabel           = "label"
	BulkUnlabel         = "unlabel"
	BulkAssign          = "assign"
	BulkUnassign        = "unassign"
	BulkMilestone       = "milestone" // título; vacío con BulkNoMilestone
	BulkNoMilestone     = "no_milestone"
)

var (
	ErrBulkNone   = errors.New("marca al menos un ítem")
	ErrBulkMax    = fmt.Errorf("se cambian como mucho %d ítems de una vez", MaxBulk)
	ErrBulkAction = errors.New("esa acción en bloque no existe")
	ErrBulkValue  = errors.New("falta el valor: la etiqueta, el hito, la columna o a quién asignar")
)

// BulkChange es el cambio que se pide.
type BulkChange struct {
	Do    string
	Field string // con BulkField: id o nombre del campo
	Value string // valor del campo, columna, nombre de la etiqueta, título del hito o persona o agente
	// DryRun dice qué pasaría sin escribir nada (lote_simulacro.go).
	DryRun bool
}

// BulkFailure es un ítem que no se pudo cambiar y por qué.
type BulkFailure struct {
	ID  uuid.UUID
	Ref string // «acuario#3», o el título de un borrador entre «»
	Why string
}

// BulkIssue es un issue que el cambio tocó.
type BulkIssue struct {
	ProjectID uuid.UUID
	Number    int
}

// BulkOutcome es lo que pasó.
type BulkOutcome struct {
	Done   int // cambiados
	Same   int // ya estaban así
	Failed []BulkFailure
	Issues []BulkIssue // los issues cambiados, para avisar a las páginas abiertas
	Closes []string    // con DryRun y un valor de campo que cierra: los issues que se cerrarían
}

// BulkEdit aplica el cambio a los ítems. Quien llama ya comprobó que actor puede cambiar el tablero. Un fallo en un ítem no
// detiene a los demás; un valor que no sirve para el campo es un error de todo el cambio.
func (s *Service) BulkEdit(ctx context.Context, b Board, acc Access, actor authz.Actor, who conv.Actor, ids []uuid.UUID, c BulkChange) (BulkOutcome, error) {
	var out BulkOutcome
	if err := s.open(b); err != nil {
		return out, err
	}
	marked := map[uuid.UUID]bool{}
	for _, id := range ids {
		marked[id] = true
	}
	switch {
	case len(marked) == 0:
		return out, ErrBulkNone
	case len(marked) > MaxBulk:
		return out, ErrBulkMax
	}
	c.Value = strings.TrimSpace(c.Value)
	switch c.Do {
	case BulkField, BulkClose, BulkCloseNotPlanned, BulkReopen, BulkNoMilestone:
	case BulkStatus:
		if !slices.Contains(issues.Statuses, c.Value) {
			return out, issues.ErrStatus
		}
	case BulkLabel, BulkUnlabel, BulkMilestone:
		if c.Value == "" {
			return out, ErrBulkValue
		}
	case BulkAssign, BulkUnassign:
		if c.Value = strings.TrimPrefix(c.Value, "@"); c.Value == "" {
			return out, ErrBulkValue
		}
	default:
		return out, ErrBulkAction
	}
	// Solo lo que quien pide ve en el tablero: ni ocultos, ni archivados, ni de proyectos con los issues apagados.
	load := s.Load
	if c.DryRun {
		load = s.loadAsIs
	}
	d, err := load(ctx, b, acc.Readable(ctx, actor))
	if err != nil {
		return out, err
	}
	var items []Item
	for _, it := range d.Items {
		if marked[it.ID] {
			items = append(items, it)
		}
	}
	if c.Do == BulkField {
		return s.bulkField(ctx, b, acc, actor, d, items, c, who)
	}
	org, err := s.q.GetOrg(ctx, b.OrgID)
	if err != nil {
		return out, err
	}
	var order []uuid.UUID
	byProject := map[uuid.UUID][]Item{}
	for _, it := range items {
		if it.Draft {
			out.Failed = append(out.Failed, bulkFail(it, "es un borrador: solo admite campos del tablero"))
			continue
		}
		if _, seen := byProject[it.ProjectID]; !seen {
			order = append(order, it.ProjectID)
		}
		byProject[it.ProjectID] = append(byProject[it.ProjectID], it)
	}
	for _, pid := range order {
		p, err := s.q.GetProjectByID(ctx, pid)
		if err != nil {
			return out, err
		}
		s.bulkProject(ctx, acc, actor, who, org, p, byProject[pid], c, &out)
	}
	if out.Done > 0 && !c.DryRun {
		s.touch(ctx, b)
	}
	return out, nil
}

// bulkField pone el mismo valor de un campo propio en cada ítem (borradores incluidos).
func (s *Service) bulkField(ctx context.Context, b Board, acc Access, actor authz.Actor, d *Data, items []Item, c BulkChange, who conv.Actor) (BulkOutcome, error) {
	var out BulkOutcome
	var arrived []Arrival
	f, found := d.FieldByName(c.Field)
	if id, err := uuid.Parse(c.Field); err == nil {
		f, found = d.Field(id)
	}
	if !found {
		return out, ErrField
	}
	closes := uuid.Nil // la opción pedida, si cierra
	for _, o := range f.Options {
		if o.ClosesIssue && (o.ID.String() == c.Value || strings.EqualFold(o.Name, c.Value)) {
			closes = o.ID
		}
	}
	set, closing := s.SetValue, s.CloseArrived
	if c.DryRun {
		dry := *s
		dry.q = noWrites{s.q}
		set, closing = dry.SetValue, s.planArrived
	}
	for _, it := range items {
		if _, has := it.Values[f.ID]; !has && c.Value == "" {
			out.Same++
			continue
		}
		arrival, arrives := Arrival{}, false
		if closes != uuid.Nil {
			arrival, arrives = arrivalIn(d.Items, it.ID, f.ID, closes)
		}
		err := set(ctx, b, it.ID, f.ID, c.Value, who.Name)
		switch {
		case err == nil:
			out.Done++
			if arrives {
				arrived = append(arrived, arrival)
			}
		case errors.Is(err, ErrItem):
			out.Failed = append(out.Failed, bulkFail(it, "ya no está en el tablero"))
		case out.Done == 0 && bulkBadValue(err): // el valor no sirve para el campo: se dice una vez y no se toca nada
			return BulkOutcome{}, err
		default:
			out.Failed = append(out.Failed, bulkFail(it, bulkWhy(err)))
		}
	}
	if out.Done > 0 && !c.DryRun {
		s.touch(ctx, b)
	}
	closed, err := closing(ctx, b, acc, actor, who, arrived)
	if err != nil {
		return out, err
	}
	out.Issues = append(out.Issues, closed.Issues...)
	stuck := "se movió pero sigue abierto: "
	if c.DryRun {
		stuck = "se movería pero seguiría abierto: "
		failed := map[uuid.UUID]bool{}
		for _, f := range closed.Failed {
			failed[f.ID] = true
		}
		for _, a := range arrived {
			for _, it := range items {
				if it.ID == a.Item && !failed[it.ID] {
					out.Closes = append(out.Closes, it.Ref())
				}
			}
		}
	}
	for _, f := range closed.Failed {
		f.Why = stuck + f.Why
		out.Failed = append(out.Failed, f)
	}
	return out, nil
}

func bulkBadValue(err error) bool {
	for _, e := range []error{ErrValue, ErrNumber, ErrDate, ErrOption, ErrIteration, ErrField, ErrFieldKind} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// bulkProject aplica el cambio a los issues de un proyecto.
func (s *Service) bulkProject(ctx context.Context, acc Access, actor authz.Actor, who conv.Actor, org store.Organization, p store.Project,
	items []Item, c BulkChange, out *BulkOutcome) {
	all := func(why string) {
		for _, it := range items {
			out.Failed = append(out.Failed, bulkFail(it, why))
		}
	}
	if p.ArchivedAt.Valid {
		all("el proyecto está archivado")
		return
	}
	if !acc.Authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
		all("no tienes permiso para cambiar issues de ese proyecto")
		return
	}
	// Quien hace triaje escribe también en lo bloqueado, como en la lista de issues.
	ctx = conv.WithModerator(ctx)
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug}

	a := issues.BulkAction{Do: c.Do, Value: c.Value}
	switch c.Do {
	case BulkClose:
		a.Do, a.Value = "close", issues.Resolved
	case BulkCloseNotPlanned:
		a.Do, a.Value = "close", issues.NotPlanned
	case BulkReopen:
		a.Do = "reopen"
	case BulkNoMilestone:
		a.Do, a.Value = "milestone", ""
	case BulkMilestone:
		m, err := s.issues.MilestoneByTitle(ctx, cp, c.Value)
		if err != nil {
			all(bulkWhy(err))
			return
		}
		a.Value = m.ID.String()
	case BulkLabel, BulkUnlabel:
		ls, err := s.labels.Effective(ctx, cp)
		if err != nil {
			all(bulkWhy(err))
			return
		}
		a.Value = ""
		for _, l := range ls {
			if strings.EqualFold(l.Name, c.Value) {
				a.Value = l.ID.String()
			}
		}
		if a.Value == "" {
			all("esa etiqueta no existe en el proyecto")
			return
		}
	}

	var numbers []int
	byNumber := map[int]Item{}
	for _, it := range items {
		if c.Do == BulkStatus && it.State != "open" {
			out.Failed = append(out.Failed, bulkFail(it, "está cerrado"))
			continue
		}
		if bulkAlready(it, c) {
			out.Same++
			continue
		}
		numbers = append(numbers, it.Number)
		byNumber[it.Number] = it
	}
	if len(numbers) == 0 {
		return
	}
	var res issues.BulkResult
	if c.DryRun {
		res = s.issues.PlanBulk(ctx, cp, numbers, a)
	} else {
		res = s.issues.Bulk(ctx, cp, numbers, who, a)
	}
	for _, n := range res.Done {
		out.Done++
		out.Issues = append(out.Issues, BulkIssue{ProjectID: p.ID, Number: n})
	}
	out.Same += len(res.Skipped)
	for _, n := range numbers {
		if err, failed := res.Errs[n]; failed {
			out.Failed = append(out.Failed, bulkFail(byNumber[n], bulkWhy(err)))
		}
	}
}

// bulkAlready dice si el ítem ya está como se pide, por lo que se acaba de leer. Cerrar, reabrir y las etiquetas lo dice el
// propio servicio.
func bulkAlready(it Item, c BulkChange) bool {
	assigned := func() bool {
		return slices.ContainsFunc(it.Assignees, func(a issues.Assignee) bool { return strings.EqualFold(a.Name, c.Value) })
	}
	switch c.Do {
	case BulkStatus:
		return it.Status == c.Value
	case BulkAssign:
		return assigned()
	case BulkUnassign:
		return !assigned()
	case BulkMilestone:
		return strings.EqualFold(it.Milestone, c.Value)
	case BulkNoMilestone:
		return it.Milestone == ""
	}
	return false
}

func bulkFail(it Item, why string) BulkFailure {
	ref := it.Ref()
	if it.Draft {
		title := []rune(it.Title)
		if len(title) > 40 {
			title = append(title[:39], '…')
		}
		ref = "«" + string(title) + "»"
	}
	return BulkFailure{ID: it.ID, Ref: ref, Why: why}
}

// bulkWhy es el motivo que ve la persona: los errores del dominio se dicen; lo demás es un fallo nuestro y va al registro.
func bulkWhy(err error) string {
	for _, e := range []error{issues.ErrAssignee, issues.ErrMilestone, issues.ErrNotFound, issues.ErrStatus, ErrValue, ErrNumber, ErrDate, ErrOption, ErrIteration} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	slog.Error("tableros: edición en bloque", "error", err)
	return "no se pudo aplicar"
}

// Summary resume el resultado en una frase, con lo que no se pudo agrupado por motivo.
func (o BulkOutcome) Summary() string {
	count := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + many
	}
	var parts []string
	if o.Done > 0 {
		parts = append(parts, "Cambié "+count(o.Done, "ítem", "ítems")+".")
	}
	if o.Same > 0 {
		parts = append(parts, count(o.Same, "ya estaba así.", "ya estaban así."))
	}
	if len(o.Failed) > 0 {
		var reasons []string
		refs := map[string][]string{}
		for _, f := range o.Failed {
			if refs[f.Why] == nil {
				reasons = append(reasons, f.Why)
			}
			refs[f.Why] = append(refs[f.Why], f.Ref)
		}
		for i, why := range reasons {
			list := refs[why]
			more := ""
			if len(list) > 6 {
				more = " y " + strconv.Itoa(len(list)-6) + " más"
				list = list[:6]
			}
			reasons[i] = why + " (" + strings.Join(list, ", ") + more + ")"
		}
		parts = append(parts, "No pude con "+strconv.Itoa(len(o.Failed))+": "+strings.Join(reasons, "; ")+".")
	}
	if len(parts) == 0 {
		return "Ninguno de los marcados sigue a la vista: no cambié nada."
	}
	return strings.Join(parts, " ")
}
