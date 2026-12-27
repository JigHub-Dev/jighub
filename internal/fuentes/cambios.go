package fuentes

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/blame"
	"jighub/internal/histlineas"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/review"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/ui"
)

const (
	maxWriters = 12 // cambios que escribieron las líneas
	maxWalked  = 8  // anteriores que tocaron el tramo
	walkWall   = 2 * time.Second
	skipWall   = 2 * time.Second
)

// hit es un cambio que hay que enseñar y por qué.
type hit struct {
	tx       uint64
	relation Relacion
	from, to int
}

// changes da los cambios que escribieron las líneas, los anteriores que tocaron el tramo y los últimos del archivo, con sus
// notas.
func (s *Service) changes() Proveedor {
	return Proveedor{Nombre: "changes", Buscar: s.findChanges}
}

func (s *Service) findChanges(ctx context.Context, c Consulta, _ []Fuente) ([]Fuente, error) {
	o := c.Objetivo
	ctx = jigd.WithTrunk(rls.WithOrg(ctx, c.Project.OrgID), o.Trunk)
	recent, err := s.recent(ctx, c) // primero: es lo más barato
	if err != nil {
		return nil, err
	}
	hits, partial, err := s.writers(ctx, c)
	if err != nil {
		return nil, err
	}
	seen := map[uint64]bool{}
	for _, h := range hits {
		seen[h.tx] = true
	}
	add := func(tx uint64) {
		if !seen[tx] {
			seen[tx] = true
			hits = append(hits, hit{tx: tx, relation: TocoArchivo})
		}
	}
	for _, tx := range recent {
		add(tx)
	}
	passed := map[uint64]bool{} // los que pasaron por las líneas preguntadas
	if o.From > 0 {
		for _, h := range hits {
			passed[h.tx] = h.relation == EscribioLineas
		}
		walked, cut := s.walk(ctx, c)
		for _, tx := range walked {
			passed[tx] = true
		}
		partial = partial || cut
		n := 0
		for _, tx := range walked {
			if seen[tx] {
				continue
			}
			if n == maxWalked {
				partial = true
				break
			}
			n++
			add(tx)
		}
	}

	// En principal, un cambio unido desde una propuesta es de quien la propuso.
	signed := map[uint64]autoria.Firma{}
	if s.Q != nil && o.Trunk == "" {
		txs := make([]uint64, len(hits))
		for i, h := range hits {
			txs[i] = h.tx
		}
		if got, err := autoria.Firmas(ctx, s.Q, c.Project.ID, txs); err == nil {
			signed = got
		}
	}
	var out []Fuente
	for _, h := range hits {
		show, err := s.JD.Show(ctx, c.Project.JigdProject, h.tx)
		if jigd.IsNotFound(err) {
			continue
		}
		if err != nil {
			return out, err
		}
		if f, ok := signed[h.tx]; ok {
			show.Agent = f.Autor
		}
		if s.Q != nil { // sin el título de la propuesta se queda el motivo como está
			_ = autoria.Titular(ctx, s.Q, []autoria.Motivo{{ProjectV: c.Project.ID, Texto: &show.Motive}})
		}
		got, err := s.sourcesOf(ctx, c, h, show)
		for i := range got {
			got[i].Tramo = passed[h.tx]
		}
		out = append(out, got...)
		if err != nil {
			return out, err
		}
	}
	if partial {
		return out, ErrParcial
	}
	return out, nil
}

// recent son los últimos cambios que tocaron el archivo: del índice en principal y de jig en otro tronco.
func (s *Service) recent(ctx context.Context, c Consulta) ([]uint64, error) {
	o := c.Objetivo
	var out []uint64
	if o.Trunk != "" || s.DB == nil {
		page, err := s.JD.LogQuery(ctx, c.Project.JigdProject, jigd.LogQuery{Path: o.Path, To: o.Tx, Limit: autoria.MaxRecentChanges})
		if err != nil {
			return nil, err
		}
		for _, r := range page.Records {
			out = append(out, r.Tx)
		}
		return out, nil
	}
	for _, path := range c.Paths() {
		list, err := autoria.RecentChanges(ctx, s.DB, c.Project.ID, path, int64(o.Tx))
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			out = append(out, uint64(r.Tx))
		}
		if len(out) >= autoria.MaxRecentChanges {
			return out[:autoria.MaxRecentChanges], nil
		}
	}
	return out, nil
}

