// Package labels son las etiquetas personalizadas de jighub: cada proyecto define las suyas (nombre, color y
// descripción) y hereda un juego por defecto de la organización. Se aplican a cualquier sujeto de internal/conv (lands
// hoy; issues y propuestas después), y sirven para filtrar con `etiqueta:nombre`.
package labels

import (
	"context"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/papelera"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Errores que la web muestra tal cual.
var (
	ErrName     = idioma.NuevoError(textos.IssuesEEtqNombre)
	ErrColor    = idioma.NuevoError(textos.IssuesEEtqColor)
	ErrDesc     = idioma.NuevoError(textos.IssuesEEtqDesc)
	ErrTaken    = idioma.NuevoError(textos.IssuesEEtqRepetida)
	ErrNotFound = idioma.NuevoError(textos.IssuesEEtqNoExiste)
	// Lo que sigue siendo de quien mantiene aunque colaborar baste para crear, cambiar y borrar a la papelera.
	ErrRename = idioma.NuevoError(textos.IssuesEEtqRenombrar)
	ErrShadow = idioma.NuevoError(textos.IssuesEEtqTapar)
)

// Shadows dice si una etiqueta nueva con ese nombre taparía a una heredada de la organización.
func Shadows(list []Label, name string) bool {
	name = strings.TrimSpace(name)
	return slices.ContainsFunc(list, func(l Label) bool { return l.Inherited && strings.EqualFold(l.Name, name) })
}

// Label es una etiqueta efectiva de un proyecto.
type Label struct {
	ID          uuid.UUID
	Name        string
	Color       string // seis cifras hexadecimales, sin #
	Description string
	Inherited   bool // viene del juego de la organización
	Uses        int
	Formerly    []string // nombres de las que se fusionaron en ella (former.go); solo en Effective y ForSubjects
	Regrouped   bool     // solo en lo que devuelve Update: el nombre nuevo la metió en un grupo exclusivo (grupos_dobles.go)
}

// Hex es el color con almohadilla, para fill y style.
func (l Label) Hex() string { return "#" + l.Color }

// Las dos etiquetas «para empezar» del juego por defecto (docs/diseno/COMUNIDAD.md §4): una para personas y otra para
// agentes. Explorar → «Para empezar» y «Cómo contribuir» las buscan por este nombre; un proyecto puede redefinirlas con el
// mismo nombre (color y descripción suyos).
const (
	FirstChange = "buen primer cambio"
	AgentReady  = "apto para agentes"
)

// Default es el juego que recibe una organización la primera vez. Los colores se eligen para que el punto se vea
// bien sobre claro y oscuro; el texto de la etiqueta nunca depende del color.
// DescriptionIn es la descripción de una etiqueta como se enseña (textos.DescripcionEtiqueta).
func DescriptionIn(ctx context.Context, desc string) string {
	return textos.DescripcionEtiqueta(ctx, desc)
}

// Default es el juego que recibe una organización la primera vez. Los colores se eligen para que el punto se vea
// bien sobre claro y oscuro; el texto de la etiqueta nunca depende del color.
var Default = []struct{ Name, Color, Desc string }{
	{"bug", "dc2626", "Algo no funciona como debería"},
	{"mejora", "2563eb", "Hace algo existente mejor"},
	{"documentación", "0891b2", "Docs, README o comentarios"},
	{"pregunta", "7c3aed", "Se necesita información o una decisión"},
	{"idea", "ca8a04", "Propuesta que todavía no es un plan"},
	{"urgente", "ea580c", "Mirarlo antes que el resto"},
	{FirstChange, "16a34a", "Bueno para empezar en el proyecto"},
	{AgentReady, "0d9488", "Un agente puede resolverlo sin más contexto del que trae"},
	{"no se hace", "6b7280", "Se decidió no seguir con esto"},
}

// Service guarda y aplica etiquetas.
type Service struct {
	q    store.Querier
	conv *conv.Service
}

// New crea el servicio; conv registra en la línea de tiempo cada etiqueta puesta o quitada.
func New(q store.Querier, c *conv.Service) *Service { return &Service{q: q, conv: c} }

var colorRE = regexp.MustCompile(`^[0-9a-f]{6}$`)

// ValidName dice si un texto (ya recortado) sirve de nombre de etiqueta: de 1 a 50 caracteres, sin comillas, comas ni saltos.
// La coma separa listas (búsqueda, formularios, filtros de webhooks): por eso no puede ir dentro de un nombre.
func ValidName(name string) bool {
	n := utf8.RuneCountInString(name)
	return n >= 1 && n <= 50 && !strings.ContainsAny(name, "\",\r\n\t") && HasVisible(name)
}

// HasVisible dice si en s hay algo que se pinte: letra, número, signo o símbolo que no sea un relleno en blanco. Un nombre o un
// título sin nada de eso deja una fila vacía en cada lista.
func HasVisible(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		switch r {
		case 0x115F, 0x1160, 0x3164, 0xFFA0, 0x2800:
			return false
		}
		return unicode.In(r, unicode.L, unicode.N, unicode.P, unicode.S)
	}) >= 0
}

