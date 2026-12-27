package issues

import (
	"context"
	"regexp"
	"slices"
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

// Tipos de issue: unos pocos que define la organización (o quien administra un espacio personal), con color. Cada issue tiene
// uno o ninguno. No es la clase (`Kind`: issue, pregunta o idea), que viene de la plantilla. Quién puede definirlos o ponerlos
// lo comprueba quien llama. docs/diseno/TIPOS-DE-ISSUE.md.

const (
	MaxTypes    = 10
	MaxTypeName = 30
	// NoType es cómo se busca «sin tipo»: `tipo:ninguno`.
	NoType = "ninguno"
)

// Errores que la web muestra tal cual.
var (
	ErrTypeName     = idioma.NuevoError(textos.IssuesETipoNombre)
	ErrTypeReserved = idioma.NuevoError(textos.IssuesETipoReservado)
	ErrTypeColor    = idioma.NuevoError(textos.IssuesETipoColor)
	ErrTypeTaken    = idioma.NuevoError(textos.IssuesETipoRepetido)
	ErrTypeLimit    = idioma.NuevoError(textos.IssuesETipoTope)
	ErrType         = idioma.NuevoError(textos.IssuesETipoNoExiste)
)

// Type es un tipo de issue de una organización. Uses cuenta los issues que lo tienen (solo en Types).
type Type struct {
	ID    uuid.UUID
	Name  string
	Color string // seis cifras hexadecimales, sin #
	Uses  int
}

// Hex es el color con almohadilla.
func (t Type) Hex() string { return "#" + t.Color }

// TypeColors son los colores sobrios que se ofrecen.
var TypeColors = []struct {
	Color, Name string
	Label       idioma.Texto // Name en el idioma de quien mira
}{
	{"a34b45", "Teja", textos.IssuesEColorTeja}, {"8a6d2f", "Ocre", textos.IssuesEColorOcre},
	{"47745a", "Verde", textos.IssuesEColorVerde}, {"3f7480", "Petróleo", textos.IssuesEColorPetroleo},
	{"4a6691", "Azul", textos.IssuesEColorAzul}, {"6d5b8c", "Ciruela", textos.IssuesEColorCiruela},
	{"6b7280", "Gris", textos.IssuesEColorGris},
}

var typeColorRE = regexp.MustCompile(`^[0-9a-f]{6}$`)

func cleanType(name, color string) (string, string, error) {
	name = strings.TrimSpace(name)
	color = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(color), "#"))
	if n := utf8.RuneCountInString(name); n < 1 || n > MaxTypeName || strings.ContainsAny(name, "\",:\r\n\t") {
		return "", "", ErrTypeName
	}
	if l := strings.ToLower(name); has(Kinds, l) || slices.Contains([]string{NoType, "none", "*"}, l) {
		return "", "", ErrTypeReserved
	}
	if !typeColorRE.MatchString(color) {
		return "", "", ErrTypeColor
	}
	return name, color, nil
}

// originTypeNames: cómo se llaman en GitHub y en Jira los tipos que aquí vienen de fábrica en castellano. Solo se mira si no
// hay un tipo con el nombre tal cual.
var originTypeNames = map[string]string{"bug": "Error", "feature": "Función", "new feature": "Función", "task": "Tarea"}

// CleanTypeName deja el nombre de un tipo que viene de fuera en una línea, sin caracteres de control ni invisibles. Uno más
// largo que un tipo de aquí se corta con «…», y así no puede coincidir con ninguno.
func CleanTypeName(s string) string {
	if len(s) > 400 {
		s = s[:400]
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Cf, r):
			return -1
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxTypeName {
		s = string(r[:MaxTypeName]) + "…"
	}
	return s
}

// MatchType busca entre los tipos el que corresponde al nombre que dice un origen externo (GitHub, GitLab o un CSV): el que
// se llama igual, sin distinguir mayúsculas, o el equivalente de originTypeNames. No crea nada.
func MatchType(types []Type, said string) (Type, bool) {
	said = CleanTypeName(said)
	for _, name := range []string{said, originTypeNames[strings.ToLower(said)]} {
		if name == "" {
			continue
		}
		for _, t := range types {
			if strings.EqualFold(t.Name, name) {
				return t, true
			}
		}
	}
	return Type{}, false
}

// importType resuelve el tipo de un issue importado en la organización del proyecto. Si no hay ninguno que corresponda,
// devuelve el nombre, ya limpio, para que la importación lo diga.
func (s *Service) importType(ctx context.Context, p conv.Project, said string) (id *uuid.UUID, unknown string, err error) {
	if said = CleanTypeName(said); said == "" {
		return nil, "", nil
	}
	all, err := s.Types(ctx, p.OrgID)
	if err != nil {
		return nil, "", err
	}
	if t, ok := MatchType(all, said); ok {
		return &t.ID, "", nil
	}
	return nil, said, nil
}

func (s *Service) seedTypes(ctx context.Context, org uuid.UUID) error {
	if db.EsSoloLectura(ctx) { // una precarga no puede sembrar: si ya se sembró, no hace falta
		if ya, err := s.q.IssueTypesSeeded(ctx, org); err != nil || ya {
			return err
		}
	}
	return s.q.SeedIssueTypes(ctx, org)
}