// writers son los cambios que escribieron las líneas pedidas (o el archivo entero), según la autoría de jig. El booleano dice
// que quedó algo sin mirar.
func (s *Service) writers(ctx context.Context, c Consulta) ([]hit, bool, error) {
	o := c.Objetivo
	br, _, err := s.JD.BlameVersion(ctx, c.Project.JigdProject, o.Path, o.Tx)
	var refused *jigd.Error
	if errors.As(err, &refused) { // sin autoría (binario, muy grande, lo que sea) el resto de fuentes sigue valiendo
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	lines := make([]uint64, br.Lines)
	for _, r := range br.Ranges {
		if r.Tx == nil {
			continue
		}
		for l := max(r.From, 1); l <= r.To && l <= br.Lines; l++ {
			lines[l-1] = *r.Tx
		}
	}
	// Como en la página del archivo, los cambios de solo formato de la lista no cuentan como quien escribió.
	ignored, err := blame.ReadIgnored(ctx, s.JD, c.Project.JigdProject, 0)
	cut := br.Truncated || err != nil // sin la lista, la autoría sale como la da jig
	listed := len(blame.Touches(lines, ignored)) > 0
	if o.From > 0 || listed { // las líneas se cuentan como en la vista
		data, _, err := s.JD.ReadFile(ctx, c.Project.JigdProject, o.Tx, o.Path, histlineas.MaxFile+1)
		switch {
		case err == nil:
			lines = blame.Realign(lines, data)
			if listed {
				skipped, ok := s.skipFormat(ctx, c, blame.SkipInput{Path: o.Path, Renamed: br.RenamedFrom, Data: data, LineTx: lines, Ignored: ignored, View: true})
				lines, cut = skipped, cut || !ok
			}
		case o.From > 0:
			return nil, false, err
		default:
			cut = true
		}
	}
	if s.Seguir != nil && len(lines) == br.Lines {
		lines = s.Seguir(ctx, c.Project, br, lines)
	}
	hits := lineWriters(lines, o.From, o.To)
	if len(hits) > maxWriters {
		return hits[:maxWriters], true, nil
	}
	return hits, cut, nil
}

// skipFormat pasa las líneas de los cambios de la lista a quien escribió antes lo que dicen. false: no se pudo y quedan como
// estaban.
func (s *Service) skipFormat(ctx context.Context, c Consulta, in blame.SkipInput) ([]uint64, bool) {
	release, free := blame.SkipGate.Acquire(ctx)
	if !free {
		return in.LineTx, false
	}
	defer release()
	limited, cancel := context.WithTimeout(ctx, skipWall)
	defer cancel()
	held, done, err := tope.Heavy.Reserve(limited, blame.SkipMemory)
	if err != nil {
		return in.LineTx, false
	}
	defer done()
	res, err := blame.Skip(held, s.JD, c.Project.JigdProject, in)
	if err != nil || len(res.LineTx) != len(in.LineTx) {
		return in.LineTx, false
	}
	return res.LineTx, true
}

// lineWriters agrupa por cambio la autoría de From..To (0, 0: todo, sin tramo), lo más nuevo primero. De cada cambio se da su
// tramo seguido más largo.
func lineWriters(lines []uint64, from, to int) []hit {
	whole := from == 0
	if whole {
		from, to = 1, len(lines)
	}
	to = min(to, len(lines))
	best := map[uint64]hit{}
	for start := from; start <= to; {
		tx, end := lines[start-1], start
		for end < to && lines[end] == tx {
			end++
		}
		if old, ok := best[tx]; tx != 0 && (!ok || end-start > old.to-old.from) {
			best[tx] = hit{tx: tx, relation: EscribioLineas, from: start, to: end}
		}
		start = end + 1
	}
	out := make([]hit, 0, len(best))
	for _, h := range best {
		if whole {
			h.from, h.to = 0, 0
		}
		out = append(out, h)
	}
	slices.SortFunc(out, func(a, b hit) int { return cmp.Compare(b.tx, a.tx) })
	return out
}

// walk son los @N por los que pasó el tramo, hasta donde dé el plazo. Sin sitio o a medias, lo dice.
func (s *Service) walk(ctx context.Context, c Consulta) ([]uint64, bool) {
	o := c.Objetivo
	if o.To-o.From+1 > histlineas.MaxLines {
		return nil, true
	}
	release, free := histlineas.Gate.Acquire(ctx)
	if !free {
		return nil, true
	}
	defer release()
	limited, cancel := context.WithTimeout(ctx, walkWall)
	defer cancel()
	res, err := histlineas.Walk(limited, histlineas.SavedWalk(limited, s.Q, s.JD, c.Project), c.Project.JigdProject, histlineas.Point{Tx: o.Tx, Path: o.Path, From: o.From, To: o.To})
	out := make([]uint64, len(res.Steps))
	for i, st := range res.Steps {
		out[i] = st.Record.Tx
	}
	return out, err != nil || res.Stop == histlineas.StopMore || res.Stop == histlineas.StopUnreadable || res.Stop == histlineas.StopWide
}

// jigNote es una nota puesta con `jig note`, leída con la misma tolerancia que la página de un cambio.
type jigNote struct {
	id, by, text string
	resolved     bool
}

func jigNotes(raw []json.RawMessage) []jigNote {
	var out []jigNote
	for _, r := range raw {
		var m map[string]any
		if json.Unmarshal(r, &m) != nil {
			continue
		}
		str := func(keys ...string) string {
			for _, k := range keys {
				if v, ok := m[k].(string); ok && v != "" {
					return v
				}
			}
			return ""
		}
		out = append(out, jigNote{id: str("id", "note_id"), by: str("agent", "by", "author"), text: str("text", "note", "body"),
			resolved: m["closed_by"] != nil})
	}
	return out
}

// sourcesOf son las fuentes de un cambio, sin las notas de jig que son copia de una revisión: la página tampoco las enseña.
func (s *Service) sourcesOf(ctx context.Context, c Consulta, h hit, show jigd.Show) ([]Fuente, error) {
	notes := jigNotes(show.PostNotes)
	var copies []review.Item
	// Las revisiones cuelgan de los @N de principal.
	if len(notes) > 0 && s.Q != nil && c.Objetivo.Trunk == "" {
		ids, linked := []string{}, []uuid.UUID{}
		for _, n := range notes {
			ids = append(ids, n.id)
			if id, ok := review.LinkedReview(n.text); ok {
				linked = append(linked, id)
			}
		}
		rows, err := s.Q.ReviewCopies(ctx, store.ReviewCopiesParams{ProjectID: c.Project.ID, Tx: int64(h.tx), Notes: ids, Ids: linked})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			it := review.Item{ID: r.ID, Reviewer: r.ReviewerName, Open: r.State == "concern" && !r.ResolvedAt.Valid}
			if r.JigNoteID != nil {
				it.JigNoteID = *r.JigNoteID
			}
			copies = append(copies, it)
		}
	}
	notes = slices.DeleteFunc(notes, func(n jigNote) bool { return review.NoteIsCopy(n.id, n.by, n.text, n.resolved, copies) })
	return changeSources(h, show, notes, changeURL(c.Org, c.Slug, c.Objetivo.Trunk, h.tx)), nil
}

