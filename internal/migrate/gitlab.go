package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/issueimport"
	"jighub/internal/releases"
)

// El origen GitLab: la API REST v4 de gitlab.com o de una instalación propia (dirección https), con el mismo cliente que usa la importación
// de issues (internal/issueimport): paginación por X-Next-Page, límite de peticiones por RateLimit-* y Retry-After, y el token en la cabecera
// PRIVATE-TOKEN, nunca en la dirección. Sin token vale el límite anónimo del servidor; para un proyecto privado hace falta un token con
// permiso read_api. El proyecto es `grupo/subgrupo/proyecto`: su ruta con «/» viaja codificada (%2F) en la API.
//
// Lo que GitLab llama merge request entra por la misma pieza que los pull requests de GitHub, con su número propio (`!12`). Cuesta una
// petición por página de cada lista y una por cada merge request (sus notas).

func init() {
	Register("gitlab", func(repo, token, base string) (Provider, error) {
		p, err := issueimport.ParseGitLab("", repo)
		if err != nil {
			return nil, &PermanentError{Code: CodeInvalid, Msg: err.Error()}
		}
		gl := issueimport.NewGitLab(token, p)
		if base != "" {
			gl.Base = base
		}
		return &GitLab{gl: gl}, nil
	})
	RegisterServer("gitlab", func(server, repo string) (string, error) {
		p, err := issueimport.ParseGitLab(server, repo)
		if err != nil {
			return "", err
		}
		return (&GitLab{gl: issueimport.NewGitLab("", p)}).RepoRef(), nil
	})
}

// BlockPrivate deja al origen hablar solo con direcciones públicas (Service.openProvider).
func (g *GitLab) BlockPrivate() { g.gl.BlockPrivate() }

// GitLab es el Provider de GitLab.
type GitLab struct {
	gl *issueimport.GitLab

	mu   sync.Mutex
	info *glInfo
	// heads es el último commit de cada merge request listado: dice qué comentarios de línea son del diff que hoy se puede leer.
	heads map[int]string
}

// Oversized es cuántos elementos saltó el cliente por tamaño.
func (g *GitLab) Oversized() int { return g.gl.Oversized() }

// NewGitLab arma el Provider con un cliente ya hecho (las pruebas cambian su base y su reloj).
func NewGitLab(gl *issueimport.GitLab) *GitLab { return &GitLab{gl: gl} }

var (
	_ Provider      = (*GitLab)(nil)
	_ IssueImporter = (*GitLab)(nil)
	_ RepoRefer     = (*GitLab)(nil)
	_ CustomServer  = (*GitLab)(nil)
	_ FileFetcher   = (*GitLab)(nil)
	_ TagLister     = (*GitLab)(nil)
	_ HistoryReader = (*GitLab)(nil)
)

// AllowPrivateRedirects es issueimport.Core.AllowPrivateRedirects (Service.openProvider).
func (g *GitLab) AllowPrivateRedirects() { g.gl.AllowPrivateRedirects() }

// FetchFile implementa FileFetcher.
func (g *GitLab) FetchFile(ctx context.Context, f ReleaseFile, save func(io.Reader) error) error {
	return wrap(g.gl.Attachment(ctx, f.ID, save))
}

func (g *GitLab) Name() string   { return "gitlab" }
func (g *GitLab) Source() string { return g.gl.Origin().Source }
func (g *GitLab) Requests() int  { return g.gl.Requests() }

// CloneURL es la dirección https desde la que git trae el código.
func (g *GitLab) CloneURL() string {
	p := g.gl.Project()
	return p.Server + "/" + p.Path + ".git"
}

// RepoRef es lo que hace falta para volver a abrir este origen: la ruta sola si el servidor es gitlab.com, y la dirección completa del
// proyecto si es una instalación propia.
func (g *GitLab) RepoRef() string {
	p := g.gl.Project()
	if p.Server == issueimport.DefaultGitLabServer {
		return p.Path
	}
	return p.Ref()
}