// Input es lo que se escribe al crear o cambiar una etiqueta.
type Input struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

func (in Input) clean() (Input, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Color = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(in.Color), "#"))
	in.Description = strings.TrimSpace(in.Description)
	if !ValidName(in.Name) {
		return in, ErrName
	}
	if !colorRE.MatchString(in.Color) {
		return in, ErrColor
	}
	if utf8.RuneCountInString(in.Description) > 200 {
		return in, ErrDesc
	}
	return in, nil
}

// MaxSet es cuántas etiquetas admite el juego por omisión de una organización para sus proyectos nuevos.
const MaxSet = 50

// ParseSet lee ese juego, una etiqueta por línea: «nombre, color, descripción» (el color y la descripción son opcionales; la
// descripción puede llevar comas). Las líneas en blanco se saltan. El error dice en qué línea está.
func ParseSet(text string) ([]Input, error) {
	out := []Input{}
	seen := map[string]bool{}
	for n, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, ",", 3)
		in := Input{Name: parts[0]}
		if len(parts) > 1 {
			in.Color = strings.TrimSpace(parts[1])
		}
		if len(parts) > 2 {
			in.Description = parts[2]
		}
		if in.Color == "" {
			in.Color = "6b7280"
		}
		in, err := in.clean()
		if err == nil && seen[strings.ToLower(in.Name)] {
			name := in.Name
			err = &textos.IssuesEDetalle{Frase: func(ctx context.Context) string { return textos.IssuesEEtqJuegoRepetida.T(ctx, name) }}
		}
		if err != nil {
			cause, line := err, n+1
			return nil, &textos.IssuesEDetalle{Causa: cause, Frase: func(ctx context.Context) string {
				return textos.IssuesEEtqJuegoLinea.T(ctx, line, textos.IssuesEMensaje(ctx, cause))
			}}
		}
		seen[strings.ToLower(in.Name)] = true
		out = append(out, in)
	}
	if len(out) > MaxSet {
		return nil, &textos.IssuesEDetalle{Frase: func(ctx context.Context) string { return textos.IssuesEEtqJuegoTope.T(ctx, MaxSet) }}
	}
	return out, nil
}

