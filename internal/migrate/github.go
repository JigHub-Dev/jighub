package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"jighub/internal/issueimport"
)

// El origen GitHub: la API REST pública con el mismo cliente que usa la importación de issues (paginación por la cabecera Link,
// límite de peticiones por X-RateLimit-*). Sin token vale el límite anónimo, 60 peticiones por hora: para un repositorio de verdad
// hace falta un token de solo lectura. Cuesta una petición por página de cada lista y tres por cada pull request (comentarios,
// reseñas y comentarios de línea); desde el sexto, una (las reseñas) si los comentarios del repositorio caben en sus listas.

func init() {
	Register("github", func(repo, token, base string) (Provider, error) {
		r, err := issueimport.ParseRepo(repo)
		if err != nil {
			return nil, &PermanentError{Code: CodeInvalid, Msg: err.Error()}
		}
		gh := issueimport.NewGitHub(token, r)
		if base != "" {
			gh.Base = base
		}
		g := &GitHub{gh: gh, historyMax: maxHistory}
		if token == "" {
			g.historyMax = maxHistoryAnonymous
		}
		return g, nil
	})
}

// GitHub es el Provider de GitHub.
type GitHub struct {
	gh         *issueimport.GitHub
	historyMax int // commits que se leen de la historia, como mucho

	tags map[string]string // las etiquetas, leídas una vez

	opened map[int]time.Time // cuándo se abrió cada pull request listado
	// defaultBranch es la rama principal del repositorio, una vez preguntada.
	defaultBranch string
	asked         int       // conversaciones pedidas
	feed          *pullFeed // los comentarios de todo el repositorio desde un pull request; nil: se piden uno a uno
	noFeed        bool      // la lista no cupo
}

// Oversized es cuántos elementos saltó el cliente por tamaño.
func (g *GitHub) Oversized() int { return g.gh.Oversized() }

func (g *GitHub) Name() string     { return "github" }
func (g *GitHub) Source() string   { return g.gh.Origin().Source }
func (g *GitHub) Requests() int    { return g.gh.Requests() }
func (g *GitHub) CloneURL() string { return "https://github.com/" + g.gh.Repo().Full() + ".git" }

// wrap traduce los errores del cliente a los del motor.
func wrap(err error) error {
	if err == nil {
		return nil
	}
	var rl *issueimport.RateLimitError
	switch {
	case errors.As(err, &rl):
		return &WaitError{Until: rl.Reset, Message: rl.Error()}
	case errors.Is(err, issueimport.ErrAuth), errors.Is(err, issueimport.ErrDenied):
		return &PermanentError{Code: CodeAuth, Msg: err.Error()}
	case errors.Is(err, issueimport.ErrNotFound):
		return &PermanentError{Code: CodeNotFound, Msg: err.Error()}
	}
	return err
}

func (g *GitHub) Describe(ctx context.Context) (Repo, error) {
	var r struct {
		FullName string `json:"full_name"`
		HTMLURL  string `json:"html_url"`
		Private  bool   `json:"private"`
	}
	if err := g.gh.GetJSON(ctx, "", nil, &r); err != nil {
		return Repo{}, wrap(err)
	}
	return Repo{FullName: r.FullName, URL: r.HTMLURL, Private: r.Private}, nil
}

type ghUser struct {
	Login string `json:"login"`
}

func login(u *ghUser) string {
	if u == nil {
		return ""
	}
	return u.Login
}

// each decodifica cada elemento de una lista paginada como T y lo entrega.
func each[T any](ctx context.Context, g *GitHub, rest string, q url.Values, fn func(T) error) error {
	return wrap(g.gh.Items(ctx, rest, q, func(raw json.RawMessage) error {
		var it T
		if err := json.Unmarshal(raw, &it); err != nil {
			return issueimport.Unreadable("GitHub", err)
		}
		return fn(it)
	}))
}

func (g *GitHub) Labels(ctx context.Context, fn func(Label) error) error {
	type l struct{ Name, Color, Description string }
	return each(ctx, g, "/labels", nil, func(x l) error { return fn(Label{Name: x.Name, Color: x.Color, Description: x.Description}) })
}