// ServerURL es la dirección del servidor si no es gitlab.com.
func (g *GitLab) ServerURL() string {
	if s := g.gl.Project().Server; s != issueimport.DefaultGitLabServer {
		return s
	}
	return ""
}

type glInfo struct {
	ID            int64  `json:"id"`
	Path          string `json:"path_with_namespace"`
	WebURL        string `json:"web_url"`
	Visibility    string `json:"visibility"`
	DefaultBranch string `json:"default_branch"`
	IssuesEnabled *bool  `json:"issues_enabled"`
	MREnabled     *bool  `json:"merge_requests_enabled"`
	WikiEnabled   *bool  `json:"wiki_enabled"`
	WikiAccess    string `json:"wiki_access_level"` // disabled | private | enabled

	Description string   `json:"description"`
	Topics      []string `json:"topics"`
}

// projectInfo lee el proyecto una sola vez por migración.
func (g *GitLab) projectInfo(ctx context.Context) (glInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.info != nil {
		return *g.info, nil
	}
	var in glInfo
	if err := g.gl.GetJSON(ctx, "", nil, &in); err != nil {
		return glInfo{}, wrap(err)
	}
	g.info = &in
	return in, nil
}

func (g *GitLab) Describe(ctx context.Context) (Repo, error) {
	in, err := g.projectInfo(ctx)
	if err != nil {
		return Repo{}, err
	}
	name := in.Path
	if name == "" {
		name = g.gl.Project().Path
	}
	return Repo{FullName: name, URL: in.WebURL, Private: in.Visibility != "public"}, nil
}

type glUser struct {
	Username string `json:"username"`
}

func glLogin(u *glUser) string {
	if u == nil {
		return ""
	}
	return u.Username
}

// glLabel es una etiqueta: con `with_labels_details` llega como objeto, y sin él, como texto.
type glLabel struct{ Name, Color, Description string }

