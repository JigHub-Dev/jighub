package releases

// El número de la siguiente versión de una línea. Solo se propone: no se crea nada. Cuánto sube lo deciden las etiquetas y las
// secciones con que se agrupan las notas generadas, sobre el mismo rango (lo deshecho no cuenta); cómo se escribe, las
// versiones que el proyecto ya publicó.

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/mensaje"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// Cuánto sube el número, de menos a más.
const (
	bumpPatch = iota
	bumpMinor
	bumpMajor
)

var bumpNames = [...]string{"parche", "menor", "mayor"}

// maxDeciding es cuántos cambios se nombran entre los que deciden.
const maxDeciding = 10

var (
	majorLabels = []string{"incompatible", "rompe", "rompe compatibilidad", "rompe-compatibilidad", "breaking", "breaking change", "breaking-change", "major", "mayor"}
	minorLabels = []string{"mejora", "novedad", "funcionalidad", "feature", "enhancement", "minor", "menor"}
	// Los títulos de las secciones de las notas dicen lo mismo de las etiquetas propias de cada proyecto.
	majorTitleRE = regexp.MustCompile(`incompatib|rompe|breaking`)
	minorTitleRE = regexp.MustCompile(`novedad|mejora|funcionalidad|funciones|feature|enhancement`)
	otherTitleRE = regexp.MustCompile(`error|correc|arregl|fix|bug|documenta`)
	prereleaseRE = regexp.MustCompile(`^[._-]?(rc|alpha|beta|pre|preview|dev)`)
)

// NextVersion es el número que se propone para la siguiente versión de una línea.
type NextVersion struct {
	Tag string `json:"tag"` // vacío: no hay número que proponer, y Why dice por qué
	// Level: mayor, menor, parche, definitiva (la de una preliminar) o primera.
	Level  string `json:"level,omitempty"`
	Scheme string `json:"scheme,omitempty"` // semver, dos-numeros, un-numero o calendario
	Why    string `json:"why"`

	PreviousTag   string `json:"previous_tag,omitempty"`
	PreviousTx    uint64 `json:"previous_tx,omitempty"`
	PreviousTrunk string `json:"previous_trunk,omitempty"`
	Tx            uint64 `json:"tx"`
	Trunk         string `json:"trunk,omitempty"`

	Changes   int `json:"changes"`             // cambios que entraron y siguen dentro
	Unlabeled int `json:"unlabeled,omitempty"` // de ellos, sin ninguna etiqueta
	Excluded  int `json:"excluded,omitempty"`  // de ellos, los que una etiqueta deja fuera: no deciden
	// Deciding son los cambios que deciden cuánto sube (hasta 10) y DecidingTotal cuántos son.
	Deciding      []NextChange `json:"deciding"`
	DecidingTotal int          `json:"deciding_total"`
	Warnings      []string     `json:"warnings"`
	Truncated     bool         `json:"truncated,omitempty"`

	whyIn   []textos.EntregaAFrase // Why y Warnings para la web; las cadenas van en español, como las da la API
	warnsIn []textos.EntregaAFrase
}

// explain pone en Why las frases, una tras otra.
func (v *NextVersion) explain(said ...textos.EntregaAFrase) {
	v.whyIn = said
	v.Why = v.WhyIn(textos.EntregaAES())
}

// warn añade un aviso.
func (v *NextVersion) warn(said textos.EntregaAFrase) {
	v.warnsIn = append(v.warnsIn, said)
	v.Warnings = append(v.Warnings, said.ES())
}

// WhyIn es Why en el idioma de ctx.
func (v NextVersion) WhyIn(ctx context.Context) string {
	if len(v.whyIn) == 0 {
		return v.Why
	}
	parts := make([]string, len(v.whyIn))
	for i, said := range v.whyIn {
		parts[i] = said(ctx)
	}
	return strings.Join(parts, " ")
}

// WarningsIn es Warnings en el idioma de ctx.
func (v NextVersion) WarningsIn(ctx context.Context) []string {
	if len(v.warnsIn) != len(v.Warnings) {
		return v.Warnings
	}
	out := make([]string, len(v.warnsIn))
	for i, said := range v.warnsIn {
		out[i] = said(ctx)
	}
	return out
}

// NextChange es un cambio de los que deciden el número.
type NextChange struct {
	Tx       uint64   `json:"tx"`
	Trunk    string   `json:"trunk,omitempty"` // el tronco de Tx si el cambio solo existe allí
	Proposal int      `json:"proposal,omitempty"`
	Title    string   `json:"title"`
	Labels   []string `json:"labels,omitempty"`

	reverts string // el @N que revierte, si Title lo escribió jighub
}

