package releases

// Cómo se agrupan por etiqueta las notas generadas: secciones en orden, una para lo que no encaja («Otros») y etiquetas que dejan
// un cambio fuera. Es lo de `.github/release.yml`, pero en los ajustes del proyecto.
//
// Las etiquetas que cuentan son las puestas en este proyecto al cambio, a su propuesta o a los issues que cerró, y solo si esa
// propuesta o ese issue salen en las notas: de lo que la moderación ocultó y de otros proyectos no se lee ni la etiqueta.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Topes de los ajustes.
const (
	MaxNoteSections   = 20
	MaxSectionLabels  = 20
	MaxExcludedLabels = 20
	MaxSectionTitle   = 60
)

// noteOther es la sección de lo que no encaja en ninguna.
const noteOther = "Otros"

// NoteSection es una sección de las notas: su título y las etiquetas que llevan un cambio a ella.
type NoteSection struct {
	Title  string   `json:"title"`
	Labels []string `json:"labels"`
}

// NoteRules es cómo se agrupan las notas de un proyecto. Las secciones van en orden y un cambio entra en la primera que le toque.
type NoteRules struct {
	Sections []NoteSection `json:"sections"`
	Exclude  []string      `json:"exclude"`
}

// DefaultNoteSections son las secciones de quien no eligió otras: salen de las etiquetas de fábrica.
func DefaultNoteSections() []NoteSection {
	return []NoteSection{
		{Title: "Novedades", Labels: []string{"mejora"}},
		{Title: "Errores corregidos", Labels: []string{"bug"}},
		{Title: "Documentación", Labels: []string{"documentación"}}, // idioma: no (contenido de las notas o detalle del error para la API)
	}
}

// NoteRules son los ajustes del proyecto. custom dice si las secciones son suyas; si no, vienen las de omisión.
func (s *Service) NoteRules(ctx context.Context, projectID uuid.UUID) (rules NoteRules, custom bool, err error) {
	rules = NoteRules{Sections: []NoteSection{}, Exclude: []string{}}
	row, err := s.q.GetReleaseNoteSettings(ctx, projectID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return rules, false, err
	}
	if err == nil {
		if err := json.Unmarshal(row.Sections, &rules.Sections); err != nil {
			return rules, false, err
		}
		rules.Exclude = append(rules.Exclude, row.Exclude...)
	}
	if len(rules.Sections) == 0 {
		rules.Sections = DefaultNoteSections()
		return rules, false, nil
	}
	return rules, true, nil
}

// SaveNoteRules sustituye los ajustes. Sin secciones, las de omisión; sin nada, el proyecto queda como recién creado. Quien llama
// ya comprobó que by puede cambiar los ajustes de p. Devuelve lo que queda en vigor.
func (s *Service) SaveNoteRules(ctx context.Context, p store.Project, by authz.Actor, in NoteRules) (NoteRules, error) {
	clean, err := CleanNoteRules(in)
	if err != nil {
		return NoteRules{}, err
	}
	if len(clean.Sections) == 0 && len(clean.Exclude) == 0 {
		err = s.q.DeleteReleaseNoteSettings(ctx, p.ID)
	} else {
		raw, _ := json.Marshal(clean.Sections)
		err = s.q.UpsertReleaseNoteSettings(ctx, store.UpsertReleaseNoteSettingsParams{ProjectID: p.ID, Sections: raw, Exclude: clean.Exclude})
	}
	if err != nil {
		return NoteRules{}, err
	}
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &p.OrgID, Action: audit.ReleaseNotesSettings, ResourceKind: "project", ResourceID: p.ID.String(),
		Result: audit.OK, Detail: map[string]any{"secciones": clean.Sections, "fuera": clean.Exclude}}.By(by))
	out, _, err := s.NoteRules(ctx, p.ID)
	return out, err
}

