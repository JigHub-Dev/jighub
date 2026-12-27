package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/issueimport"
)

// El origen Gitea o Forgejo (Codeberg incluido): la API REST v1 de la instalación cuya dirección escribe la persona, con el
// mismo cliente que la importación de sus issues (internal/issueimport) y el token en la cabecera Authorization. El
// repositorio se guarda siempre como dirección completa. Cuesta una petición por página de cada lista y, por pull request,
// una de comentarios, una de reseñas y una por cada reseña con comentarios de línea.

// maxReviewThreads es cuántas reseñas con comentarios de línea se leen de un pull request: cada una cuesta una petición.
const maxReviewThreads = 100

func init() {
	Register("gitea", func(repo, token, base string) (Provider, error) {
		p, err := issueimport.ParseGitea("", repo)
		if err != nil {
			return nil, &PermanentError{Code: CodeInvalid, Msg: err.Error()}
		}
		gt := issueimport.NewGitea(token, p)
		if base != "" {
			gt.Base = base
		}
		return &Gitea{gt: gt}, nil
	})
	RegisterServer("gitea", func(server, repo string) (string, error) {
		p, err := issueimport.ParseGitea(server, repo)
		if err != nil {
			return "", err
		}
		return p.Ref(), nil
	})
}

// Gitea es el Provider de Gitea y Forgejo.
type Gitea struct {
	gt *issueimport.Gitea

	mu   sync.Mutex
	info *issueimport.GiteaRepo
	tags map[string]string
}

var (
	_ Provider      = (*Gitea)(nil)
	_ IssueImporter = (*Gitea)(nil)
	_ RepoRefer     = (*Gitea)(nil)
	_ CustomServer  = (*Gitea)(nil)
	_ FileFetcher   = (*Gitea)(nil)
	_ TagLister     = (*Gitea)(nil)
	_ HistoryReader = (*Gitea)(nil)
)

// BlockPrivate deja al origen hablar solo con direcciones públicas (Service.openProvider).
func (g *Gitea) BlockPrivate() { g.gt.BlockPrivate() }

// Oversized es cuántos elementos saltó el cliente por tamaño.
func (g *Gitea) Oversized() int { return g.gt.Oversized() }

func (g *Gitea) Name() string     { return "gitea" }
func (g *Gitea) Source() string   { return g.gt.Project().Source() }
func (g *Gitea) Requests() int    { return g.gt.Requests() }
func (g *Gitea) CloneURL() string { return g.gt.Project().URL() + ".git" }

// RepoRef es la dirección completa: no hay servidor por omisión, y leída sola tiene que dar el mismo repositorio.
func (g *Gitea) RepoRef() string { return g.gt.Project().Ref() }

// ServerURL es la dirección de la instalación, que se comprueba con la política de direcciones.
func (g *Gitea) ServerURL() string { return g.gt.Project().Server }

// repository lee el repositorio una sola vez por migración.
func (g *Gitea) repository(ctx context.Context) (issueimport.GiteaRepo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.info != nil {
		return *g.info, nil
	}
	in, err := g.gt.Repository(ctx)
	if err != nil {
		return in, wrap(err)
	}
	g.info = &in
	return in, nil
}

// off dice que el repositorio tiene apagada una parte: no hay nada que traer, y su API contestaría 404.
func off(has *bool) bool { return has != nil && !*has }

func (g *Gitea) Describe(ctx context.Context) (Repo, error) {
	in, err := g.repository(ctx)
	if err != nil {
		return Repo{}, err
	}
	name := g.gt.Project().Path
	if in.FullName != "" {
		name = issueimport.Clip(in.FullName, 200)
	}
	return Repo{FullName: name, URL: g.gt.Project().URL(), Private: in.Visibility() != "public"}, nil
}

type gtUser struct {
	Login string `json:"login"`
}

func gtLogin(u *gtUser) string {
	if u == nil {
		return ""
	}
	return u.Login
}

type gtLabel struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

func (l gtLabel) label() Label {
	return Label{Name: l.Name, Color: issueimport.GitLabColor(l.Color), Description: l.Description}
}

func gtDecode[T any](fn func(T) error) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		var it T
		if err := json.Unmarshal(raw, &it); err != nil {
			return issueimport.Unreadable("Gitea/Forgejo", err)
		}
		return fn(it)
	}
}

// gtEach decodifica cada elemento de una lista paginada como T y lo entrega.
func gtEach[T any](ctx context.Context, g *Gitea, rest string, q url.Values, fn func(T) error) error {
	return wrap(g.gt.Items(ctx, rest, q, gtDecode(fn)))
}