// Types devuelve los tipos de la organización, por nombre. La primera vez siembra los de fábrica (Error, Función, Tarea).
func (s *Service) Types(ctx context.Context, org uuid.UUID) ([]Type, error) {
	if err := s.seedTypes(ctx, org); err != nil {
		return nil, err
	}
	rows, err := s.q.ListIssueTypes(ctx, org)
	if err != nil {
		return nil, err
	}
	out := make([]Type, 0, len(rows))
	for _, r := range rows {
		out = append(out, Type{ID: r.ID, Name: r.Name, Color: r.Color, Uses: int(r.Uses)})
	}
	return out, nil
}

// TypeByName busca un tipo de la organización por su nombre, sin distinguir mayúsculas. ErrType si no está.
func (s *Service) TypeByName(ctx context.Context, org uuid.UUID, name string) (Type, error) {
	all, err := s.Types(ctx, org)
	if err != nil {
		return Type{}, err
	}
	name = strings.TrimSpace(name)
	for _, t := range all {
		if strings.EqualFold(t.Name, name) {
			return t, nil
		}
	}
	return Type{}, ErrType
}

// CreateType añade un tipo a la organización.
func (s *Service) CreateType(ctx context.Context, org uuid.UUID, name, color string) (Type, error) {
	name, color, err := cleanType(name, color)
	if err != nil {
		return Type{}, err
	}
	var out Type
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.SeedIssueTypes(ctx, org); err != nil {
			return err
		}
		// Con la fila bloqueada, dos altas a la vez no pasan el tope.
		if _, err := q.LockIssueTypes(ctx, org); err != nil {
			return err
		}
		n, err := q.CountIssueTypes(ctx, org)
		if err != nil {
			return err
		}
		if int(n) >= MaxTypes {
			return ErrTypeLimit
		}
		r, err := q.InsertIssueType(ctx, store.InsertIssueTypeParams{OrgID: org, Name: name, Color: color})
		if isUnique(err) {
			return ErrTypeTaken
		} else if err != nil {
			return err
		}
		out = Type{ID: r.ID, Name: r.Name, Color: r.Color}
		return nil
	})
	return out, err
}

// UpdateType cambia el nombre y el color. Los issues que lo tienen enseñan el nuevo.
func (s *Service) UpdateType(ctx context.Context, org, id uuid.UUID, name, color string) error {
	name, color, err := cleanType(name, color)
	if err != nil {
		return err
	}
	n, err := s.q.UpdateIssueType(ctx, store.UpdateIssueTypeParams{ID: id, OrgID: org, Name: name, Color: color})
	switch {
	case isUnique(err):
		return ErrTypeTaken
	case err != nil:
		return err
	case n == 0:
		return ErrType
	}
	return nil
}

// DeleteType borra un tipo: sus issues quedan sin tipo.
func (s *Service) DeleteType(ctx context.Context, org uuid.UUID, by authz.Actor, id uuid.UUID) error {
	del := func(ctx context.Context, q store.Querier) error {
		n, err := q.DeleteIssueType(ctx, store.DeleteIssueTypeParams{ID: id, OrgID: org})
		if err == nil && n == 0 {
			return ErrType
		}
		return err
	}
	if by.IsHuman() {
		return del(ctx, s.q)
	}
	// Solo lo de esta organización entra en su papelera.
	types, err := s.q.ListIssueTypes(ctx, org)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(types, func(t store.ListIssueTypesRow) bool { return t.ID == id }) {
		return ErrType
	}
	return papelera.Delete(ctx, s.pool, by, papelera.What{Kind: papelera.IssueType, ID: id, Org: org}, func(ctx context.Context, tx pgx.Tx) error {
		return del(ctx, store.New(tx))
	})
}

// SetType pone el tipo de un issue por su nombre; vacío lo quita.
func (s *Service) SetType(ctx context.Context, p conv.Project, number int, actor conv.Actor, name string) error {
	var id *uuid.UUID
	to := ""
	if name = strings.TrimSpace(name); name != "" {
		t, err := s.TypeByName(ctx, p.OrgID, name)
		if err != nil {
			return err
		}
		id, to = &t.ID, t.Name
	}
	old, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	if err := s.fillTypes(ctx, []conv.Project{p}, []*Issue{&old}); err != nil {
		return err
	}
	if old.Type == to {
		return nil
	}
	n, err := s.q.SetIssueType(ctx, store.SetIssueTypeParams{ProjectID: p.ID, Number: int32(number), TypeID: id})
	if err != nil {
		return err
	}
	if n == 0 { // borrado entretanto
		return ErrType
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "typed", map[string]any{"from": old.Type, "to": to})
}

// fillTypes pone nombre y color a los issues que tienen tipo. Solo vale un tipo de la organización del proyecto del issue.
func (s *Service) fillTypes(ctx context.Context, ps []conv.Project, items []*Issue) error {
	if !slices.ContainsFunc(items, func(i *Issue) bool { return i.TypeID != nil }) {
		return nil
	}
	orgOf := map[uuid.UUID]uuid.UUID{}
	var orgs []uuid.UUID
	for _, p := range ps {
		orgOf[p.ID] = p.OrgID
		if !slices.Contains(orgs, p.OrgID) {
			orgs = append(orgs, p.OrgID)
		}
	}
	rows, err := s.q.IssueTypesForOrgs(ctx, orgs)
	if err != nil {
		return err
	}
	byID := map[uuid.UUID]store.IssueType{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	for _, i := range items {
		if i.TypeID == nil {
			continue
		}
		if t, ok := byID[*i.TypeID]; ok && t.OrgID == orgOf[i.ProjectID] {
			i.Type, i.TypeColor = t.Name, t.Color
		} else {
			i.TypeID = nil
		}
	}
	return nil
}
