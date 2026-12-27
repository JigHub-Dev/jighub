package migrate

// Con todas las piezas dentro, los `#N` neutralizados de lo importado (issues, pull requests, discusiones y wiki) que apuntan a algo que
// también se trajo vuelven a enlazar: al número de aquí del issue (o del pull request que quedó como issue), o al `@N` del
// que cuelga el pull request unido. GitLab numera aparte sus merge requests, así que allí `#N` solo es un issue y el merge
// request es `!N`. De GitHub, GitLab, Gitea y Forgejo, también la dirección suelta de un issue o un pull request del mismo repositorio. Dentro de
// este archivo un merge request de GitLab se pregunta con su número en negativo.

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/issueimport"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

const pullRefsNoteRestored = " Los `#N` de lo que también se importó apuntan a lo de aquí; los demás y los `@usuario` son del origen y no enlazan." // idioma: no (se guarda en lo importado)

func (r *runner) relink(ctx context.Context) {
	if !r.loaded || !slices.ContainsFunc(r.m.Pieces, func(p string) bool {
		return p == PieceIssues || p == PiecePulls || p == PieceDiscussions || p == PieceWiki
	}) {
		return
	}
	pulls := r.m.Source + "/pulls"
	link := "" // cómo empiezan las direcciones del repositorio de origen, en minúsculas
	switch r.m.Provider {
	case "github":
		link = "https://" + strings.ToLower(r.m.Source) + "/"
	case "gitlab":
		link = "https://" + strings.ToLower(r.m.Source) + "/-/"
	case "gitea":
		link = "https://" + strings.ToLower(r.m.Source) + "/"
	}
	shared := r.m.Provider != "gitlab"
	texts, err := r.s.Q.ListImportedTextsWithRefs(ctx, store.ListImportedTextsWithRefsParams{ProjectID: r.proj.ID, Source: r.m.Source, PullSource: pulls, Link: link})
	if err == nil && !shared {
		// Un «!12» no lleva nada de lo que busca la consulta: se piden aparte los textos con «!».
		more, merr := r.s.Q.ListImportedTextsWithRefs(ctx, store.ListImportedTextsWithRefsParams{ProjectID: r.proj.ID, Source: r.m.Source, PullSource: pulls, Link: "!"})
		have := map[uuid.UUID]bool{}
		for _, t := range texts {
			have[t.ID] = true
		}
		for _, t := range more {
			if !have[t.ID] {
				texts = append(texts, t)
			}
		}
		err = merr
	}
	if err != nil {
		slog.Warn("migrar: no se pudieron volver a enlazar las referencias", "migración", r.m.ID, "error", err)
		return
	}
	find := func(n int) string {
		if n < 0 {
			if st, err := r.s.Issues.ImportStateOf(ctx, r.cp, pulls, -n); err == nil && st.Known && !st.Moved {
				return "#" + strconv.Itoa(st.Number)
			}
			if pi, err := r.s.Q.GetPullImport(ctx, store.GetPullImportParams{ProjectID: r.proj.ID, Source: r.m.Source, SourceNumber: int32(-n)}); err == nil {
				return pulledAs(pi.Tx, pi.Proposal)
			}
			return ""
		}
		if st, err := r.s.Issues.ImportStateOf(ctx, r.cp, r.m.Source, n); err == nil && st.Known && !st.Moved {
			return "#" + strconv.Itoa(st.Number)
		}
		if !shared {
			return ""
		}
		if st, err := r.s.Issues.ImportStateOf(ctx, r.cp, pulls, n); err == nil && st.Known && !st.Moved {
			return "#" + strconv.Itoa(st.Number)
		}
		if pi, err := r.s.Q.GetPullImport(ctx, store.GetPullImportParams{ProjectID: r.proj.ID, Source: r.m.Source, SourceNumber: int32(n)}); err == nil {
			return pulledAs(pi.Tx, pi.Proposal)
		}
		return ""
	}
	known := r.lookupRefs(ctx, texts, shared, pulls, link)
	to := func(n int) (string, bool) {
		here, asked := known[n]
		if !asked {
			here = find(n)
			known[n] = here
		}
		return here, here != ""
	}
	note := strings.Replace(refsNote, "%s", r.label(), 1)
	var changes []struct {
		ID   uuid.UUID `json:"id"`
		Old  string    `json:"old_body"`
		Body string    `json:"body"`
	}
	for _, t := range texts {
		if ctx.Err() != nil {
			return
		}
		body, changed := issueimport.RewriteRefs(t.Body, to)
		if changed > 0 {
			body = strings.Replace(body, note, pullRefsNoteRestored, 1)
		}
		body, links := rewriteLinks(body, link, to)
		if !shared {
			var merges int
			body, merges = rewriteMergeRefs(body, to)
			links += merges
		}
		if changed+links == 0 {
			continue
		}
		changes = append(changes, struct {
			ID   uuid.UUID `json:"id"`
			Old  string    `json:"old_body"`
			Body string    `json:"body"`
		}{t.ID, t.Body, body})
	}
	// Si alguien cambió un texto mientras tanto, se queda como está.
	for chunk := range slices.Chunk(changes, 500) {
		rows, err := json.Marshal(chunk)
		if err == nil {
			err = r.s.Q.SetImportedTexts(ctx, rows)
		}
		if err != nil {
			slog.Warn("migrar: no se pudieron volver a enlazar las referencias", "migración", r.m.ID, "error", err)
		}
	}
	r.relinkWiki(ctx, to)
}