func (g *Gitea) Labels(ctx context.Context, fn func(Label) error) error {
	return gtEach(ctx, g, "/labels", nil, func(x gtLabel) error { return fn(x.label()) })
}

func (g *Gitea) Milestones(ctx context.Context, fn func(Milestone) error) error {
	type m struct {
		Title       string     `json:"title"`
		Description string     `json:"description"`
		State       string     `json:"state"` // open | closed
		DueOn       *time.Time `json:"due_on"`
		CreatedAt   time.Time  `json:"created_at"`
		ClosedAt    *time.Time `json:"closed_at"`
	}
	return gtEach(ctx, g, "/milestones", url.Values{"state": {"all"}}, func(x m) error {
		return fn(Milestone{Title: x.Title, Description: g.gt.Project().Links(x.Description), Due: x.DueOn, Closed: x.State == "closed", CreatedAt: x.CreatedAt, ClosedAt: x.ClosedAt})
	})
}

// tagCommits lee los tags con el commit al que apuntan. El `target_commitish` de una versión puede ser una rama: no sirve.
func (g *Gitea) tagCommits(ctx context.Context) (map[string]string, error) {
	if g.tags != nil {
		return g.tags, nil
	}
	type t struct {
		Name   string `json:"name"`
		Commit *struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	out := map[string]string{}
	err := gtEach(ctx, g, "/tags", nil, func(x t) error {
		if len(out) >= maxTags {
			return overLimit("el repositorio tiene más de %d tags", maxTags) // idioma: no (nota guardada de la migración)
		}
		if x.Commit != nil {
			out[issueimport.Clip(x.Name, 256)] = issueimport.Clip(x.Commit.SHA, 64)
		}
		return nil
	})
	if err == nil {
		g.tags = out
	}
	return out, err
}

// Tags implementa TagLister.
func (g *Gitea) Tags(ctx context.Context) (map[string]string, error) {
	tags, err := g.tagCommits(ctx)
	if noRepository(err) {
		return nil, nil
	}
	return tags, err
}

// History implementa HistoryReader con la lista de commits, sin pedir de cada uno sus archivos ni su firma.
func (g *Gitea) History(ctx context.Context, tip string, fn func(sha string, parents []string)) error {
	type c struct {
		SHA     string `json:"sha"`
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	most, n := maxHistoryAnonymous, 0
	if g.gt.Authenticated() {
		most = maxHistory
	}
	q := url.Values{"sha": {tip}, "stat": {"false"}, "verification": {"false"}, "files": {"false"}}
	err := gtEach(ctx, g, "/commits", q, func(x c) error {
		if n >= most {
			return overLimit("se leyeron los %d commits más nuevos de la historia", n) // idioma: no (se guarda en la migración)
		}
		n++
		parents := make([]string, 0, len(x.Parents))
		for _, p := range x.Parents {
			parents = append(parents, issueimport.Clip(p.SHA, 64))
		}
		fn(issueimport.Clip(x.SHA, 64), parents)
		return nil
	})
	if noRepository(err) {
		return nil
	}
	return err
}

func (g *Gitea) Releases(ctx context.Context, fn func(Release) error) error {
	in, err := g.repository(ctx)
	if err != nil {
		return err
	}
	if off(in.HasReleases) {
		return nil
	}
	tags, err := g.tagCommits(ctx)
	if err != nil {
		return err
	}
	type r struct {
		TagName     string     `json:"tag_name"`
		Name        string     `json:"name"`
		Body        string     `json:"body"`
		Draft       bool       `json:"draft"`
		Prerelease  bool       `json:"prerelease"`
		CreatedAt   time.Time  `json:"created_at"`
		PublishedAt *time.Time `json:"published_at"`
		Author      *gtUser    `json:"author"`
		Assets      gtAssets   `json:"assets"`
	}
	var list releaseList
	err = gtEach(ctx, g, "/releases", nil, func(x r) error {
		rel := Release{Tag: x.TagName, Title: x.Name, Body: g.gt.Project().Links(x.Body), Author: gtLogin(x.Author), URL: g.gt.Project().URL() + "/releases/tag/" + url.PathEscape(x.TagName),
			CommitSHA: tags[x.TagName], Draft: x.Draft, Prerelease: x.Prerelease, CreatedAt: x.CreatedAt, Files: x.Assets.list, FilesOver: x.Assets.over}
		if x.PublishedAt != nil {
			rel.PublishedAt = *x.PublishedAt
		}
		return list.add(rel)
	})
	// Con un tope se traen las que cupieron, y el tope se dice al final.
	over := err
	if err != nil && !errors.Is(err, issueimport.ErrLimit) {
		return err
	}
	all := list.all
	sort.SliceStable(all, func(i, j int) bool { return when(all[i]).Before(when(all[j])) })
	for _, rel := range all {
		if err := fn(rel); err != nil {
			return err
		}
	}
	return over
}

// gtAssets son los adjuntos de una versión (`assets`), hasta los que jighub admite en una: el resto solo se cuenta. El
// `browser_download_url` no se lee: la dirección se arma con el `uuid` (issueimport.Gitea.Attachment).
type gtAssets struct {
	list []ReleaseFile
	over int
}

// UnmarshalJSON implementa json.Unmarshaler.
func (a *gtAssets) UnmarshalJSON(data []byte) (err error) {
	type asset struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		UUID string `json:"uuid"`
		Type string `json:"type"` // attachment | external
	}
	a.list, a.over, err = listFiles(data, func(x asset) ReleaseFile {
		return ReleaseFile{ID: x.UUID, Name: x.Name, Size: x.Size, External: x.Type == "external"}
	})
	return err
}

// FetchFile implementa FileFetcher.
func (g *Gitea) FetchFile(ctx context.Context, f ReleaseFile, save func(io.Reader) error) error {
	return wrap(g.gt.Attachment(ctx, f.ID, save))
}

// pullURL es la dirección de un pull request.
func (g *Gitea) pullURL(number int) string {
	return g.gt.Project().URL() + "/pulls/" + strconv.Itoa(number)
}

func (g *Gitea) PullRequests(ctx context.Context, fn func(PullRequest) error) error {
	return g.pulls(ctx, "closed", fn)
}

// pulls entrega los pull requests cerrados («closed») o abiertos («open»).
func (g *Gitea) pulls(ctx context.Context, state string, fn func(PullRequest) error) error {
	in, err := g.repository(ctx)
	if err != nil {
		return err
	}
	if off(in.HasPulls) {
		return nil
	}
	type ref struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	}
	type pr struct {
		Number    int                          `json:"number"`
		Title     string                       `json:"title"`
		Body      string                       `json:"body"`
		State     string                       `json:"state"` // open | closed
		User      *gtUser                      `json:"user"`
		Merged    bool                         `json:"merged"`
		MergeSHA  *string                      `json:"merge_commit_sha"`
		MergedAt  *time.Time                   `json:"merged_at"`
		ClosedAt  *time.Time                   `json:"closed_at"`
		CreatedAt time.Time                    `json:"created_at"`
		UpdatedAt time.Time                    `json:"updated_at"`
		Labels    issueimport.Bounded[gtLabel] `json:"labels"`
		Milestone *struct {
			Title string `json:"title"`
		} `json:"milestone"`
		Head      *ref   `json:"head"`
		Base      *ref   `json:"base"`
		MergeBase string `json:"merge_base"`
		Draft     bool   `json:"draft"`
	}
	q := url.Values{"state": {state}, "sort": {"oldest"}}
	// Forgejo entrega como `null` el pull request que no pudo cargar.
	return gtEach(ctx, g, "/pulls", q, func(x *pr) error {
		if x == nil || x.State != state {
			return nil
		}
		p := PullRequest{Number: x.Number, Title: x.Title, Body: g.gt.Project().Links(x.Body), Author: gtLogin(x.User), URL: g.pullURL(x.Number),
			CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, Merged: x.Merged, Draft: x.Draft,
			BaseSHA: issueimport.Clip(x.MergeBase, 64)}
		if x.Head != nil {
			p.HeadRef, p.HeadSHA = x.Head.Ref, issueimport.Clip(x.Head.SHA, 64)
		}
		if x.Base != nil {
			p.BaseRef = x.Base.Ref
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
			if x.MergeSHA != nil {
				p.MergeSHA = *x.MergeSHA
			}
		}
		if x.Milestone != nil {
			p.Milestone = x.Milestone.Title
		}
		for _, l := range x.Labels {
			p.Labels = append(p.Labels, l.label())
		}
		return fn(p)
	})
}

