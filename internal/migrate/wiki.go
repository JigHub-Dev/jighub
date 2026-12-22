package migrate

// La wiki del repositorio es otro repositorio de git (`<repo>.wiki.git`): lo trae onboarding.FetchWiki y las páginas las
// guarda internal/wiki con sus permisos. Que no haya wiki no es un error, y lo que no tiene arreglo reintentando se anota y no
// detiene la migración.

import (
	"context"
	"errors"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/md"
	"jighub/internal/motivo"
	"jighub/internal/onboarding"
	"jighub/internal/secciones"
	"jighub/internal/wiki"
)

// WikiSource trae los archivos de la wiki de un repositorio (onboarding.Service).
type WikiSource interface {
	FetchWiki(ctx context.Context, rawURL, token string) (*onboarding.Wiki, error)
}

func wikiURL(cloneURL string) string { return strings.TrimSuffix(cloneURL, ".git") + ".wiki.git" }

const (
	wikiLeftNames = 20 // cuántos nombres caben en el resumen de lo que quedó fuera
	wikiNameRunes = 60
)

// wikiName deja un nombre de la wiki de origen listo para enseñar: viene de fuera, así que sin caracteres de control ni de
// los que cambian la dirección del texto, y con el largo acotado.
func wikiName(name string) string {
	name = strings.Map(func(c rune) rune {
		if !unicode.IsPrint(c) {
			return '?'
		}
		return c
	}, strings.ToValidUTF8(name, "?"))
	if r := []rune(name); len(r) > wikiNameRunes {
		name = string(r[:wikiNameRunes]) + "…"
	}
	return name
}

// wikiPageOf convierte un archivo Markdown en una página: el título sale del nombre del archivo («Primeros-pasos.md»), salvo
// que traiga una cabecera con `title:`, como las de GitLab.
func wikiPageOf(name string, body []byte) (title, text string) {
	title = strings.ToValidUTF8(strings.TrimSuffix(name, path.Ext(name)), "?")
	title = strings.NewReplacer("/", " - ", "-", " ", "_", " ").Replace(title)
	text = strings.ReplaceAll(strings.ToValidUTF8(string(body), "\uFFFD"), "\r\n", "\n")
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		if head, tail, ok := strings.Cut(rest, "\n---\n"); ok {
			for _, line := range strings.Split(head, "\n") {
				if v, ok := strings.CutPrefix(line, "title:"); ok {
					if v = strings.Trim(strings.TrimSpace(v), `"'`); v != "" {
						title, text = v, tail
					}
				}
			}
		}
	}
	title = strings.Join(strings.Fields(title), " ")
	if utf8.RuneCountInString(title) > wiki.MaxTitle {
		title = strings.TrimSpace(string([]rune(title)[:wiki.MaxTitle]))
	}
	return title, text
}

func (r *runner) wikiPiece(ctx context.Context, pr *progress) error {
	if r.s.Wiki == nil || r.s.WikiSource == nil || r.user == nil {
		pr.detail = "No se trajo la wiki: esta instalación no tiene cómo"
		return nil
	}
	if h, ok := r.prov.(interface {
		HasWiki(context.Context) (bool, error)
	}); ok {
		has, err := h.HasWiki(ctx)
		if err != nil {
			return err
		}
		if !has {
			pr.detail = "El repositorio no tiene wiki"
			return nil
		}
	}
	src, err := r.s.WikiSource.FetchWiki(ctx, wikiURL(r.prov.CloneURL()), r.token)
	var bad *onboarding.Failure
	var refused *accounts.Error
	switch {
	case errors.Is(err, onboarding.ErrNoWiki):
		pr.detail = "El repositorio no tiene wiki"
		return nil
	case errors.As(err, &bad) && bad.Permanent:
		return r.wikiLeft(ctx, pr, oneLine(motivo.Limpio(bad.Msg)))
	case errors.As(err, &bad):
		return &failure{code: "wiki", msg: "La wiki no se pudo traer: " + oneLine(motivo.Limpio(bad.Msg))}
	case errors.As(err, &refused):
		return r.wikiLeft(ctx, pr, oneLine(refused.Msg))
	case err != nil:
		return err
	}
	defer src.Close()
	content := &wikiContent{r: r, pr: pr, src: src, bases: wikiBases(r.prov.CloneURL()), files: map[string]int{},
		links: map[string]wikiTarget{}, done: map[int]string{}, why: map[int]string{}}
	var pages []wiki.Draft
	var paths []string // la ruta de cada página, en el mismo orden
	seen := map[string]bool{}
	note := "Importada de la wiki de " + r.label()
	for i, f := range src.Files {
		leave := func(why string) {
			pr.failed++
			r.addNote(ctx, PieceWiki, wikiName(f.Path), why, "", "")
		}
		switch {
		case !onboarding.IsMarkdown(f.Path):
			content.files[f.Path] = i
		case strings.HasPrefix(path.Base(f.Path), "_"):
			leave("La barra lateral y el pie de la wiki de origen no tienen equivalente.")
		case f.Body == nil:
			leave("La página es demasiado grande.")
		default:
			title, text := wikiPageOf(f.Path, f.Body)
			slug := md.WikiSlug(title)
			if slug != "" && seen[slug] {
				leave("Otra página de la wiki de origen ya usa esa dirección.")
				continue
			}
			seen[slug] = true
			pages = append(pages, wiki.Draft{Title: title, Body: text, Note: note})
			paths = append(paths, f.Path)
		}
	}
	content.index(pages, paths)
	pr.total = len(pages)
	if len(pages) == 0 {
		pr.detail = content.detail(ctx)
		return nil
	}
	u, err := r.s.Q.GetUser(ctx, *r.user)
	if err != nil {
		return err
	}
	content.who = wiki.Who{User: u, Actor: authz.ActorOf(u)}
	if err := r.openSection(ctx, pr, secciones.Wiki); err != nil {
		return err
	}
	res, err := r.s.Wiki.Import(ctx, r.proj, content.who, pages, content.adapt)
	pr.created, pr.existing = res.Created, res.Existing
	for _, s := range res.Skipped {
		pr.failed++
		r.addNote(ctx, PieceWiki, wikiName(s.Title), "Quedó fuera: "+oneLine(s.Why), "", "")
	}
	pr.detail = content.detail(ctx)
	var we *wiki.Error
	switch {
	case errors.As(err, &we):
		return r.wikiLeft(ctx, pr, we.Msg)
	case errors.As(err, &refused):
		return r.wikiLeft(ctx, pr, oneLine(refused.Msg))
	}
	return err
}

// wikiLeft anota por qué no entró (toda o en parte) y deja la pieza hecha.
func (r *runner) wikiLeft(ctx context.Context, pr *progress, why string) error {
	msg := "La wiki no entró entera: " + why
	r.addNote(ctx, PieceWiki, "", msg, "", "")
	if pr.detail != "" {
		msg = strings.TrimSuffix(msg, ".") + ". " + pr.detail
	}
	pr.detail = msg
	return nil
}