// lookupRefs pregunta de una vez a qué apunta aquí cada número que nombran los textos. Los que no salgan de aquí (si una
// consulta falla) se preguntan luego uno a uno.
// pulledAs es cómo se nombra aquí un pull request traído: el @N en que se unió o, si sigue abierto, su propuesta.
func pulledAs(tx int64, proposal *int32) string {
	if proposal != nil {
		return "#" + strconv.Itoa(int(*proposal))
	}
	return "@" + strconv.FormatInt(tx, 10)
}

func (r *runner) lookupRefs(ctx context.Context, texts []store.ListImportedTextsWithRefsRow, shared bool, pulls, link string) map[int]string {
	seen := map[int]bool{}
	var ask []int
	for _, t := range texts {
		note := func(n int) (string, bool) {
			if n > 0 && !seen[n] { // los merge requests de GitLab (negativos) se preguntan uno a uno
				seen[n] = true
				ask = append(ask, n)
			}
			return "", false
		}
		issueimport.RewriteRefs(t.Body, note)
		rewriteLinks(t.Body, link, note)
	}
	known := map[int]string{}
	if len(ask) == 0 {
		return known
	}
	// take anota los que salieron y deja en ask los demás.
	take := func(got map[int]string) {
		ask = slices.DeleteFunc(ask, func(n int) bool {
			here, ok := got[n]
			if ok {
				known[n] = here
			}
			return ok
		})
	}
	numbered := func(source string) bool {
		got, err := r.s.Issues.ImportedHere(ctx, r.cp, source, ask)
		if err != nil {
			return false
		}
		out := make(map[int]string, len(got))
		for n, here := range got {
			out[n] = "#" + strconv.Itoa(here)
		}
		take(out)
		return true
	}
	if !numbered(r.m.Source) || shared && !numbered(pulls) {
		return known
	}
	if shared {
		numbers := make([]int32, len(ask))
		for i, n := range ask {
			numbers[i] = int32(n)
		}
		rows, err := r.s.Q.ListPullImportTxs(ctx, store.ListPullImportTxsParams{ProjectID: r.proj.ID, Source: r.m.Source, Numbers: numbers})
		if err != nil {
			return known
		}
		out := make(map[int]string, len(rows))
		for _, row := range rows {
			out[int(row.SourceNumber)] = pulledAs(row.Tx, row.Proposal)
		}
		take(out)
	}
	for _, n := range ask { // no entró
		known[n] = ""
	}
	return known
}