// FormatSet vuelve a escribir un juego como lo lee ParseSet.
func FormatSet(set []Input) string {
	var b strings.Builder
	for _, in := range set {
		b.WriteString(in.Name + ", " + in.Color)
		if in.Description != "" {
			b.WriteString(", " + strings.NewReplacer("\r", " ", "\n", " ").Replace(in.Description))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// FactorySet es el juego de fábrica, para partir de él al escribir el de la organización.
func FactorySet() []Input {
	out := make([]Input, len(Default))
	for i, d := range Default {
		out[i] = Input{Name: d.Name, Color: d.Color, Description: d.Desc}
	}
	return out
}

// IsFactory dice si ese nombre es de una etiqueta de fábrica.
func IsFactory(name string) bool {
	for _, d := range Default {
		if strings.EqualFold(d.Name, name) {
			return true
		}
	}
	return false
}

// SeedOrg crea el juego por defecto de la organización la primera vez (una sola vez: si alguien borra todas, no vuelven) y
// completa el que se quedó a medias.
func (s *Service) SeedOrg(ctx context.Context, orgID uuid.UUID) error {
	if db.EsSoloLectura(ctx) { // una precarga no puede sembrar: si ya se sembró, no hace falta
		if ya, err := s.q.OrgLabelsSeeded(ctx, orgID); err != nil || ya {
			return err
		}
	}
	in := store.SeedOrgLabelsParams{OrgID: orgID}
	for _, d := range Default {
		in.Names, in.Colors, in.Descriptions = append(in.Names, d.Name), append(in.Colors, d.Color), append(in.Descriptions, d.Desc)
	}
	return s.q.SeedOrgLabels(ctx, in)
}

// effective son las etiquetas que valen en el proyecto: las suyas (mine) y las de la organización que no redefine (inherited).
func (s *Service) effective(ctx context.Context, p conv.Project) (mine, inherited []store.Label, err error) {
	if err := s.SeedOrg(ctx, p.OrgID); err != nil {
		return nil, nil, err
	}
	var org []store.Label
	// Un proyecto que nació con el juego de su organización no hereda las de fábrica.
	var own bool
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { org, err = s.q.ListOrgLabels(ctx, p.OrgID); return err },
		func(ctx context.Context) (err error) { mine, err = s.q.ListProjectLabels(ctx, &p.ID); return err },
		func(ctx context.Context) (err error) { own, err = s.q.ProjectHasOwnLabels(ctx, p.ID); return err },
	); err != nil {
		return nil, nil, err
	}
	taken := map[string]bool{}
	for _, l := range mine {
		taken[strings.ToLower(l.Name)] = true
	}
	for _, l := range org {
		if !taken[strings.ToLower(l.Name)] && !(own && IsFactory(l.Name)) {
			inherited = append(inherited, l)
		}
	}
	return mine, inherited, nil
}

// IDs son las etiquetas de Effective por nombre en minúsculas, sin contar usos ni buscar nombres viejos: para quien solo las
// va a poner. Contar los usos recorre todo lo etiquetado del proyecto, y quien etiqueta de uno en uno (importar) lo pagaría
// una vez por elemento.
func (s *Service) IDs(ctx context.Context, p conv.Project) (map[string]uuid.UUID, error) {
	mine, inherited, err := s.effective(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make(map[string]uuid.UUID, len(mine)+len(inherited))
	for _, l := range append(mine, inherited...) {
		out[strings.ToLower(l.Name)] = l.ID
	}
	return out, nil
}

// Page son, para la página de un asunto, las etiquetas puestas y las que todavía se le pueden poner, en una sola consulta.
// No trae los usos ni los nombres de antes: ahí no se pintan.
func (s *Service) Page(ctx context.Context, p conv.Project, kind, key string) (on, available []Label, err error) {
	in := store.PageLabelsParams{OrgID: p.OrgID, ProjectID: p.ID, SubjectKind: kind, SubjectKey: key}
	for _, d := range Default {
		in.Names = append(in.Names, d.Name)
	}
	rows, err := s.q.PageLabels(ctx, in)
	if err != nil {
		return nil, nil, err
	}
	// Sin ninguna fila no se sabe si está sembrada: se siembra, que sobre lo sembrado no hace nada.
	if len(rows) == 0 || rows[0].NeedsSeed {
		if err := s.SeedOrg(ctx, p.OrgID); err != nil {
			return nil, nil, err
		}
		if rows, err = s.q.PageLabels(ctx, in); err != nil {
			return nil, nil, err
		}
	}
	mine := map[string]bool{}
	for _, r := range rows {
		if r.ProjectID != nil && *r.ProjectID == p.ID {
			mine[strings.ToLower(r.Name)] = true
		}
	}
	for _, r := range rows {
		l := Label{ID: r.ID, Name: r.Name, Color: r.Color, Description: r.Description, Inherited: r.ProjectID == nil}
		switch {
		case r.Applied:
			on = append(on, l)
		case r.ProjectID != nil && *r.ProjectID == p.ID:
			available = append(available, l)
		case r.ProjectID == nil && r.OrgID == p.OrgID && !mine[strings.ToLower(r.Name)] && !(r.Own && IsFactory(r.Name)):
			available = append(available, l)
		}
	}
	return on, available, nil
}

// Effective devuelve las etiquetas de un proyecto: las suyas y las de la organización que no redefine, por nombre.
func (s *Service) Effective(ctx context.Context, p conv.Project) ([]Label, error) {
	var mine, inherited []store.Label
	var usage []store.LabelUsageRow
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { mine, inherited, err = s.effective(ctx, p); return err },
		func(ctx context.Context) (err error) { usage, err = s.q.LabelUsage(ctx, p.ID); return err },
	); err != nil {
		return nil, err
	}
	uses := map[uuid.UUID]int{}
	for _, u := range usage {
		uses[u.LabelID] = int(u.N)
	}
	var out []Label
	for _, l := range mine {
		out = append(out, Label{ID: l.ID, Name: l.Name, Color: l.Color, Description: l.Description, Uses: uses[l.ID]})
	}
	for _, l := range inherited {
		out = append(out, Label{ID: l.ID, Name: l.Name, Color: l.Color, Description: l.Description, Inherited: true, Uses: uses[l.ID]})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	ids := make([]uuid.UUID, len(out))
	for i, l := range out {
		ids[i] = l.ID
	}
	former, err := s.former(ctx, p.ID, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Formerly = former[out[i].ID]
	}
	return out, nil
}

// Create crea una etiqueta del proyecto, o del juego de la organización si org es true.
func (s *Service) Create(ctx context.Context, p conv.Project, org bool, in Input) (Label, error) {
	in, err := in.clean()
	if err != nil {
		return Label{}, err
	}
	params := store.CreateLabelParams{OrgID: p.OrgID, Name: in.Name, Color: in.Color, Description: in.Description}
	if !org {
		params.ProjectID = &p.ID
	}
	l, err := s.q.CreateLabel(ctx, params)
	if isUnique(err) {
		return Label{}, ErrTaken
	}
	return fromRow(l), err
}

// Update cambia nombre, color y descripción. Una etiqueta heredada se cambia solo editando la de la organización;
// para que el proyecto tenga la suya, se crea otra con el mismo nombre (la del proyecto tapa a la heredada). Si el nombre
// nuevo la mete en un grupo exclusivo, lo ya puesto no cambia (grupos_dobles.go).
func (s *Service) Update(ctx context.Context, p conv.Project, id uuid.UUID, in Input) (Label, error) {
	in, err := in.clean()
	if err != nil {
		return Label{}, err
	}
	cur, err := s.own(ctx, p, id)
	if err != nil {
		return Label{}, err
	}
	l, err := s.q.UpdateLabel(ctx, store.UpdateLabelParams{ID: cur.ID, Name: in.Name, Color: in.Color, Description: in.Description})
	if isUnique(err) {
		return Label{}, ErrTaken
	}
	out := fromRow(l)
	out.Regrouped = err == nil && Group(in.Name) != "" && !SameGroup(cur.Name, in.Name)
	return out, err
}

// Delete borra una etiqueta (y la quita de todo lo que la tenía).
func (s *Service) Delete(ctx context.Context, p conv.Project, by authz.Actor, id uuid.UUID) error {
	cur, err := s.own(ctx, p, id)
	if err != nil {
		return err
	}
	if by.IsHuman() {
		return s.q.DeleteLabel(ctx, cur.ID)
	}
	return s.trash(ctx, p, by, cur)
}

// Trash quita una etiqueta del proyecto dejándola en la papelera, sea quien sea: es lo que puede quien colabora sin mantener.
func (s *Service) Trash(ctx context.Context, p conv.Project, by authz.Actor, id uuid.UUID) error {
	cur, err := s.own(ctx, p, id)
	if err != nil {
		return err
	}
	return s.trash(ctx, p, by, cur)
}

func (s *Service) trash(ctx context.Context, p conv.Project, by authz.Actor, cur store.Label) error {
	if cur.ProjectID == nil {
		return papelera.ErrOrgWide
	}
	what := papelera.What{Kind: papelera.Label, ID: cur.ID, Org: p.OrgID, Project: p.ID, Always: true}
	return papelera.Delete(ctx, s.conv.Pool(), by, what, func(ctx context.Context, tx pgx.Tx) error {
		return store.New(tx).DeleteLabel(ctx, cur.ID)
	})
}

// own devuelve la etiqueta si es del proyecto o del juego de su organización.
func (s *Service) own(ctx context.Context, p conv.Project, id uuid.UUID) (store.Label, error) {
	l, err := s.q.GetLabel(ctx, id)
	if err != nil || l.OrgID != p.OrgID || (l.ProjectID != nil && *l.ProjectID != p.ID) {
		return store.Label{}, ErrNotFound
	}
	return l, nil
}

// ApplyMissing pone la etiqueta si el sujeto no la lleva. Si ya la lleva no hace nada, ni quita las demás de su grupo: es para
// quien repite una regla, que no está poniendo ninguna nueva.
func (s *Service) ApplyMissing(ctx context.Context, sub conv.Subject, id uuid.UUID, actor conv.Actor) (bool, error) {
	on, err := s.q.LabelsForSubjects(ctx, store.LabelsForSubjectsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, Column3: []string{sub.Key}})
	if err != nil {
		return false, err
	}
	for _, l := range on {
		if l.ID == id {
			return false, nil
		}
	}
	return s.Apply(ctx, sub, id, actor)
}

// Apply pone una etiqueta a un sujeto y lo deja en su línea de tiempo. Devuelve si cambió algo. Si es de un grupo exclusivo
// (grupos.go), quita en la misma transacción las otras de su grupo.
func (s *Service) Apply(ctx context.Context, sub conv.Subject, id uuid.UUID, actor conv.Actor) (bool, error) {
	l, err := s.visible(ctx, sub.Project, id)
	if err != nil {
		return false, err
	}
	if Group(l.Name) == "" {
		return s.conv.LabelChange(ctx, sub, actor, "labeled", map[string]any{"label": l.Name, "color": l.Color}, func(ctx context.Context, q *store.Queries) (int64, error) {
			return q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: l.ID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, AppliedBy: actor.Name})
		})
	}
	return s.conv.LabelSteps(ctx, sub, actor, func(ctx context.Context, q *store.Queries) (int, []conv.LabelStep, error) {
		steps, err := applyIn(ctx, q, sub, l, actor)
		return min(len(steps), 1), steps, err
	})
}

