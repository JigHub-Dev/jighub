package migrate

// Con todas las piezas dentro, los `#N` neutralizados de lo importado (issues, pull requests, discusiones y wiki) que apuntan a algo que
// también se trajo vuelven a enlazar: al número de aquí del issue (o del pull request que quedó como issue), o al `@N` del
// que cuelga el pull request unido. GitLab numera aparte sus merge requests, así que allí `#N` solo es un issue.

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/issueimport"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

const pullRefsNoteRestored = " Los `#N` de lo que también se importó apuntan a lo de aquí; los demás y los `@usuario` son del origen y no enlazan."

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
	known := map[int]string{}
	to := func(n int) (string, bool) {
		here, asked := known[n]
		if !asked {
			here = find(n)
			known[n] = here
		}
		return here, here != ""
	}
	note := strings.Replace(refsNote, "%s", r.label(), 1)
	for _, t := range texts {
		if ctx.Err() != nil {
			return
		}
		body, changed := issueimport.RewriteRefs(t.Body, to)
		if changed == 0 {
			continue
		}
		body = strings.Replace(body, note, pullRefsNoteRestored, 1)
		// Si alguien lo cambió mientras tanto, se queda como está.
		_, _ = r.s.Q.SetImportedText(ctx, store.SetImportedTextParams{ID: t.ID, OldBody: t.Body, Body: body})
	}
	r.relinkWiki(ctx, to)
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