func (g *GitHub) Milestones(ctx context.Context, fn func(Milestone) error) error {
	type m struct {
		Title       string     `json:"title"`
		Description string     `json:"description"`
		State       string     `json:"state"`
		DueOn       *time.Time `json:"due_on"`
		CreatedAt   time.Time  `json:"created_at"`
		ClosedAt    *time.Time `json:"closed_at"`
	}
	q := url.Values{"state": {"all"}, "sort": {"due_on"}, "direction": {"asc"}}
	return each(ctx, g, "/milestones", q, func(x m) error {
		return fn(Milestone{Title: x.Title, Description: x.Description, Due: x.DueOn, Closed: x.State == "closed", CreatedAt: x.CreatedAt, ClosedAt: x.ClosedAt})
	})
}

// maxBranchNotes: de un repositorio con cientos de ramas se nombran las primeras.
const maxBranchNotes = 50

var errEnoughBranches = errors.New("ya hay bastantes ramas") // idioma: no (corte interno, no se enseña)

// CodeLeft implementa CodeDescriber con tres peticiones (más una por cada cien ramas). Las fusiones se miran en los cien commits
// más nuevos.
func (g *GitHub) CodeLeft(ctx context.Context) (CodeLeft, error) {
	var repo struct {
		HTMLURL       string `json:"html_url"`
		DefaultBranch string `json:"default_branch"`
	}
	if err := g.gh.GetJSON(ctx, "", nil, &repo); err != nil {
		return CodeLeft{}, wrap(err)
	}
	if repo.DefaultBranch == "" {
		return CodeLeft{}, nil
	}
	left := CodeLeft{Main: issueimport.Clip(repo.DefaultBranch, 256), URL: repo.HTMLURL}
	type b struct{ Name string }
	err := each(ctx, g, "/branches", nil, func(x b) error {
		if x.Name == "" || x.Name == repo.DefaultBranch {
			return nil
		}
		if len(left.Branches) == maxBranchNotes {
			left.More = true
			return errEnoughBranches
		}
		parts := strings.Split(x.Name, "/")
		for i := range parts {
			parts[i] = url.PathEscape(parts[i])
		}
		left.Branches = append(left.Branches, Branch{Name: issueimport.Clip(x.Name, 256), URL: repo.HTMLURL + "/tree/" + strings.Join(parts, "/")})
		return nil
	})
	if err != nil && !left.More {
		return CodeLeft{}, err
	}
	var commits []struct{ Parents []struct{} }
	if err := g.gh.GetJSON(ctx, "/commits", url.Values{"sha": {repo.DefaultBranch}, "per_page": {"100"}}, &commits); err != nil {
		return CodeLeft{}, wrap(err)
	}
	left.Merges = slices.ContainsFunc(commits, func(c struct{ Parents []struct{} }) bool { return len(c.Parents) > 1 })
	return left, nil
}

