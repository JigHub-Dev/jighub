package issueimport

// Los `#12` de un texto importado se neutralizan porque el número es del origen y aquí cada issue recibe otro. Con todos los
// issues ya dentro se sabe cuál es cada uno: los que también se trajeron vuelven a enlazar, con el número de aquí. Solo se
// cambia lo que se neutralizó (`\#12`) fuera del código; los de otro repositorio (`dueño/repo#12`) y los de issues o pull
// requests que no entraron se quedan como texto. No genera eventos ni avisos.

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/conv"
)

// maxRefLookups acota los números de origen que se preguntan.
const maxRefLookups = 20000

// escapedRefRE es un `\#12` que no va pegado a un nombre (`repo\#12`) ni detrás de otra barra.
var escapedRefRE = regexp.MustCompile(`(^|[^\\A-Za-z0-9_./-])\\#([0-9]{1,9})\b`)

// RewriteRefs cambia los `\#N` de fuera del código por lo que diga to («#3», «@12»); changed es cuántos.
func RewriteRefs(body string, to func(int) (string, bool)) (out string, changed int) {
	swap := func(prose string) string {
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
	}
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
	return strings.Join(lines, "\n"), changed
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
		for _, t := range texts {
			RewriteRefs(t.Body, func(n int) (string, bool) {
				if _, asked := known[n]; !asked && len(known) < maxRefLookups {
					known[n] = 0
					ask = append(ask, n)
				}
				return "", false
			})
		}
		if here, err := m.svc.ImportedHere(ctx, p, o.Source, ask); err == nil {
			for n, h := range here {
				known[n] = h
			}
		}
		var changes []TextChange
		for _, t := range texts {
			body, changed := RewriteRefs(t.Body, to)
			if changed == 0 {
				continue
			}
			changes = append(changes, TextChange{ID: t.ID, Old: t.Body, Body: strings.Replace(body, note, restored, 1)})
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