// TitleIn es Title en el idioma de ctx: solo el de una reversión lo escribe jighub.
func (c NextChange) TitleIn(ctx context.Context) string {
	if c.reverts == "" {
		return c.Title
	}
	return textos.EntregaFSigRevierte.T(ctx, c.reverts)
}

// SuggestVersion propone el número de la versión que se cortaría en in.Tx (0: la punta) de in.Trunk, contando desde la
// publicada anterior de su línea. No mira in.Since ni in.Link. Quien llama ya comprobó que puede hacer land en p.
func (s *Service) SuggestVersion(ctx context.Context, p store.Project, in NotesRequest) (NextVersion, error) {
	in.Since = ""
	n, err := s.noted(ctx, p, in)
	out := NextVersion{Tx: n.tx, Trunk: n.trunk, Deciding: []NextChange{}, Warnings: []string{}}
	if err != nil {
		return out, err
	}
	out.Changes, out.Truncated = n.changes, n.truncated
	heads, err := s.Heads(ctx, p.ID, false)
	if err != nil {
		return out, err
	}
	if n.prev == nil {
		if len(heads) > 0 {
			out.explain(textos.EntregaFSigSinDesde.T)
			return out, nil
		}
		out.Level, out.Scheme = "primera", "semver"
		out.explain(textos.EntregaFSigPrimera.T)
		return out, s.freeTag(ctx, p, &out, []uint64{0, 1, 0}, 1, dotted("v"))
	}
	prev := n.prev
	out.PreviousTag, out.PreviousTx, out.PreviousTrunk = prev.Tag, prev.Tx, TrunkName(prev.Trunk)
	last, ok := splitTag(prev.Tag)
	if !ok {
		out.explain(func(ctx context.Context) string { return textos.EntregaFSigSinNumero.T(ctx, prev.Tag) })
		return out, nil
	}
	if prereleaseRE.MatchString(last.suffix) {
		tag := last.head + last.digits
		_, err := s.Get(ctx, p.ID, tag)
		if errors.Is(err, ErrNotFound) {
			out.Tag, out.Level = tag, "definitiva"
			out.explain(func(ctx context.Context) string { return textos.EntregaFSigPreliminar.T(ctx, prev.Tag) })
			out.warn(func(ctx context.Context) string { return textos.EntregaFSigOtraPreliminar.T(ctx, prev.Tag) })
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}

	level := s.weigh(n, &out)
	if level < 0 {
		out.explain(func(ctx context.Context) string { return textos.EntregaFSigNada.T(ctx, prev.Tag) })
		return out, nil
	}
	var family []tagParts
	for _, h := range heads {
		if t, ok := splitTag(h.Tag); ok && t.family == last.family {
			family = append(family, t)
		}
	}
	var what textos.EntregaAFrase
	switch {
	case level == bumpMajor:
		what = func(ctx context.Context) string {
			return textos.EntregaFSigIncompatibles.T(ctx, prev.Tag, out.DecidingTotal)
		}
	case level == bumpMinor:
		what = func(ctx context.Context) string {
			return textos.EntregaFSigNovedades.T(ctx, prev.Tag, out.DecidingTotal)
		}
	case out.DecidingTotal == 0:
		what = func(ctx context.Context) string { return textos.EntregaFSigFuera.T(ctx, prev.Tag) }
	default:
		what = func(ctx context.Context) string { return textos.EntregaFSigSinEtiqueta.T(ctx, prev.Tag) }
	}
	out.Level = bumpNames[level]

	if isCalendar(last, family) {
		out.Scheme = "calendario"
		out.explain(what, textos.EntregaFSigFecha.T)
		return out, s.nextByDate(ctx, p, &out, last, family)
	}

	width := len(last.nums)
	for _, t := range family {
		width = max(width, len(t.nums))
	}
	onTrunk := n.trunk != trunks.Principal
	nums, pos := nextNumbers(last.nums, width, level, onTrunk)
	switch len(nums) {
	case 1:
		out.Scheme = "un-numero"
		out.explain(what, textos.EntregaFSigUnNumero.T)
	case 2:
		out.Scheme = "dos-numeros"
		out.explain(what, raises(pos))
	default:
		out.Scheme = "semver"
		out.explain(what, raises(pos))
	}
	if level == bumpMajor && pos > 0 && last.nums[0] == 0 {
		out.Level = bumpNames[bumpMinor]
		out.warn(textos.EntregaFSigCeroSemver.T)
	}
	if level == bumpMajor && onTrunk {
		out.warn(textos.EntregaFSigTroncoVersion.T)
	}
	return out, s.freeTag(ctx, p, &out, nums, pos, dotted(last.head))
}

// weigh mira cuánto pide subir lo que entró y apunta en out los cambios que lo deciden. Devuelve -1 si no entró nada.
func (s *Service) weigh(n noted, out *NextVersion) int {
	by := bumpLabels(n.rules)
	hidden := map[int64]bool{}
	proposals := map[int64]store.ReleaseNoteProposalsRow{}
	for _, pr := range n.props {
		if pr.Hidden {
			hidden[pr.MergedTx] = true
		} else {
			proposals[pr.MergedTx] = pr
		}
	}
	type weighed struct {
		change NextChange
		level  int
	}
	var list []weighed
	level := -1
	// of es el @N en el índice: negativo si el cambio solo existe en un tronco de versión.
	where := func(of int64) (uint64, string) {
		if ref, mine := n.c.own[of]; mine {
			return ref.tx, ref.trunk
		}
		return uint64(of), ""
	}
	for _, r := range n.lands {
		if hidden[r.Tx] {
			continue
		}
		set := n.tags.tx[r.Tx]
		if n.rules.excludes(set) {
			out.Excluded++
			level = max(level, bumpPatch)
			continue
		}
		if len(set) == 0 {
			out.Unlabeled++
		}
		w := weighed{level: bumpPatch}
		for name := range set {
			w.level = max(w.level, by[name])
		}
		w.change.Tx, w.change.Trunk = where(r.Tx)
		title := mensaje.Titulo(r.Motive)
		if pr, ok := proposals[r.Tx]; ok {
			title, w.change.Proposal = pr.Title, int(pr.Number)
		}
		title, _ = issues.VisibleLine(title)
		w.change.Title = clipRunes(title, maxNoteText)
		for _, name := range slices.Sorted(maps.Keys(set)) {
			if w.level == bumpPatch || by[name] == w.level {
				w.change.Labels = append(w.change.Labels, name)
			}
		}
		level = max(level, w.level)
		list = append(list, w)
	}
	reverted := 0
	for _, u := range n.removed {
		if hidden[u.of] || n.rules.excludes(n.tags.tx[u.of]) {
			continue
		}
		reverted++
		w := weighed{level: bumpPatch}
		w.change.Tx, w.change.Trunk = where(u.by)
		of, trunk := where(u.of)
		w.change.reverts = TxRef(trunk, of)
		w.change.Title = textos.EntregaFSigRevierte.T(textos.EntregaAES(), w.change.reverts)
		level = max(level, bumpPatch)
		list = append(list, w)
	}
	for _, w := range list {
		if w.level != level {
			continue
		}
		out.DecidingTotal++
		if len(out.Deciding) < maxDeciding {
			out.Deciding = append(out.Deciding, w.change)
		}
	}
	if level >= 0 && level < bumpMajor && out.Unlabeled > 0 {
		n := out.Unlabeled
		out.warn(func(ctx context.Context) string { return textos.EntregaFSigSinEtiquetas.T(ctx, n) })
	}
	if level < bumpMajor && reverted > 0 {
		out.warn(textos.EntregaFSigReversion.T)
	}
	if level >= 0 && out.Truncated {
		out.warn(textos.EntregaFSigNoCupo.T)
	}
	return level
}

// bumpLabels dice cuánto sube cada etiqueta (en minúsculas): las de siempre y las de las secciones de las notas cuyo título lo
// diga. Las demás son un parche.
func bumpLabels(rules NoteRules) map[string]int {
	out := map[string]int{}
	for _, name := range minorLabels {
		out[name] = bumpMinor
	}
	for _, name := range majorLabels {
		out[name] = bumpMajor
	}
	for _, sec := range rules.Sections {
		title := strings.ToLower(sec.Title)
		var level int
		switch {
		case majorTitleRE.MatchString(title):
			level = bumpMajor
		case minorTitleRE.MatchString(title) && !otherTitleRE.MatchString(title):
			level = bumpMinor
		default:
			continue
		}
		for _, name := range sec.Labels {
			name = strings.ToLower(name)
			out[name] = max(out[name], level)
		}
	}
	return out
}

// tagParts es una etiqueta partida para escribir la siguiente igual: lo de delante tal cual, los números y lo de detrás.
type tagParts struct {
	head, digits, suffix, family string
	parts                        []string
	nums                         []uint64
}

func splitTag(tag string) (tagParts, bool) {
	v, ok := parseVersion(tag)
	low := strings.ToLower(tag)
	if !ok || len(low) != len(tag) {
		return tagParts{}, false
	}
	m := versionRE.FindStringSubmatch(low)
	return tagParts{head: tag[:len(m[1])], digits: m[2], suffix: m[3], family: v.prefix, parts: strings.Split(m[2], "."), nums: v.nums}, true
}

// nextNumbers sube los números de la anterior. width son los que usa el proyecto y onTrunk que sale del tronco de una versión,
// donde un parche de «v1» es «v1.0.1». pos es el número que subió.
func nextNumbers(last []uint64, width, level int, onTrunk bool) (nums []uint64, pos int) {
	size := min(max(width, len(last)), 3)
	if onTrunk && level == bumpPatch {
		size = 3
	}
	if onTrunk && level == bumpMinor {
		size = max(size, 2)
	}
	nums = make([]uint64, size)
	copy(nums, last)
	switch size {
	case 1:
	case 2:
		if level != bumpMajor {
			pos = 1
		}
	default:
		pos = bumpMajor - level
	}
	if level == bumpMajor && size > 1 && nums[0] == 0 {
		pos = 1
	}
	nums[pos]++
	for i := pos + 1; i < size; i++ {
		nums[i] = 0
	}
	return nums, pos
}

// isCalendar dice si el proyecto numera por año y mes (2026.12, 26.04.1).
func isCalendar(last tagParts, family []tagParts) bool {
	if len(last.nums) < 2 || last.nums[1] < 1 || last.nums[1] > 12 {
		return false
	}
	year := last.nums[0]
	if year >= 2000 && year < 2200 {
		return true
	}
	// Con dos cifras de año solo se sabe por un mes con cero delante: «26.04».
	return year >= 20 && year <= 99 && slices.ContainsFunc(family, paddedMonth)
}

func paddedMonth(t tagParts) bool {
	return len(t.parts) >= 2 && len(t.parts[1]) == 2 && t.parts[1][0] == '0'
}

// nextByDate es el número por fecha: el mes de hoy, y si ya salió uno de este mes, el siguiente de su cuenta.
func (s *Service) nextByDate(ctx context.Context, p store.Project, out *NextVersion, last tagParts, family []tagParts) error {
	now := s.now().UTC()
	year, month := uint64(now.Year()), uint64(now.Month())
	if last.nums[0] < 100 {
		year %= 100
	}
	base := last.head + last.parts[0] + "." + last.parts[1]
	count := uint64(1)
	if len(last.nums) >= 3 {
		count = last.nums[2] + 1
	}
	if year > last.nums[0] || (year == last.nums[0] && month > last.nums[1]) {
		m := strconv.FormatUint(month, 10)
		if month < 10 && slices.ContainsFunc(family, paddedMonth) {
			m = "0" + m
		}
		base = last.head + strconv.FormatUint(year, 10) + "." + m
		count = 0
	}
	three := len(last.nums) >= 3
	return s.freeTag(ctx, p, out, []uint64{count}, 0, func(n []uint64) string {
		if n[0] == 0 && !three {
			return base
		}
		return base + "." + strconv.FormatUint(n[0], 10)
	})
}

// freeTag pone en out la primera etiqueta que no tenga ninguna versión, tampoco en borrador, subiendo la posición pos.
func (s *Service) freeTag(ctx context.Context, p store.Project, out *NextVersion, nums []uint64, pos int, write func([]uint64) string) error {
	taken := ""
	for range 100 {
		tag := write(nums)
		_, err := s.Get(ctx, p.ID, tag)
		if errors.Is(err, ErrNotFound) {
			out.Tag = tag
			if taken != "" {
				out.warn(func(ctx context.Context) string { return textos.EntregaFSigYaExiste.T(ctx, taken) })
			}
			return nil
		}
		if err != nil {
			return err
		}
		if taken == "" {
			taken = tag
		}
		nums[pos]++
	}
	out.warn(textos.EntregaFSigCogidos.T)
	return nil
}

// dotted escribe los números separados por puntos detrás de head.
func dotted(head string) func([]uint64) string {
	return func(nums []uint64) string {
		parts := make([]string, len(nums))
		for i, n := range nums {
			parts[i] = strconv.FormatUint(n, 10)
		}
		return head + strings.Join(parts, ".")
	}
}

// raises dice qué número sube: pos es 0, 1 o 2.
func raises(pos int) textos.EntregaAFrase {
	return [...]idioma.Texto{textos.EntregaFSigSubePrimero, textos.EntregaFSigSubeSegundo, textos.EntregaFSigSubeTercero}[pos].T
}