// tagCommits lee todos los tags con el commit al que apuntan. La lista de tags de GitHub ya trae el commit «pelado»: un tag anotado
// apunta a su commit, no al objeto del tag.
func (g *GitHub) tagCommits(ctx context.Context) (map[string]string, error) {
	if g.tags != nil {
		return g.tags, nil
	}
	type t struct {
		Name   string `json:"name"`
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	out := map[string]string{}
	err := each(ctx, g, "/tags", nil, func(x t) error {
		if len(out) >= maxTags {
			return overLimit("el repositorio tiene más de %d tags", maxTags) // idioma: no (se guarda en la migración)
		}
		out[issueimport.Clip(x.Name, 256)] = issueimport.Clip(x.Commit.SHA, 64)
		return nil
	})
	if err == nil {
		g.tags = out
	}
	return out, err
}

// Tags implementa TagLister.
func (g *GitHub) Tags(ctx context.Context) (map[string]string, error) { return g.tagCommits(ctx) }

// History implementa HistoryReader con la lista de commits (100 por petición).
func (g *GitHub) History(ctx context.Context, tip string, fn func(sha string, parents []string)) error {
	type c struct {
		SHA     string `json:"sha"`
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	n := 0
	return each(ctx, g, "/commits", url.Values{"sha": {tip}}, func(x c) error {
		if n >= g.historyMax {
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
}

func (g *GitHub) Releases(ctx context.Context, fn func(Release) error) error {
	tags, err := g.tagCommits(ctx)
	if err != nil {
		return err
	}
	type r struct {
		TagName     string    `json:"tag_name"`
		Name        string    `json:"name"`
		Body        string    `json:"body"`
		HTMLURL     string    `json:"html_url"`
		Draft       bool      `json:"draft"`
		Prerelease  bool      `json:"prerelease"`
		CreatedAt   time.Time `json:"created_at"`
		PublishedAt time.Time `json:"published_at"`
		Author      *ghUser   `json:"author"`
		Assets      ghAssets  `json:"assets"`
	}
	var list releaseList
	err = each(ctx, g, "/releases", nil, func(x r) error {
		return list.add(Release{Tag: x.TagName, Title: x.Name, Body: x.Body, Author: login(x.Author), URL: x.HTMLURL, CommitSHA: tags[x.TagName],
			Draft: x.Draft, Prerelease: x.Prerelease, CreatedAt: x.CreatedAt, PublishedAt: x.PublishedAt, Files: x.Assets.list, FilesOver: x.Assets.over})
	})
	// Con un tope se traen las que cupieron, y el tope se dice al final.
	over := err
	if err != nil && !errors.Is(err, issueimport.ErrLimit) {
		return err
	}
	all := list.all
	// GitHub las da de la más nueva a la más antigua; el motor las quiere en orden de historia.
	sort.SliceStable(all, func(i, j int) bool { return when(all[i]).Before(when(all[j])) })
	for _, rel := range all {
		if err := fn(rel); err != nil {
			return err
		}
	}
	return over
}

// ghAssets son los adjuntos de una versión (`assets`). Con token se piden por `id` a la API; sin token, por su
// `browser_download_url`, que no gasta el cupo (issueimport.GitHub.ReleaseAsset).
type ghAssets struct {
	list []ReleaseFile
	over int
}

// UnmarshalJSON implementa json.Unmarshaler.
func (a *ghAssets) UnmarshalJSON(data []byte) (err error) {
	type asset struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		State  string `json:"state"` // uploaded | open
		Digest string `json:"digest"`
		Web    string `json:"browser_download_url"`
	}
	a.list, a.over, err = listFiles(data, func(x asset) ReleaseFile {
		f := ReleaseFile{ID: strconv.FormatInt(x.ID, 10), Name: x.Name, Size: x.Size, Digest: issueimport.Clip(x.Digest, 80),
			Web: issueimport.Clip(x.Web, 2000)}
		if x.State == "open" {
			f.Why = "en el origen no terminó de subirse" // idioma: no (se guarda en la migración)
		}
		return f
	})
	return err
}

// FetchFile implementa FileFetcher.
func (g *GitHub) FetchFile(ctx context.Context, f ReleaseFile, save func(io.Reader) error) error {
	return wrap(g.gh.ReleaseAsset(ctx, f.ID, f.Web, save))
}

// AllowPrivateRedirects es issueimport.Core.AllowPrivateRedirects (Service.openProvider).
func (g *GitHub) AllowPrivateRedirects() { g.gh.AllowPrivateRedirects() }

var _ FileFetcher = (*GitHub)(nil)

func when(r Release) time.Time {
	if !r.PublishedAt.IsZero() {
		return r.PublishedAt
	}
	return r.CreatedAt
}

func (g *GitHub) PullRequests(ctx context.Context, fn func(PullRequest) error) error {
	return g.pulls(ctx, "closed", fn)
}

// pulls recorre los pull requests en ese estado, del más viejo al más nuevo.
func (g *GitHub) pulls(ctx context.Context, state string, fn func(PullRequest) error) error {
	type pr struct {
		Number    int        `json:"number"`
		Title     string     `json:"title"`
		Body      string     `json:"body"`
		HTMLURL   string     `json:"html_url"`
		User      *ghUser    `json:"user"`
		MergeSHA  string     `json:"merge_commit_sha"`
		MergedAt  *time.Time `json:"merged_at"`
		ClosedAt  *time.Time `json:"closed_at"`
		CreatedAt time.Time  `json:"created_at"`
		UpdatedAt time.Time  `json:"updated_at"`
		Labels    issueimport.Bounded[struct {
			Name, Color, Description string
		}] `json:"labels"`
		Milestone *struct {
			Title string `json:"title"`
		} `json:"milestone"`
		Draft bool `json:"draft"`
		Head  struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"base"`
	}
	q := url.Values{"state": {state}, "sort": {"created"}, "direction": {"asc"}}
	return each(ctx, g, "/pulls", q, func(x pr) error {
		if g.opened == nil {
			g.opened = map[int]time.Time{}
		}
		g.opened[x.Number] = x.CreatedAt
		p := PullRequest{Number: x.Number, Title: x.Title, Body: x.Body, Author: login(x.User), URL: x.HTMLURL, HeadRef: x.Head.Ref, BaseRef: x.Base.Ref,
			BaseSHA: issueimport.Clip(x.Base.SHA, 64), HeadSHA: issueimport.Clip(x.Head.SHA, 64), Draft: x.Draft,
			CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, Merged: x.MergedAt != nil}
		if x.ClosedAt != nil {
			p.ClosedAt = *x.ClosedAt
		}
		if x.MergedAt != nil {
			p.MergedAt = *x.MergedAt
			p.MergeSHA = x.MergeSHA
		}
		if x.Milestone != nil {
			p.Milestone = x.Milestone.Title
		}
		for _, l := range x.Labels {
			p.Labels = append(p.Labels, Label{Name: l.Name, Color: l.Color, Description: l.Description})
		}
		return fn(p)
	})
}

// ghPullComment es un comentario, una reseña o un comentario de línea como los da GitHub.
type ghPullComment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	HTMLURL   string    `json:"html_url"`
	User      *ghUser   `json:"user"`
	CreatedAt time.Time `json:"created_at"`
	Path      string    `json:"path"`
	Line      int       `json:"line"`
	OrigLine  int       `json:"original_line"`
	OrigStart int       `json:"original_start_line"`
	Side      string    `json:"side"`
	Hunk      string    `json:"diff_hunk"`
	ReplyTo   int64     `json:"in_reply_to_id"`
	State     string    `json:"state"`
	Submitted time.Time `json:"submitted_at"`
	IssueURL  string    `json:"issue_url"`        // en la lista del repositorio: de qué issue o pull request es
	PullURL   string    `json:"pull_request_url"` // lo mismo en la de comentarios de línea
}

// pullFeed son los comentarios y los de línea de los pull requests desde el número from, leídos de las listas del repositorio.
type pullFeed struct {
	from         int
	issue, lines map[int][]ghPullComment
}

var errFeedFull = errors.New("la lista de comentarios del repositorio no cabe") // idioma: no (interno)

// loadFeed lee las dos listas desde que se abrió el pull request from. Si no caben, se siguen pidiendo uno a uno.
func (g *GitHub) loadFeed(ctx context.Context, from int) error {
	f := &pullFeed{from: from, issue: map[int][]ghPullComment{}, lines: map[int][]ghPullComment{}}
	size := 0
	read := func(rest string, into map[int][]ghPullComment) error {
		n := 0
		q := url.Values{"sort": {"created"}, "direction": {"asc"}, "since": {g.opened[from].UTC().Format(time.RFC3339)}}
		return each(ctx, g, rest, q, func(x ghPullComment) error {
			n++
			size += len(x.Body) + len(x.Hunk)
			if n > maxFeedItems || size > maxFeedBytes {
				return errFeedFull
			}
			of := x.IssueURL + x.PullURL
			if num, err := strconv.Atoi(of[strings.LastIndexByte(of, '/')+1:]); err == nil && num >= from {
				into[num] = append(into[num], x)
			}
			return nil
		})
	}
	err := read("/issues/comments", f.issue)
	if err == nil {
		err = read("/pulls/comments", f.lines)
	}
	switch {
	case errors.Is(err, errFeedFull):
		g.noFeed = true
		return nil
	case err != nil:
		return err
	}
	g.feed = f
	return nil
}

// hunkTail es el final del trozo de diff, que es donde está la línea comentada: empieza por su cabecera si cabe entero.
func hunkTail(h string) string {
	const most = 8000
	if len(h) <= most {
		return h
	}
	head, _, _ := strings.Cut(h, "\n")
	tail := h[len(h)-most:]
	if _, rest, ok := strings.Cut(tail, "\n"); ok {
		tail = rest
	}
	return issueimport.Clip(head, 200) + "\n" + tail
}

// Conversation lee la conversación de un pull request: tres peticiones, o una (las reseñas) desde que sale a cuenta leer los
// comentarios de la lista del repositorio.
func (g *GitHub) Conversation(ctx context.Context, number int) ([]Comment, error) {
	g.asked++
	if g.asked > feedAfter && g.feed == nil && !g.noFeed && !g.opened[number].IsZero() {
		if err := g.loadFeed(ctx, number); err != nil && !errors.Is(err, issueimport.ErrLimit) {
			return nil, err
		}
	}
	n := itoa(number)
	t := conversation{max: g.gh.Limits()}
	add := func(kind string) func(ghPullComment) error {
		return func(x ghPullComment) error {
			if strings.TrimSpace(x.Body) == "" { // de lo que no trae texto solo se guarda quién aprobó o pidió cambios
				if kind != CommentReview || (x.State != "APPROVED" && x.State != "CHANGES_REQUESTED") {
					return nil
				}
				x.Body = noReviewText
			}
			cm := Comment{Kind: kind, ID: x.ID, Author: login(x.User), Body: x.Body, URL: x.HTMLURL, Path: x.Path, CreatedAt: x.CreatedAt}
			cm.Line = x.Line
			if cm.Line == 0 {
				cm.Line = x.OrigLine
			}
			if kind == CommentLine {
				cm.Side, cm.Hunk, cm.HunkLine, cm.HunkStart, cm.ReplyTo = x.Side, hunkTail(x.Hunk), x.OrigLine, x.OrigStart, x.ReplyTo
			}
			if kind == CommentReview {
				cm.CreatedAt = x.Submitted
				cm.Verdict = strings.ToLower(x.State)
			}
			return t.add(cm)
		}
	}
	// thread da los comentarios de este pull request: los de la lista ya leída o, sin ella, pidiéndolos.
	thread := func(list map[int][]ghPullComment, rest, kind string) error {
		if list == nil {
			return each(ctx, g, rest, nil, add(kind))
		}
		for _, x := range list[number] {
			if err := add(kind)(x); err != nil {
				return err
			}
		}
		delete(list, number)
		return nil
	}
	var issue, lines map[int][]ghPullComment
	if g.feed != nil && number >= g.feed.from {
		issue, lines = g.feed.issue, g.feed.lines
	}
	err := thread(issue, "/issues/"+n+"/comments", CommentIssue)
	if err == nil {
		err = each(ctx, g, "/pulls/"+n+"/reviews", nil, add(CommentReview))
	}
	if err == nil {
		err = thread(lines, "/pulls/"+n+"/comments", CommentLine)
	}
	if err != nil && !errors.Is(err, issueimport.ErrLimit) {
		return nil, err
	}
	out := t.all
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, err
}

// ImportIssues trae los issues con internal/issueimport (el mismo trabajo de «Importar issues»), con el mismo cliente: las peticiones se
// cuentan juntas.
func (g *GitHub) ImportIssues(ctx context.Context, env IssueEnv, progress func(IssueProgress)) (IssueProgress, error) {
	if env.Manager == nil {
		return IssueProgress{}, &PermanentError{Code: CodeInvalid, Msg: "El gestor de issues no está conectado."} // idioma: no (se guarda en la migración)
	}
	neutral := func(x issueimport.Run) IssueProgress {
		return IssueProgress{Total: x.Total, Created: x.Created, Updated: x.Updated, Unchanged: x.Unchanged, Failed: x.Failed, Skipped: x.Skipped, Relations: x.Relations, Pictures: x.Pictures, Files: x.Files, Left: x.Left, Errors: x.Errors, Omitted: x.Omitted}
	}
	run, err := env.Manager.ImportIssues(ctx, g.gh, env.Project, env.IncludeClosed, env.By, env.ByID, env.Check, func(x issueimport.Run) {
		if progress != nil {
			progress(neutral(x))
		}
	})
	return neutral(run), wrap(err)
}
