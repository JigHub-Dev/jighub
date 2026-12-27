package issueimport

// Los `#12` de un texto importado se neutralizan porque el número es del origen y aquí cada issue recibe otro. Con todos los
// issues ya dentro se sabe cuál es cada uno: los que también se trajeron vuelven a enlazar, con el número de aquí. Solo se
// cambia lo que se neutralizó (`\#12`) fuera del código; los de otro repositorio (`dueño/repo#12`) y los de issues o pull
// requests que no entraron se quedan como texto. Con las direcciones completas de issues del propio origen pasa lo mismo:
// la de uno que entró lleva al de aquí (y la de un comentario, a ese comentario). No genera eventos ni avisos.

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// maxRefLookups acota los números de origen que se preguntan.
const maxRefLookups = 20000

// escapedRefRE es un `\#12` que no va pegado a un nombre (`repo\#12`) ni detrás de otra barra.
var escapedRefRE = regexp.MustCompile(`(^|[^\\A-Za-z0-9_./-])\\#([0-9]{1,9})\b`)

// RewriteRefs cambia los `\#N` de fuera del código por lo que diga to («#3», «@12»); changed es cuántos.
func RewriteRefs(body string, to func(int) (string, bool)) (out string, changed int) {
	out = outsideCode(body, func(prose string) string {
		return escapedRefRE.ReplaceAllStringFunc(prose, func(found string) string {
			g := escapedRefRE.FindStringSubmatch(found)
			n, err := strconv.Atoi(g[2])
			if err != nil {
				return found
			}
			here, ok := to(n)
			if !ok {
				return found
			}
			changed++
			return g[1] + here
		})
	})
	return out, changed
}

