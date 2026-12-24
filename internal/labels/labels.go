// Package labels son las etiquetas personalizadas de jighub: cada proyecto define las suyas (nombre, color y
// descripción) y hereda un juego por defecto de la organización. Se aplican a cualquier sujeto de internal/conv (lands
// hoy; issues y propuestas después), y sirven para filtrar con `etiqueta:nombre`.
package labels

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// Errores que la web muestra tal cual.
var (
	ErrName     = errors.New("el nombre debe tener entre 1 y 50 caracteres y no puede llevar comillas, comas ni saltos de línea")
	ErrColor    = errors.New("el color debe ser un valor hexadecimal de seis cifras, por ejemplo 2563eb")
	ErrDesc     = errors.New("la descripción admite hasta 200 caracteres")
	ErrTaken    = errors.New("ya hay una etiqueta con ese nombre")
	ErrNotFound = errors.New("esa etiqueta no existe en este proyecto")
	// Lo que sigue siendo de quien mantiene aunque colaborar baste para crear, cambiar y borrar a la papelera.
	ErrRename = errors.New("cambiar el nombre de una etiqueta es de quien mantiene el proyecto (rol Mantenedor y `project.settings`); puedes cambiar su color y su descripción")
	ErrShadow = errors.New("ese nombre es de una etiqueta del juego de la organización: taparla en el proyecto es de quien lo mantiene (rol Mantenedor y `project.settings`); usa la heredada u otro nombre")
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
			err = fmt.Errorf("la etiqueta «%s» está repetida", in.Name)
		}
		if err != nil {
			return nil, fmt.Errorf("línea %d: %w", n+1, err)
		}
		seen[strings.ToLower(in.Name)] = true
		out = append(out, in)
	}
	if len(out) > MaxSet {
		return nil, fmt.Errorf("el juego admite %d etiquetas como mucho", MaxSet)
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

// SeedOrg crea el juego por defecto de la organización la primera vez (una sola vez: si alguien borra todas, no vuelven).
func (s *Service) SeedOrg(ctx context.Context, orgID uuid.UUID) error {
	n, err := s.q.MarkLabelsSeeded(ctx, orgID)
	if err != nil || n == 0 {
		return err
	}
	for _, d := range Default {
		if _, err := s.q.CreateLabel(ctx, store.CreateLabelParams{OrgID: orgID, Name: d.Name, Color: d.Color, Description: d.Desc}); err != nil && !isUnique(err) {
			return err
		}
	}
	return nil
}

// Effective devuelve las etiquetas de un proyecto: las suyas y las de la organización que no redefine, por nombre.
func (s *Service) Effective(ctx context.Context, p conv.Project) ([]Label, error) {
	if err := s.SeedOrg(ctx, p.OrgID); err != nil {
		return nil, err
	}
	org, err := s.q.ListOrgLabels(ctx, p.OrgID)
	if err != nil {
		return nil, err
	}
	mine, err := s.q.ListProjectLabels(ctx, &p.ID)
	if err != nil {
		return nil, err
	}
	usage, err := s.q.LabelUsage(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	// Un proyecto que nació con el juego de su organización no hereda las de fábrica.
	own, err := s.q.ProjectHasOwnLabels(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	uses := map[uuid.UUID]int{}
	for _, u := range usage {
		uses[u.LabelID] = int(u.N)
	}
	taken := map[string]bool{}
	var out []Label
	for _, l := range mine {
		taken[strings.ToLower(l.Name)] = true
		out = append(out, Label{ID: l.ID, Name: l.Name, Color: l.Color, Description: l.Description, Uses: uses[l.ID]})
	}
	for _, l := range org {
		if !taken[strings.ToLower(l.Name)] && !(own && IsFactory(l.Name)) {
			out = append(out, Label{ID: l.ID, Name: l.Name, Color: l.Color, Description: l.Description, Inherited: true, Uses: uses[l.ID]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	former, err := s.former(ctx, p.ID)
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
	data := map[string]any{"label": l.Name, "color": l.Color}
	apply := func(ctx context.Context, q *store.Queries) (int64, error) {
		return q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: l.ID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, AppliedBy: actor.Name})
	}
	if Group(l.Name) == "" {
		return s.conv.LabelChange(ctx, sub, actor, "labeled", data, apply)
	}
	return s.conv.LabelSwap(ctx, sub, actor, data, func(ctx context.Context, q *store.Queries) (int64, []map[string]any, error) {
		rows, err := q.LabelsForSubjects(ctx, store.LabelsForSubjectsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, Column3: []string{sub.Key}})
		if err != nil {
			return 0, nil, err
		}
		var removed []map[string]any
		for _, o := range rows {
			if o.ID == l.ID || !SameGroup(o.Name, l.Name) {
				continue
			}
			n, err := q.RemoveLabel(ctx, store.RemoveLabelParams{LabelID: o.ID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
			if err != nil {
				return 0, nil, err
			}
			if n > 0 {
				removed = append(removed, map[string]any{"label": o.Name, "color": o.Color})
			}
		}
		n, err := apply(ctx, q)
		return n, removed, err
	})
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
	var former map[uuid.UUID][]string
	if len(rows) > 0 {
		if former, err = s.former(ctx, p.ID); err != nil {
			return nil, err
		}
	}
	for _, r := range rows {
		out[r.SubjectKey] = append(out[r.SubjectKey], Label{ID: r.ID, Name: r.Name, Color: r.Color, Description: r.Description, Inherited: r.ProjectID == nil, Formerly: former[r.ID]})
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

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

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