// linkedNumberRE es lo que sigue a la dirección del repositorio en la de un issue o un pull request.
var linkedNumberRE = regexp.MustCompile(`^(pull|pulls|issues|work_items|merge_requests)/([0-9]{1,9})`)

// mergeRefRE es un «!12» de GitLab que no va pegado a otra cosa: ni «grupo/otro!12» ni «a!=1».
var mergeRefRE = regexp.MustCompile(`(^|[\s(,;:])!([0-9]{1,9})\b`)

// rewriteMergeRefs cambia los «!N» de fuera del código por lo que diga to(-N).
func rewriteMergeRefs(body string, to func(int) (string, bool)) (string, int) {
	changed := 0
	out := outsideCode(body, func(prose string) string {
		return mergeRefRE.ReplaceAllStringFunc(prose, func(found string) string {
			g := mergeRefRE.FindStringSubmatch(found)
			n, err := strconv.Atoi(g[2])
			if err != nil {
				return found
			}
			here, ok := to(-n)
			if !ok {
				return found
			}
			changed++
			return g[1] + here
		})
	})
	return out, changed
}

// rewriteLinks cambia por lo que diga to («#3», «@12») las direcciones sueltas, fuera del código, de un issue o un pull request
// del repositorio que empieza por link (en minúsculas). Se quedan como están las que apuntan a una parte (un comentario, sus
// archivos) y las que ya son destino o texto de un enlace: el «ver el original» sigue llevando al origen.
func rewriteLinks(body, link string, to func(int) (string, bool)) (string, int) {
	if link == "" {
		return body, 0
	}
	changed := 0
	swap := func(prose string) string {
		var out strings.Builder
		done := 0
		for from := 0; ; {
			i := strings.Index(strings.ToLower(prose[from:]), link)
			if i < 0 {
				break
			}
			start := from + i
			from = start + len(link)
			g := linkedNumberRE.FindStringSubmatch(prose[from:])
			if g == nil {
				continue
			}
			end := from + len(g[0])
			before, after := prose[:start], prose[end:]
			if strings.HasSuffix(before, "](") || before != "" && strings.ContainsRune("[<\"'=/", rune(before[len(before)-1])) {
				continue
			}
			if after != "" && (strings.ContainsRune("#/?_-", rune(after[0])) || wordByte(after[0]) || after[0] == '.' && len(after) > 1 && wordByte(after[1])) {
				continue
			}
			n, err := strconv.Atoi(g[2])
			if err != nil {
				continue
			}
			if g[1] == "merge_requests" {
				n = -n
			}
			here, ok := to(n)
			if !ok {
				continue
			}
			changed++
			out.WriteString(prose[done:start])
			out.WriteString(here)
			done = end
		}
		out.WriteString(prose[done:])
		return out.String()
	}
	return outsideCode(body, swap), changed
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
		if strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			continue
		}
		parts := strings.Split(line, "`") // los trozos impares son código
		for j := 0; j < len(parts); j += 2 {
			parts[j] = swap(parts[j])
		}
		lines[i] = strings.Join(parts, "`")
	}
	return strings.Join(lines, "\n")
}

func wordByte(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// relinkWiki hace lo mismo con las páginas de la wiki que siguen como vinieron, también las de una migración anterior a la
// que trae los issues.
func (r *runner) relinkWiki(ctx context.Context, to func(int) (string, bool)) {
	if r.s.Wiki == nil || r.user == nil {
		return
	}
	u, err := r.s.Q.GetUser(ctx, *r.user)
	if err == nil {
		_, err = r.s.Wiki.Complete(ctx, r.proj, wiki.Who{User: u, Actor: authz.ActorOf(u)}, r.m.Source, func(_ context.Context, _, body string) (string, error) {
			out, _ := issueimport.RewriteRefs(body, to)
			return out, nil
		})
	}
	if err != nil {
		slog.Warn("migrar: no se pudieron volver a enlazar las referencias de la wiki", "migración", r.m.ID, "error", err)
	}
}
