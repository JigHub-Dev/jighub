package migrate

// Con todas las piezas dentro, los `#N` neutralizados de lo importado (issues, pull requests, discusiones y wiki) que apuntan a algo que
// también se trajo vuelven a enlazar: al número de aquí del issue (o del pull request que quedó como issue), o al `@N` del
// que cuelga el pull request unido. GitLab numera aparte sus merge requests, así que allí `#N` solo es un issue.

import (
	"context"
	"encoding/json"
	"log/slog"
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
	texts, err := r.s.Q.ListImportedTextsWithRefs(ctx, store.ListImportedTextsWithRefsParams{ProjectID: r.proj.ID, Source: r.m.Source, PullSource: pulls})
	if err != nil {
		slog.Warn("migrar: no se pudieron volver a enlazar las referencias", "migración", r.m.ID, "error", err)
		return
	}
	shared := r.m.Provider != "gitlab"
	find := func(n int) string {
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
			return "@" + strconv.FormatInt(pi.Tx, 10)
		}
		return ""
	}
	known := r.lookupRefs(ctx, texts, shared, pulls)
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
		if changed == 0 {
			continue
		}
		body = strings.Replace(body, note, pullRefsNoteRestored, 1)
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
func (r *runner) lookupRefs(ctx context.Context, texts []store.ListImportedTextsWithRefsRow, shared bool, pulls string) map[int]string {
	seen := map[int]bool{}
	var ask []int
	for _, t := range texts {
		issueimport.RewriteRefs(t.Body, func(n int) (string, bool) {
			if !seen[n] {
				seen[n] = true
				ask = append(ask, n)
			}
			return "", false
		})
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
			out[int(row.SourceNumber)] = "@" + strconv.FormatInt(row.Tx, 10)
		}
		take(out)
	}
	for _, n := range ask { // no entró
		known[n] = ""
	}
	return known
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