// outsideCode pasa por swap los trozos de body que no son código.
func outsideCode(body string, swap func(string) string) string {
	lines := strings.Split(body, "\n")
	fence := ""
	for i, line := range lines {
		mark := strings.TrimLeft(line, " \t>")
		if fence != "" {
			if strings.HasPrefix(mark, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(mark, "```") || strings.HasPrefix(mark, "~~~") {
			fence = mark[:3]
			continue
		}
		if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") { // puede ser un bloque de código sangrado
			continue
		}
		// Los trozos impares entre acentos graves son código.
		parts := strings.Split(line, "`")
		for j := 0; j < len(parts); j += 2 {
			parts[j] = swap(parts[j])
		}
		lines[i] = strings.Join(parts, "`")
	}
	return strings.Join(lines, "\n")
}

// ownURLRE reconoce la dirección de un issue del propio origen, con o sin el comentario al que apunta. nil si el origen no
// tiene direcciones.
func ownURLRE(o Origin) *regexp.Regexp {
	if o.IssueURL == nil {
		return nil
	}
	base, ok := strings.CutSuffix(o.IssueURL(0), "0")
	if !ok || base == "" {
		return nil
	}
	address, anchor := regexp.QuoteMeta(base), `#issuecomment-`
	// GitLab llama también «work items» a los issues, admite la dirección sin «/-» y ancla las notas como «#note_N».
	if head, ok := strings.CutSuffix(base, "/-/issues/"); ok && o.Kind == KindGitLab {
		address, anchor = regexp.QuoteMeta(head)+`/(?:-/)?(?:issues|work_items)/`, `#note_`
	}
	return regexp.MustCompile(`(?i)` + address + `([0-9]{1,9})(?:` + anchor + `([0-9]{1,18}))?`)
}

var refDefinitionRE = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*$`)

// written separa de un texto importado lo que escribió alguien en el origen de la procedencia y la nota al pie, cuyas
// direcciones siguen llevando allí.
func written(body string) (head, text, foot string) {
	text = body
	if strings.HasPrefix(text, "*Importado de ") {
		n := strings.IndexByte(text, '\n')
		if n < 0 {
			return text, "", ""
		}
		head, text = text[:n+1], text[n+1:]
	}
	if n := strings.LastIndex(text, "\n\n---\n\n*Importado de "); n >= 0 {
		text, foot = text[:n], text[n:]
	}
	return head, text, foot
}

// issueRef es a dónde apunta una dirección del origen: el número y, si iba a un comentario, su id allí.
type issueRef struct {
	number  int
	comment int64
}

// rewriteURLs cambia las direcciones de issues del origen escritas en body por lo que diga to: short es cómo se nombra aquí
// (`#3`) y path a dónde lleva. Suelta queda como referencia; dentro de un enlace de markdown cambia solo el destino.
func rewriteURLs(body string, re *regexp.Regexp, to func(issueRef) (short, path string, ok bool)) (out string, changed int) {
	if re == nil || !re.MatchString(body) {
		return body, 0
	}
	head, text, foot := written(body)
	text = outsideCode(text, func(prose string) string {
		var b strings.Builder
		done := 0
		for _, m := range re.FindAllStringSubmatchIndex(prose, -1) {
			start, end := m[0], m[1]
			before, after := prose[:start], prose[end:]
			if start < done || continuesURL(after) {
				continue
			}
			var r issueRef
			r.number, _ = strconv.Atoi(prose[m[2]:m[3]])
			if m[4] >= 0 {
				r.comment, _ = strconv.ParseInt(prose[m[4]:m[5]], 10, 64)
			}
			short, path, ok := to(r)
			if !ok {
				continue
			}
			named := short
			if r.comment != 0 {
				named = "[" + short + " (comentario)](" + path + ")"
			}
			var put string
			switch {
			case strings.HasSuffix(before, "](") || strings.HasSuffix(before, `href="`) || refDefinitionRE.MatchString(before):
				put = path
			case strings.HasSuffix(before, "<") && strings.HasPrefix(after, ">"):
				start, end, put = start-1, end+1, named
			case strings.HasSuffix(before, "[") && strings.HasPrefix(after, "]("):
				put = short
			case before == "" || strings.IndexByte(" \t([*_~:>", before[len(before)-1]) >= 0:
				put = named
			default: // parte de otra dirección u otra cosa
				continue
			}
			b.WriteString(prose[done:start])
			b.WriteString(put)
			done = end
			changed++
		}
		b.WriteString(prose[done:])
		return b.String()
	})
	return head + text + foot, changed
}

// continuesURL dice si la dirección sigue (`/files`, `?q`, `#event-1`): entonces no es la del issue.
func continuesURL(after string) bool {
	if after == "" {
		return false
	}
	c := after[0]
	if c == '.' || c == '?' { // el punto o la pregunta de una frase
		return len(after) > 1 && isAlnumByte(after[1])
	}
	return isAlnumByte(c) || strings.IndexByte("/#&=%-", c) >= 0
}

func isAlnumByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// refsChunk es de cuántos issues se leen y guardan los textos a la vez.
const refsChunk = 200

// restoreRefs vuelve a enlazar los issues que se mencionan entre sí en lo que entró en esta importación.
func (m *Manager) restoreRefs(ctx context.Context, x *run, p conv.Project, o Origin) {
	if m.Pictures == nil || len(x.withRefs) == 0 {
		return
	}
	known := map[int]int{} // número del origen -> el de aquí; 0, no está
	link := func(here int) (string, bool) { return "#" + strconv.Itoa(here), here > 0 }
	to := func(n int) (string, bool) { return link(known[n]) }
	numbers := slices.Clone(x.withRefs)
	slices.Sort(numbers)
	numbers = slices.Compact(numbers)
	note, restored := refsNote(o), refsNoteRestored(o)
	own := ownURLRE(o)
	comments := map[int64]issues.ImportedComment{} // id en el origen -> el de aquí
	for chunk := range slices.Chunk(numbers, refsChunk) {
		if ctx.Err() != nil {
			return
		}
		got := m.textsOf(ctx, p, chunk)
		var texts []ImportedText
		for _, number := range chunk {
			list, ok := got[number]
			if !ok {
				var err error
				if list, err = m.Pictures.ImportedTexts(ctx, p, number); err != nil {
					continue
				}
			}
			texts = append(texts, list...)
		}
		// Primero se juntan los números que nombran y se preguntan de una vez.
		var ask []int
		var askComments []int64
		want := func(n int) {
			if _, asked := known[n]; !asked && len(known) < maxRefLookups {
				known[n] = 0
				ask = append(ask, n)
			}
		}
		for _, t := range texts {
			RewriteRefs(t.Body, func(n int) (string, bool) {
				want(n)
				return "", false
			})
			rewriteURLs(t.Body, own, func(r issueRef) (string, string, bool) {
				want(r.number)
				if _, asked := comments[r.comment]; !asked && r.comment != 0 && len(comments) < maxRefLookups {
					comments[r.comment] = issues.ImportedComment{}
					askComments = append(askComments, r.comment)
				}
				return "", "", false
			})
		}
		if here, err := m.svc.ImportedHere(ctx, p, o.Source, ask); err == nil {
			for n, h := range here {
				known[n] = h
			}
		}
		if here, err := m.svc.ImportedComments(ctx, p, o.Source, askComments); err == nil {
			for id, c := range here {
				comments[id] = c
			}
		}
		toURL := func(r issueRef) (string, string, bool) {
			here := known[r.number]
			path := p.Base() + "/issues/" + strconv.Itoa(here)
			if r.comment != 0 {
				c := comments[r.comment]
				if c.SourceNumber != r.number { // no entró: se queda la dirección de allí
					return "", "", false
				}
				path += "#c-" + c.ID.String()
			}
			return "#" + strconv.Itoa(here), path, here > 0
		}
		var changes []TextChange
		for _, t := range texts {
			body, changed := RewriteRefs(t.Body, to)
			if changed > 0 {
				body = strings.Replace(body, note, restored, 1)
			}
			body, urls := rewriteURLs(body, own, toURL)
			if changed+urls == 0 || len(body) > conv.MaxBody {
				continue
			}
			changes = append(changes, TextChange{ID: t.ID, Old: t.Body, Body: body})
		}
		// Si alguien cambió un texto mientras tanto, se queda como está.
		if b, ok := m.Pictures.(BulkTexts); ok && len(changes) > 0 && b.SetImportedTexts(ctx, changes) == nil {
			continue
		}
		for _, c := range changes {
			_ = m.Pictures.SetImportedText(ctx, c.ID, c.Old, c.Body)
		}
	}
}

// refsNoteRestored sustituye al pie de refsNote cuando algún número volvió a enlazar.
func refsNoteRestored(o Origin) string {
	return " Los `#N` de issues que también se importaron apuntan aquí a su número nuevo; los demás y los `@usuario` son de " + o.Name + " y no enlazan."
}