// CleanNoteRules recorta, quita lo repetido y comprueba los topes.
func CleanNoteRules(in NoteRules) (NoteRules, error) {
	out := NoteRules{Sections: []NoteSection{}, Exclude: []string{}}
	if len(in.Sections) > MaxNoteSections {
		return out, badEntregaA(campoerr.Dato{Field: "sections", Max: MaxNoteSections}, func(ctx context.Context) string { return textos.EntregaAMaxSecciones.T(ctx, MaxNoteSections) })
	}
	names := func(in []string, limit int, where idioma.Texto) ([]string, error) {
		list := []string{}
		seen := map[string]bool{}
		for _, n := range in {
			n = strings.TrimSpace(n)
			if n == "" || seen[strings.ToLower(n)] {
				continue
			}
			if !labels.ValidName(n) {
				return nil, badEntregaA(campoerr.Dato{Field: "labels", Expected: "nombres de etiqueta sin comillas ni comas", Max: 50}, func(ctx context.Context) string { return textos.EntregaANombreEtiqueta.T(ctx, clipRunes(n, 60)) }) // idioma: no (contenido de las notas o detalle del error para la API)
			}
			seen[strings.ToLower(n)] = true
			list = append(list, n)
		}
		if len(list) > limit {
			return nil, badEntregaA(campoerr.Dato{Field: "labels", Max: limit}, func(ctx context.Context) string { return textos.EntregaAMaxEtiquetas.T(ctx, where.T(ctx), limit) })
		}
		return list, nil
	}
	titles := map[string]bool{}
	for _, sec := range in.Sections {
		title, _ := issues.VisibleLine(sec.Title)
		title = strings.TrimSpace(title)
		list, err := names(sec.Labels, MaxSectionLabels, textos.EntregaACadaSeccion)
		if err != nil {
			return out, err
		}
		if title == "" && len(list) > 0 {
			title = list[0]
		}
		switch {
		case title == "" && len(list) == 0:
			continue
		case utf8.RuneCountInString(title) > MaxSectionTitle:
			return out, badEntregaA(campoerr.Dato{Field: "sections[].title", Max: MaxSectionTitle}, func(ctx context.Context) string { return textos.EntregaATituloSeccion.T(ctx, MaxSectionTitle) })
		case len(list) == 0:
			return out, badEntregaA(campoerr.Dato{Field: "sections[].labels", Min: 1}, func(ctx context.Context) string { return textos.EntregaASeccionSinLabel.T(ctx, title) })
		case strings.EqualFold(title, noteOther):
			return out, badEntregaA(campoerr.Dato{Field: "sections[].title", Expected: "otro título"}, func(ctx context.Context) string { return textos.EntregaATituloReservado.T(ctx, noteOther) }) // idioma: no (contenido de las notas o detalle del error para la API)
		case titles[strings.ToLower(title)]:
			return out, badEntregaA(campoerr.Dato{Field: "sections[].title", Expected: "un título sin repetir"}, func(ctx context.Context) string { return textos.EntregaASeccionRepetida.T(ctx, title) }) // idioma: no (contenido de las notas o detalle del error para la API)
		}
		titles[strings.ToLower(title)] = true
		out.Sections = append(out.Sections, NoteSection{Title: title, Labels: list})
	}
	var err error
	out.Exclude, err = names(in.Exclude, MaxExcludedLabels, textos.EntregaAListaExclusion)
	return out, err
}

// badEntregaA es bad con la frase en los dos idiomas.
func badEntregaA(d campoerr.Dato, f textos.EntregaAFrase) error {
	return textos.EntregaAConFrase(bad(d, "%s", f.ES()), f)
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// ParseNoteSections lee las secciones como se escriben en los ajustes, una por línea: «Título = etiqueta, etiqueta», o solo las
// etiquetas (el título es la primera).
func ParseNoteSections(text string) []NoteSection {
	out := []NoteSection{}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		title, list, found := strings.Cut(line, "=")
		if !found {
			title, list = "", line
		}
		out = append(out, NoteSection{Title: strings.TrimSpace(title), Labels: ParseNoteExclude(list)})
	}
	return out
}