func (l *glLabel) UnmarshalJSON(b []byte) error {
	var name string
	if json.Unmarshal(b, &name) == nil {
		*l = glLabel{Name: name}
		return nil
	}
	var o struct {
		Name        string `json:"name"`
		Color       string `json:"color"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	*l = glLabel{Name: o.Name, Color: o.Color, Description: o.Description}
	return nil
}

func (l glLabel) label() Label {
	return Label{Name: l.Name, Color: issueimport.GitLabColor(l.Color), Description: l.Description}
}

// glEach decodifica cada elemento de una lista paginada como T y lo entrega.
func glEach[T any](ctx context.Context, g *GitLab, rest string, q url.Values, fn func(T) error) error {
	return wrap(g.gl.Items(ctx, rest, q, func(raw json.RawMessage) error {
		var it T
		if err := json.Unmarshal(raw, &it); err != nil {
			return issueimport.Unreadable("GitLab", err)
		}
		return fn(it)
	}))
}

func (g *GitLab) Labels(ctx context.Context, fn func(Label) error) error {
	return glEach(ctx, g, "/labels", url.Values{}, func(x glLabel) error { return fn(x.label()) })
}

func (g *GitLab) Milestones(ctx context.Context, fn func(Milestone) error) error {
	type m struct {
		Title       string  `json:"title"`
		Description string  `json:"description"`
		State       string  `json:"state"` // active | closed
		DueDate     *string `json:"due_date"`
		// GitLab no dice cuándo se cerró un hito: se toma su último cambio.
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	// Con los del grupo, que la lista del proyecto no da por omisión y sus issues y merge requests usan.
	return glEach(ctx, g, "/milestones", url.Values{"include_ancestors": {"true"}}, func(x m) error {
		out := Milestone{Title: x.Title, Description: g.gl.Project().Links(x.Description), Closed: x.State == "closed", CreatedAt: x.CreatedAt}
		if out.Closed && !x.UpdatedAt.IsZero() {
			out.ClosedAt = &x.UpdatedAt
		}
		if x.DueDate != nil {
			if d, err := time.Parse("2006-01-02", *x.DueDate); err == nil {
				out.Due = &d
			}
		}
		return fn(out)
	})
}

// tagCommit lee el commit al que apunta un tag. GitLab da el del objeto al que apunta el tag, ya sin la capa de un tag anotado.
func (g *GitLab) tagCommit(ctx context.Context, tag string) (string, error) {
	var t struct {
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	if err := g.gl.GetJSON(ctx, "/repository/tags/"+url.PathEscape(tag), nil, &t); err != nil {
		if errors.Is(err, issueimport.ErrNotFound) { // el tag ya no existe: la versión queda sin marcador, y el motor lo dice
			return "", nil
		}
		return "", wrap(err)
	}
	return t.Commit.ID, nil
}

func (g *GitLab) Releases(ctx context.Context, fn func(Release) error) error {
	type r struct {
		TagName     string    `json:"tag_name"`
		Name        string    `json:"name"`
		Description string    `json:"description"`
		CreatedAt   time.Time `json:"created_at"`
		ReleasedAt  time.Time `json:"released_at"`
		Upcoming    bool      `json:"upcoming_release"`
		Author      *glUser   `json:"author"`
		Commit      struct {
			ID string `json:"id"`
		} `json:"commit"`
		Links struct {
			Self string `json:"self"`
		} `json:"_links"`
		Assets struct {
			Links []glAssetLink `json:"links"`
		} `json:"assets"` // `sources` son los empaquetados del código: jighub hace los suyos
	}
	p := g.gl.Project()
	q := url.Values{"order_by": {"released_at"}, "sort": {"asc"}}
	var list releaseList
	err := glEach(ctx, g, "/releases", q, func(x r) error {
		link := x.Links.Self
		if link == "" {
			link = p.Server + "/" + p.Path + "/-/releases/" + url.PathEscape(x.TagName)
		}
		files, over, body, err := g.releaseAssets(ctx, x.Assets.Links, x.Description)
		if err != nil {
			return err
		}
		// GitLab no tiene borradores: la «próxima versión» (fecha de publicación futura) es lo más parecido, y no se migra como publicada.
		return list.add(Release{Tag: x.TagName, Title: x.Name, Body: g.gl.Project().Links(body), Author: glLogin(x.Author), URL: link, CommitSHA: x.Commit.ID,
			Draft: x.Upcoming, CreatedAt: x.CreatedAt, PublishedAt: x.ReleasedAt, Files: files, FilesOver: over})
	})
	over := err
	if err != nil && !errors.Is(err, issueimport.ErrLimit) {
		return err
	}
	all := list.all
	sort.SliceStable(all, func(i, j int) bool { return when(all[i]).Before(when(all[j])) })
	for _, rel := range all {
		if rel.CommitSHA == "" && !rel.Draft {
			if rel.CommitSHA, err = g.tagCommit(ctx, rel.Tag); err != nil {
				return err
			}
		}
		if err := fn(rel); err != nil {
			return err
		}
	}
	return over
}

// Tags implementa TagLister. GitLab da el commit al que apunta cada etiqueta, ya sin la capa de una anotada.
func (g *GitLab) Tags(ctx context.Context) (map[string]string, error) {
	type t struct {
		Name   string `json:"name"`
		Commit struct {
			ID string `json:"id"`
		} `json:"commit"`
	}
	out := map[string]string{}
	err := glEach(ctx, g, "/repository/tags", url.Values{}, func(x t) error {
		if len(out) >= maxTags {
			return overLimit("el repositorio tiene más de %d tags", maxTags) // idioma: no (se guarda en la migración)
		}
		out[issueimport.Clip(x.Name, 256)] = issueimport.Clip(x.Commit.ID, 64)
		return nil
	})
	if noRepository(err) {
		return nil, nil
	}
	return out, err
}

// History implementa HistoryReader con la lista de commits (100 por petición).
func (g *GitLab) History(ctx context.Context, tip string, fn func(sha string, parents []string)) error {
	type c struct {
		ID      string   `json:"id"`
		Parents []string `json:"parent_ids"`
	}
	most, n := maxHistoryAnonymous, 0
	if g.gl.Authenticated() {
		most = maxHistory
	}
	err := glEach(ctx, g, "/repository/commits", url.Values{"ref_name": {tip}}, func(x c) error {
		if n >= most {
			return overLimit("se leyeron los %d commits más nuevos de la historia", n) // idioma: no (se guarda en la migración)
		}
		n++
		for i := range x.Parents {
			x.Parents[i] = issueimport.Clip(x.Parents[i], 64)
		}
		fn(issueimport.Clip(x.ID, 64), x.Parents)
		return nil
	})
	if noRepository(err) {
		return nil
	}
	return err
}

// noRepository dice si GitLab contestó que ahí no hay repositorio que leer.
func noRepository(err error) bool {
	var pe *PermanentError
	return errors.As(err, &pe) && pe.Code == CodeNotFound
}

type glAssetLink struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

const (
	// maxAssetLinks y maxAssetLinksText topan los enlaces de una versión que se copian a sus notas.
	maxAssetLinks     = 100
	maxAssetLinksText = 20000
	// maxLinkedBody es lo que ocupan juntos la descripción y esos enlaces: deja sitio al pie que se añade a las notas.
	maxLinkedBody = 90000
)

// releaseAssets reparte los enlaces de una versión: los archivos subidos al propio proyecto son adjuntos (se piden con el
// token) y los demás no se descargan, quedan como enlaces al final de las notas, que es lo que devuelve body.
func (g *GitLab) releaseAssets(ctx context.Context, links []glAssetLink, description string) (files []ReleaseFile, over int, body string, err error) {
	p := g.gl.Project()
	var section strings.Builder
	listed, more := 0, 0
	for _, l := range links {
		var id int64
		if strings.Contains(l.URL, "/-/project/") { // ese formato lleva el número del proyecto
			in, err := g.projectInfo(ctx)
			if err != nil {
				return nil, 0, "", err
			}
			id = in.ID
		}
		if upload, ok := p.Upload(l.URL, id); ok {
			if len(files) >= releases.MaxAttachmentCount {
				over++
				continue
			}
			_, name, _ := strings.Cut(upload, "/")
			files = append(files, ReleaseFile{ID: upload, Name: name, NoSize: true})
			continue
		}
		line := linkLine(l.Name, l.URL)
		if line == "" || listed >= maxAssetLinks || section.Len()+len(line) > maxAssetLinksText {
			more++
			continue
		}
		listed++
		section.WriteString(line)
	}
	if more > 0 {
		fmt.Fprintf(&section, "\nEnlaces de la versión que no se copiaron: %d.\n", more) // idioma: no (contenido importado que se guarda en el proyecto)
	}
	if section.Len() == 0 {
		return files, over, description, nil
	}
	tail := "\n\n**Enlaces de la versión**\n\n" + section.String() // idioma: no (contenido importado que se guarda en el proyecto)
	return files, over, issueimport.Clip(description, maxLinkedBody-len(tail)) + tail, nil
}

// linkLine es un enlace como elemento de lista en markdown; vacío si no es una dirección http o https que se pueda copiar.
func linkLine(name, address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil {
		return ""
	}
	target := strings.NewReplacer("(", "%28", ")", "%29", " ", "%20", "<", "%3C", ">", "%3E").Replace(u.String())
	if len(target) > 2000 {
		return ""
	}
	name = oneLine(issueimport.Clip(name, 200))
	if name == "" {
		name = u.Host
	}
	return "- [" + escMD(name) + "](" + target + ")\n"
}

// mrURL es la dirección de un merge request.
func (g *GitLab) mrURL(number int) string {
	p := g.gl.Project()
	return p.Server + "/" + p.Path + "/-/merge_requests/" + strconv.Itoa(number)
}

func (g *GitLab) PullRequests(ctx context.Context, fn func(PullRequest) error) error {
	return g.mergeRequests(ctx, "all", fn)
}

// mergeRequests entrega los cerrados y unidos («all») o los abiertos («opened»).
func (g *GitLab) mergeRequests(ctx context.Context, state string, fn func(PullRequest) error) error {
	in, err := g.projectInfo(ctx)
	if err != nil {
		return err
	}
	if in.MREnabled != nil && !*in.MREnabled { // sin merge requests: no hay nada que traer, y la API contestaría 403
		return nil
	}
	type mr struct {
		IID         int                          `json:"iid"`
		Title       string                       `json:"title"`
		Description string                       `json:"description"`
		State       string                       `json:"state"` // opened | closed | merged | locked
		WebURL      string                       `json:"web_url"`
		Author      *glUser                      `json:"author"`
		MergeSHA    string                       `json:"merge_commit_sha"`
		SquashSHA   string                       `json:"squash_commit_sha"`
		HeadSHA     string                       `json:"sha"`
		MergedAt    *time.Time                   `json:"merged_at"`
		ClosedAt    *time.Time                   `json:"closed_at"`
		CreatedAt   time.Time                    `json:"created_at"`
		UpdatedAt   time.Time                    `json:"updated_at"`
		Draft       bool                         `json:"draft"`
		Source      string                       `json:"source_branch"`
		Target      string                       `json:"target_branch"`
		Labels      issueimport.Bounded[glLabel] `json:"labels"`
		Milestone   *struct {
			Title string `json:"title"`
		} `json:"milestone"`
	}
	q := url.Values{"state": {state}, "order_by": {"created_at"}, "sort": {"asc"}, "with_labels_details": {"true"}}
	return glEach(ctx, g, "/merge_requests", q, func(x mr) error {
		open := x.State == "opened"
		if open != (state == "opened") || !open && x.State != "merged" && x.State != "closed" { // el que se está uniendo, en la siguiente vez
			return nil
		}
		p := PullRequest{Number: x.IID, Ref: "!" + strconv.Itoa(x.IID), Title: x.Title, Body: g.gl.Project().Links(x.Description), Author: glLogin(x.Author), URL: x.WebURL,
			HeadRef: x.Source, BaseRef: x.Target, HeadSHA: issueimport.Clip(x.HeadSHA, 64), Draft: x.Draft, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, Merged: x.State == "merged"}
		if p.URL == "" {
			p.URL = g.mrURL(x.IID)
		}
		if x.ClosedAt != nil {
			p.ClosedAt = *x.ClosedAt
		}
		if p.Merged {
			switch {
			case x.MergedAt != nil:
				p.MergedAt = *x.MergedAt
			case x.ClosedAt != nil:
				p.MergedAt = *x.ClosedAt
			default:
				p.MergedAt = x.UpdatedAt
			}
			// Fusión con commit de fusión; si no, el squash; si no, la fusión fue «fast-forward» y el último commit del MR es ya el del tronco.
			for _, sha := range []string{x.MergeSHA, x.SquashSHA, x.HeadSHA} {
				if sha != "" {
					p.MergeSHA = sha
					break
				}
			}
		}
		if x.Milestone != nil {
			p.Milestone = x.Milestone.Title
		}
		for _, l := range x.Labels {
			p.Labels = append(p.Labels, l.label())
		}
		g.mu.Lock()
		if g.heads == nil {
			g.heads = map[int]string{}
		}
		g.heads[x.IID] = x.HeadSHA
		g.mu.Unlock()
		return fn(p)
	})
}

// Conversation lee las notas de un merge request, sin las que escribe el sistema («cambió la etiqueta», «unió») ni las internas. Las que
// comentan una línea del diff van como comentarios de línea, con su hilo y lo que comentaban (anchorNotes); GitLab no guarda las reseñas
// como textos aparte, así que no hay de ese tipo.
func (g *GitLab) Conversation(ctx context.Context, number int) ([]Comment, error) {
	type note struct {
		ID        int64     `json:"id"`
		Body      string    `json:"body"`
		Author    *glUser   `json:"author"`
		CreatedAt time.Time `json:"created_at"`
		System    bool      `json:"system"`
		Internal  bool      `json:"internal"`
		// GitLab da los dos nombres.
		Confidential bool   `json:"confidential"`
		Type         string `json:"type"`
		Position     *struct {
			NewPath string `json:"new_path"`
			OldPath string `json:"old_path"`
			NewLine *int   `json:"new_line"`
			OldLine *int   `json:"old_line"`
			HeadSHA string `json:"head_sha"`
		} `json:"position"`
	}
	base := g.mrURL(number)
	heads := map[int64]string{} // comentario de línea → el commit del diff que comentaba
	t := conversation{max: g.gl.Limits()}
	q := url.Values{"order_by": {"created_at"}, "sort": {"asc"}}
	err := glEach(ctx, g, "/merge_requests/"+strconv.Itoa(number)+"/notes", q, func(x note) error {
		if x.System && !x.Internal && !x.Confidential {
			// Las aprobaciones solo quedan en estas notas del sistema, con texto fijo en inglés. La que se retiró no se guarda.
			switch x.Body {
			case "approved this merge request": // idioma: no (se compara con lo que manda GitLab)
				return t.add(Comment{Kind: CommentReview, ID: x.ID, Author: glLogin(x.Author), Verdict: "approved", Body: noReviewText,
					URL: base + "#note_" + strconv.FormatInt(x.ID, 10), CreatedAt: x.CreatedAt})
			case "unapproved this merge request": // idioma: no (se compara con lo que manda GitLab)
				t.all = slices.DeleteFunc(t.all, func(c Comment) bool {
					return c.Kind == CommentReview && c.Author == issueimport.Clip(glLogin(x.Author), 100)
				})
			}
		}
		if x.System || x.Internal || x.Confidential || strings.TrimSpace(x.Body) == "" {
			return nil
		}
		c := Comment{Kind: CommentIssue, ID: x.ID, Author: glLogin(x.Author), Body: g.gl.Project().Links(x.Body), URL: base + "#note_" + strconv.FormatInt(x.ID, 10), CreatedAt: x.CreatedAt}
		if x.Type == "DiffNote" && x.Position != nil {
			c.Kind = CommentLine
			c.Path = x.Position.NewPath
			if c.Path == "" {
				c.Path = x.Position.OldPath
			}
			switch {
			case x.Position.NewLine != nil:
				c.Line = *x.Position.NewLine
			case x.Position.OldLine != nil:
				c.Line, c.Side = *x.Position.OldLine, "LEFT"
			}
			heads[c.ID] = x.Position.HeadSHA
		}
		return t.add(c)
	})
	var pe *PermanentError
	if !g.gl.Authenticated() && errors.As(err, &pe) && pe.Code == CodeAuth { // las notas de un merge request piden token
		return nil, nil
	}
	if err != nil && !errors.Is(err, issueimport.ErrLimit) {
		return nil, err
	}
	out := t.all
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	if aerr := g.anchorNotes(ctx, number, out, heads); aerr != nil {
		return nil, aerr
	}
	return out, err
}

// anchorNotes completa los comentarios de línea: a cuál contesta cada uno (las discusiones) y, de los que comentaban el diff
// que sigue siendo el del merge request, el trozo que comentaban. Sin línea comentada no se pide nada; lo que GitLab no deje
// leer se queda sin ello y los comentarios entran igual.
func (g *GitLab) anchorNotes(ctx context.Context, number int, list []Comment, heads map[int64]string) error {
	lines := map[int64]*Comment{}
	for i := range list {
		if list[i].Kind == CommentLine {
			lines[list[i].ID] = &list[i]
		}
	}
	if len(lines) == 0 {
		return nil
	}
	rest := "/merge_requests/" + strconv.Itoa(number)
	optional := func(err error) error {
		var pe *PermanentError
		if errors.As(err, &pe) || errors.Is(err, issueimport.ErrLimit) && !errors.Is(err, issueimport.ErrBudget) {
			return nil
		}
		return err
	}
	type discussion struct {
		Notes []struct {
			ID int64 `json:"id"`
		} `json:"notes"`
	}
	err := glEach(ctx, g, rest+"/discussions", url.Values{}, func(d discussion) error {
		var root int64
		for _, n := range d.Notes {
			c := lines[n.ID]
			switch {
			case c == nil:
			case root == 0:
				root = n.ID
			default:
				c.ReplyTo = root
			}
		}
		return nil
	})
	if err = optional(err); err != nil {
		return err
	}
	g.mu.Lock()
	head := g.heads[number]
	g.mu.Unlock()
	wanted := map[string][]*Comment{} // archivo → los que abren hilo sobre el diff de hoy
	for id, c := range lines {
		if c.ReplyTo == 0 && head != "" && heads[id] == head && c.Line > 0 {
			wanted[c.Path] = append(wanted[c.Path], c)
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	type file struct {
		NewPath string `json:"new_path"`
		OldPath string `json:"old_path"`
		Diff    string `json:"diff"`
	}
	err = glEach(ctx, g, rest+"/diffs", url.Values{}, func(f file) error {
		path := f.NewPath
		if path == "" {
			path = f.OldPath
		}
		for _, c := range wanted[path] {
			if hunk := hunkUpTo(f.Diff, c.Side == "LEFT", c.Line); hunk != "" {
				c.Hunk, c.HunkLine = hunkTail(hunk), c.Line
			}
		}
		return nil
	})
	return optional(err)
}

var hunkHeadRE = regexp.MustCompile(`^@@ -([0-9]{1,9})(?:,[0-9]+)? \+([0-9]{1,9})(?:,[0-9]+)? @@`)

// hunkUpTo es el trozo de diff que acaba en la línea comentada (del lado de antes si old), como lo da GitHub; vacío si no está.
func hunkUpTo(diff string, old bool, line int) string {
	lines := strings.Split(diff, "\n")
	start, was, now := -1, 0, 0
	for i, l := range lines {
		if m := hunkHeadRE.FindStringSubmatch(l); m != nil {
			start = i
			was, _ = strconv.Atoi(m[1])
			now, _ = strconv.Atoi(m[2])
			continue
		}
		if start < 0 || l == "" || l[0] == '\\' { // «\ No newline at end of file»
			continue
		}
		before, after := l[0] != '+', l[0] != '-'
		if old && before && was == line || !old && after && now == line {
			return strings.Join(lines[start:i+1], "\n")
		}
		if before {
			was++
		}
		if after {
			now++
		}
	}
	return ""
}

// ImportIssues trae los issues con internal/issueimport (el mismo trabajo de «Importar issues»), con el mismo cliente. Los issues
// confidenciales no se traen: el proyecto de jighub puede tener más lectores que el de GitLab.
func (g *GitLab) ImportIssues(ctx context.Context, env IssueEnv, progress func(IssueProgress)) (IssueProgress, error) {
	if env.Manager == nil {
		return IssueProgress{}, &PermanentError{Code: CodeInvalid, Msg: "El gestor de issues no está conectado."} // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	in, err := g.projectInfo(ctx)
	if err != nil {
		return IssueProgress{}, err
	}
	if in.IssuesEnabled != nil && !*in.IssuesEnabled { // sin issues: no hay nada que traer, y el cliente de issues lo daría por error
		return IssueProgress{}, nil
	}
	neutral := func(x issueimport.Run) IssueProgress {
		out := IssueProgress{Total: x.Total, Created: x.Created, Updated: x.Updated, Unchanged: x.Unchanged, Failed: x.Failed, Skipped: x.Skipped, Relations: x.Relations, Pictures: x.Pictures, Files: x.Files, Left: x.Left, Errors: x.Errors, Omitted: x.Omitted}
		if x.Skipped > 0 {
			out.SkippedNote = strconv.Itoa(x.Skipped) + " issues confidenciales no se traen" // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		}
		return out
	}
	run, err := env.Manager.ImportIssues(ctx, g.gl, env.Project, env.IncludeClosed, env.By, env.ByID, env.Check, func(x issueimport.Run) {
		if progress != nil {
			progress(neutral(x))
		}
	})
	return neutral(run), wrap(err)
}