// applyIn pone l dentro de la transacción de q, quitando las otras de su grupo, y devuelve lo que cambió.
func applyIn(ctx context.Context, q *store.Queries, sub conv.Subject, l store.Label, actor conv.Actor) ([]conv.LabelStep, error) {
	var steps []conv.LabelStep
	if Group(l.Name) != "" {
		rows, err := q.LabelsForSubjects(ctx, store.LabelsForSubjectsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, Column3: []string{sub.Key}})
		if err != nil {
			return nil, err
		}
		for _, o := range rows {
			if o.ID == l.ID || !SameGroup(o.Name, l.Name) {
				continue
			}
			n, err := q.RemoveLabel(ctx, store.RemoveLabelParams{LabelID: o.ID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
			if err != nil {
				return nil, err
			}
			if n > 0 {
				steps = append(steps, conv.LabelStep{Kind: "unlabeled", Data: map[string]any{"label": o.Name, "color": o.Color}})
			}
		}
	}
	n, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: l.ID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, AppliedBy: actor.Name})
	if n > 0 {
		steps = append(steps, conv.LabelStep{Kind: "labeled", Data: map[string]any{"label": l.Name, "color": l.Color}})
	}
	return steps, err
}

// Change quita remove y pone add en una sola transacción: entran todas o ninguna. Cada etiqueta que cambia algo cuenta una
// escritura en el cupo de actor, como de una en una.
func (s *Service) Change(ctx context.Context, sub conv.Subject, add, remove []uuid.UUID, actor conv.Actor) error {
	// Se leen antes de abrir la transacción: con ella abierta no se pide otra conexión.
	out := make([]store.Label, len(remove))
	for i, id := range remove {
		l, err := s.q.GetLabel(ctx, id)
		if err != nil {
			return ErrNotFound
		}
		out[i] = l
	}
	in := make([]store.Label, len(add))
	for i, id := range add {
		l, err := s.visible(ctx, sub.Project, id)
		if err != nil {
			return err
		}
		in[i] = l
	}
	_, err := s.conv.LabelSteps(ctx, sub, actor, func(ctx context.Context, q *store.Queries) (int, []conv.LabelStep, error) {
		writes := 0
		var steps []conv.LabelStep
		for _, l := range out {
			n, err := q.RemoveLabel(ctx, store.RemoveLabelParams{LabelID: l.ID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
			if err != nil {
				return 0, nil, err
			}
			if n > 0 {
				writes++
				steps = append(steps, conv.LabelStep{Kind: "unlabeled", Data: map[string]any{"label": l.Name, "color": l.Color}})
			}
		}
		for _, l := range in {
			changed, err := applyIn(ctx, q, sub, l, actor)
			if err != nil {
				return 0, nil, err
			}
			if len(changed) > 0 {
				writes++
				steps = append(steps, changed...)
			}
		}
		return writes, steps, nil
	})
	return err
}

// Remove quita una etiqueta de un sujeto.
func (s *Service) Remove(ctx context.Context, sub conv.Subject, id uuid.UUID, actor conv.Actor) (bool, error) {
	l, err := s.q.GetLabel(ctx, id)
	if err != nil {
		return false, ErrNotFound
	}
	return s.conv.LabelChange(ctx, sub, actor, "unlabeled", map[string]any{"label": l.Name, "color": l.Color}, func(ctx context.Context, q *store.Queries) (int64, error) {
		return q.RemoveLabel(ctx, store.RemoveLabelParams{LabelID: id, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	})
}

// visible devuelve la etiqueta si el proyecto la puede usar: es suya, o es de la organización y no está tapada.
func (s *Service) visible(ctx context.Context, p conv.Project, id uuid.UUID) (store.Label, error) {
	l, err := s.own(ctx, p, id)
	if err != nil {
		return l, err
	}
	if l.ProjectID == nil {
		if IsFactory(l.Name) {
			own, err := s.q.ProjectHasOwnLabels(ctx, p.ID)
			if err != nil {
				return l, err
			}
			if own {
				return l, ErrNotFound
			}
		}
		mine, err := s.q.ListProjectLabels(ctx, &p.ID)
		if err != nil {
			return l, err
		}
		for _, m := range mine {
			if strings.EqualFold(m.Name, l.Name) {
				return l, ErrNotFound
			}
		}
	}
	return l, nil
}

// ForSubjects devuelve las etiquetas puestas a cada clave.
func (s *Service) ForSubjects(ctx context.Context, p conv.Project, kind string, keys []string) (map[string][]Label, error) {
	out := map[string][]Label{}
	if len(keys) == 0 {
		return out, nil
	}
	rows, err := s.q.LabelsForSubjects(ctx, store.LabelsForSubjectsParams{ProjectID: p.ID, SubjectKind: kind, Column3: keys})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	former, err := s.former(ctx, p.ID, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.SubjectKey] = append(out[r.SubjectKey], Label{ID: r.ID, Name: r.Name, Color: r.Color, Description: r.Description, Inherited: r.ProjectID == nil, Formerly: former[r.ID]})
	}
	return out, nil
}

// ForSubjectsAcross es ForSubjects para una lista que junta varios proyectos, de una vez: keys son las claves de cada uno.
func (s *Service) ForSubjectsAcross(ctx context.Context, kind string, keys map[uuid.UUID][]string) (map[uuid.UUID]map[string][]Label, error) {
	out := map[uuid.UUID]map[string][]Label{}
	var projects []uuid.UUID
	var subjects, pairs []string
	for project, ks := range keys {
		if len(ks) == 0 {
			continue
		}
		projects = append(projects, project)
		out[project] = map[string][]Label{}
		for _, k := range ks {
			subjects, pairs = append(subjects, k), append(pairs, project.String()+"/"+k)
		}
	}
	if len(projects) == 0 {
		return out, nil
	}
	rows, err := s.q.LabelsForSubjectsAcross(ctx, store.LabelsForSubjectsAcrossParams{ProjectIds: projects, SubjectKind: kind, SubjectKeys: subjects, Pairs: pairs})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	former, err := s.formerAcross(ctx, projects, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.AppliedIn][r.SubjectKey] = append(out[r.AppliedIn][r.SubjectKey], Label{ID: r.ID, Name: r.Name, Color: r.Color, Description: r.Description,
			Inherited: r.ProjectID == nil, Formerly: former[r.AppliedIn][r.ID]})
	}
	return out, nil
}

// Filter devuelve las claves de un tipo que llevan todas las etiquetas dadas por nombre. Un nombre que no existe
// no deja pasar nada, y se lista en unknown.
func (s *Service) Filter(ctx context.Context, p conv.Project, kind string, names []string) (keys []string, unknown []string, err error) {
	all, err := s.Effective(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	byName := map[string]uuid.UUID{}
	for _, l := range all {
		for _, f := range l.Formerly {
			byName[strings.ToLower(f)] = l.ID
		}
	}
	for _, l := range all { // el nombre de hoy manda sobre uno viejo
		byName[strings.ToLower(l.Name)] = l.ID
	}
	var ids []uuid.UUID
	for _, n := range names {
		if id, ok := byName[strings.ToLower(n)]; ok {
			ids = append(ids, id)
		} else {
			unknown = append(unknown, n)
		}
	}
	if len(unknown) > 0 || len(ids) == 0 {
		return nil, unknown, nil
	}
	keys, err = s.q.SubjectKeysWithLabels(ctx, store.SubjectKeysWithLabelsParams{ProjectID: p.ID, SubjectKind: kind, Column3: ids, Column4: int32(len(ids))})
	return keys, nil, err
}

func fromRow(l store.Label) Label {
	return Label{ID: l.ID, Name: l.Name, Color: l.Color, Description: l.Description, Inherited: l.ProjectID == nil}
}

func isUnique(err error) bool { return store.IsUnique(err) }

// Query es una búsqueda con filtros: `etiqueta:bug etiqueta:"buen primer cambio" agente:robot texto libre`.
type Query struct {
	Labels []string
	Agent  string
	Text   string
}

// ParseQuery separa los filtros del texto libre. Acepta `etiqueta:` y `label:`, con comillas para nombres con espacios.
func ParseQuery(q string) Query {
	var out Query
	var rest []string
	for _, tok := range splitTokens(q) {
		low := strings.ToLower(tok)
		switch {
		case strings.HasPrefix(low, "etiqueta:"), strings.HasPrefix(low, "label:"):
			v := unquote(tok[strings.IndexByte(tok, ':')+1:])
			if v != "" {
				out.Labels = append(out.Labels, v)
			}
		case strings.HasPrefix(low, "agente:"):
			out.Agent = unquote(tok[strings.IndexByte(tok, ':')+1:])
		default:
			rest = append(rest, tok)
		}
	}
	out.Text = strings.Join(rest, " ")
	return out
}

// String vuelve a escribir la búsqueda.
func (q Query) String() string {
	var p []string
	for _, l := range q.Labels {
		if strings.ContainsAny(l, " \t") {
			l = strconv.Quote(l)
		}
		p = append(p, "etiqueta:"+l)
	}
	if q.Agent != "" {
		p = append(p, "agente:"+q.Agent)
	}
	if q.Text != "" {
		p = append(p, q.Text)
	}
	return strings.Join(p, " ")
}

func splitTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inq := false
	for _, r := range s {
		switch {
		case r == '"':
			inq = !inq
			cur.WriteRune(r)
		case (r == ' ' || r == '\t') && !inq:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	return strings.TrimSpace(v)
}