// ParseNoteExclude lee una lista de etiquetas separadas por comas o por líneas.
func ParseNoteExclude(text string) []string {
	out := []string{}
	for _, n := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// FormatNoteSections vuelve a escribir las secciones como las lee ParseNoteSections.
func FormatNoteSections(list []NoteSection) string {
	var b strings.Builder
	for _, sec := range list {
		b.WriteString(sec.Title + " = " + strings.Join(sec.Labels, ", ") + "\n")
	}
	return b.String()
}

// ---------- al generar ----------

// labelSet son nombres de etiqueta en minúsculas.
type labelSet map[string]bool

func (a labelSet) add(b labelSet) {
	for n := range b {
		a[n] = true
	}
}

// section es la primera sección a la que lleva alguna de esas etiquetas (-1: ninguna).
func (r NoteRules) section(set labelSet) int {
	return slices.IndexFunc(r.Sections, func(sec NoteSection) bool {
		return slices.ContainsFunc(sec.Labels, func(n string) bool { return set[strings.ToLower(n)] })
	})
}

func (r NoteRules) excludes(set labelSet) bool {
	return slices.ContainsFunc(r.Exclude, func(n string) bool { return set[strings.ToLower(n)] })
}

// noteTags son las etiquetas de lo que se va a contar: por @N (las del cambio, su propuesta y los issues que cerró) y por issue.
type noteTags struct {
	tx    map[int64]labelSet
	issue map[int32]labelSet
}

// noteLabels lee esas etiquetas, siempre las puestas en p. props y closed ya vienen filtrados de lo que no se puede contar; de
// una propuesta oculta no se lee nada.
func (s *Service) noteLabels(ctx context.Context, p store.Project, txs []int64, props []store.ReleaseNoteProposalsRow, closed []store.ReleaseNoteIssuesRow) (noteTags, error) {
	out := noteTags{tx: map[int64]labelSet{}, issue: map[int32]labelSet{}}
	if s.labels == nil {
		return out, nil
	}
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug}
	read := func(kind string, keys []string) (map[string]labelSet, error) {
		slices.Sort(keys)
		byKey, err := s.labels.ForSubjects(ctx, cp, kind, slices.Compact(keys))
		if err != nil {
			return nil, err
		}
		sets := map[string]labelSet{}
		for key, list := range byKey {
			set := labelSet{}
			for _, l := range list {
				set[strings.ToLower(l.Name)] = true
				for _, old := range l.Formerly { // los ajustes pueden nombrar una etiqueta que luego se fusionó
					set[strings.ToLower(old)] = true
				}
			}
			sets[key] = set
		}
		return sets, nil
	}
	put := func(tx int64, set labelSet) {
		if out.tx[tx] == nil {
			out.tx[tx] = labelSet{}
		}
		out.tx[tx].add(set)
	}

	var keys []string
	for _, tx := range txs {
		keys = append(keys, strconv.FormatInt(tx, 10))
	}
	lands, err := read("land", keys)
	if err != nil {
		return out, err
	}
	for _, tx := range txs {
		put(tx, lands[strconv.FormatInt(tx, 10)])
	}
	keys = nil
	for _, pr := range props {
		if !pr.Hidden {
			keys = append(keys, strconv.Itoa(int(pr.Number)))
		}
	}
	proposals, err := read("proposal", keys)
	if err != nil {
		return out, err
	}
	for _, pr := range props {
		if !pr.Hidden {
			put(pr.MergedTx, proposals[strconv.Itoa(int(pr.Number))])
		}
	}
	keys = nil
	for _, i := range closed {
		keys = append(keys, strconv.Itoa(int(i.Number)))
	}
	closedSets, err := read("issue", keys)
	if err != nil {
		return out, err
	}
	for _, i := range closed {
		set := closedSets[strconv.Itoa(int(i.Number))]
		out.issue[i.Number] = set
		put(i.Tx, set)
	}
	return out, nil
}