func (g *Gitea) Conversation(ctx context.Context, number int) ([]Comment, error) {
	type review struct {
		ID        int64     `json:"id"`
		Body      string    `json:"body"`
		User      *gtUser   `json:"user"`
		State     string    `json:"state"` // APPROVED | REQUEST_CHANGES | COMMENT | PENDING | REQUEST_REVIEW
		Comments  int       `json:"comments_count"`
		Submitted time.Time `json:"submitted_at"`
	}
	type comment struct {
		ID        int64     `json:"id"`
		Body      string    `json:"body"`
		User      *gtUser   `json:"user"`
		CreatedAt time.Time `json:"created_at"`
		Path      string    `json:"path"`
		Position  int       `json:"position"`
		OrigPos   int       `json:"original_position"`
		Hunk      string    `json:"diff_hunk"` // acaba en la línea comentada

		Assets json.RawMessage `json:"assets"`
	}
	n := strconv.Itoa(number)
	base := g.pullURL(number)
	t := conversation{max: g.gt.Limits()}
	add := func(kind, anchor string, x comment) error {
		// Con los adjuntos que el texto no nombra: un comentario puede ser solo eso.
		body := g.gt.Project().WithAttachments(g.gt.Project().Links(x.Body), x.Assets)
		if strings.TrimSpace(body) == "" {
			return nil
		}
		c := Comment{Kind: kind, ID: x.ID, Author: gtLogin(x.User), Body: body, URL: base + "#" + anchor + strconv.FormatInt(x.ID, 10), Path: x.Path,
			Line: x.Position, CreatedAt: x.CreatedAt}
		if c.Line == 0 && x.OrigPos > 0 { // sobre una línea de antes
			c.Line, c.Side = x.OrigPos, "LEFT"
		}
		if kind == CommentLine {
			c.Hunk, c.HunkLine = hunkTail(x.Hunk), c.Line
		}
		return t.add(c)
	}
	err := g.gt.Unpaged(ctx, "/issues/"+n+"/comments", gtDecode(func(x comment) error { return add(CommentIssue, "issuecomment-", x) }))
	var threads []int64
	if err == nil {
		err = g.gt.Items(ctx, "/pulls/"+n+"/reviews", nil, gtDecode(func(x review) error {
			// Un borrador de reseña solo lo ve su autor: con su token saldría, y aquí lo vería cualquiera.
			verdict := ""
			switch x.State {
			case "APPROVED":
				verdict = "approved"
			case "REQUEST_CHANGES":
				verdict = "changes_requested"
			case "COMMENT":
				verdict = "commented"
			default:
				return nil
			}
			if x.Comments > 0 && len(threads) < maxReviewThreads {
				threads = append(threads, x.ID)
			}
			if strings.TrimSpace(x.Body) == "" { // sin texto solo se guarda quién aprobó o pidió cambios
				if verdict != "approved" && verdict != "changes_requested" {
					return nil
				}
				x.Body = noReviewText
			}
			return t.add(Comment{Kind: CommentReview, ID: x.ID, Author: gtLogin(x.User), Body: g.gt.Project().Links(x.Body), URL: base,
				Verdict: verdict, CreatedAt: x.Submitted})
		}))
	}
	for _, id := range threads {
		if err != nil {
			break
		}
		err = g.gt.Unpaged(ctx, "/pulls/"+n+"/reviews/"+strconv.FormatInt(id, 10)+"/comments",
			gtDecode(func(x comment) error { return add(CommentLine, "issuecomment-", x) }))
	}
	err = wrap(err)
	if err != nil && !errors.Is(err, issueimport.ErrLimit) {
		return nil, err
	}
	out := t.all
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	// Como las enseña Gitea: los comentarios de una misma línea son una conversación, aunque vengan de reseñas distintas.
	first := map[string]int64{}
	for i, c := range out {
		if c.Kind != CommentLine || c.Line == 0 {
			continue
		}
		at := c.Path + "\x00" + c.Side + "\x00" + strconv.Itoa(c.Line)
		if root, ok := first[at]; ok {
			out[i].ReplyTo = root
		} else {
			first[at] = c.ID
		}
	}
	return out, err
}