// changeSources es el cambio y, si las tiene, sus notas (las de `land` y las de `jig note`). Sin correos para nadie.
func changeSources(h hit, show jigd.Show, posted []jigNote, link string) []Fuente {
	title := mensaje.Titulo(show.Motive)
	if title == "" {
		title = mensaje.Titulo(show.Task)
	}
	author := show.Agent
	if git, _ := show.GitAuthor(); git != "" { // subido desde git: quien lo escribió, no quien lo subió
		author = mensaje.SinCorreos(git)
	} else if show.Human != nil {
		switch human := mensaje.SinCorreos(*show.Human); {
		case author == "":
			author = human
		case human != "" && human != author:
			author += " (" + human + ")"
		}
	}
	f := Fuente{Clase: Cambio, Relacion: h.relation, Ref: "@" + strconv.FormatUint(h.tx, 10), Titulo: title,
		Texto: mensaje.SinCorreos(mensaje.Cuerpo(show.Motive)), Autor: author, From: h.from, To: h.to, URL: link}
	if show.TimeUnixMs > 0 {
		f.Fecha = show.Time().UTC()
	}
	if show.Kind.Type == "revert" && show.Kind.Of != nil {
		f.Deshace = "@" + strconv.FormatUint(*show.Kind.Of, 10)
	}
	var notes []string
	if n := show.AgentSays.Notes; n != nil && strings.TrimSpace(n.Text) != "" {
		notes = append(notes, strings.TrimSpace(n.Text))
	}
	for _, n := range posted {
		if strings.TrimSpace(n.text) == "" {
			continue
		}
		if n.by != "" {
			n.text = n.by + ": " + strings.TrimSpace(n.text)
		}
		notes = append(notes, strings.TrimSpace(n.text))
	}
	if len(notes) == 0 {
		return []Fuente{f}
	}
	note := f // una sola por cambio: Reunir no repite clase y referencia
	note.Clase, note.Texto = Nota, mensaje.SinCorreos(strings.Join(notes, "\n\n"))
	return []Fuente{f, note}
}

// changeURL es la página del cambio; en otro tronco, la comparación con el anterior, como en la web.
func changeURL(org, slug, trunk string, tx uint64) string {
	base := "/" + url.PathEscape(org) + "/" + url.PathEscape(slug)
	if trunk == "" {
		return base + "/cambio/" + strconv.FormatUint(tx, 10)
	}
	return ui.TrunkChangeHref(base, trunk, tx)
}