// ImportIssues trae los issues con internal/issueimport (el mismo trabajo de «Importar issues»), con el mismo cliente.
func (g *Gitea) ImportIssues(ctx context.Context, env IssueEnv, progress func(IssueProgress)) (IssueProgress, error) {
	if env.Manager == nil {
		return IssueProgress{}, &PermanentError{Code: CodeInvalid, Msg: "El gestor de issues no está conectado."} // idioma: no (se guarda en la migración)
	}
	in, err := g.repository(ctx)
	if err != nil {
		return IssueProgress{}, err
	}
	if off(in.HasIssues) || in.ExternalTracker != nil { // sin issues aquí: no hay nada que traer
		return IssueProgress{}, nil
	}
	neutral := func(x issueimport.Run) IssueProgress {
		return IssueProgress{Total: x.Total, Created: x.Created, Updated: x.Updated, Unchanged: x.Unchanged, Failed: x.Failed, Skipped: x.Skipped, Relations: x.Relations, Pictures: x.Pictures, Files: x.Files, Left: x.Left, Errors: x.Errors, Omitted: x.Omitted}
	}
	run, err := env.Manager.ImportIssues(ctx, g.gt, env.Project, env.IncludeClosed, env.By, env.ByID, env.Check, func(x issueimport.Run) {
		if progress != nil {
			progress(neutral(x))
		}
	})
	return neutral(run), wrap(err)
}
