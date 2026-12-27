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
	"time"

	"jighub/internal/issueimport"
)

// El origen GitHub: la API REST pública con el mismo cliente que usa la importación de issues (paginación por la cabecera Link,
// límite de peticiones por X-RateLimit-*). Sin token vale el límite anónimo, 60 peticiones por hora: para un repositorio de verdad
// hace falta un token de solo lectura. Cuesta una petición por página de cada lista y tres por cada pull request (comentarios,
// reseñas y comentarios de línea).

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
		return &GitHub{gh: gh}, nil
	})
}

// GitHub es el Provider de GitHub.
type GitHub struct {
	gh *issueimport.GitHub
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
	}
	q := url.Values{"state": {"all"}, "sort": {"due_on"}, "direction": {"asc"}}
	return each(ctx, g, "/milestones", q, func(x m) error {
		return fn(Milestone{Title: x.Title, Description: x.Description, Due: x.DueOn, Closed: x.State == "closed"})
	})
}

// tagCommits lee todos los tags con el commit al que apuntan. La lista de tags de GitHub ya trae el commit «pelado»: un tag anotado
// apunta a su commit, no al objeto del tag.
func (g *GitHub) tagCommits(ctx context.Context) (map[string]string, error) {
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
	return out, err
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

// ghAssets son los adjuntos de una versión (`assets`). Su `browser_download_url` no se lee: se piden por `id` a la API
// (issueimport.GitHub.Attachment).
type ghAssets struct {
	list []ReleaseFile
	over int
}

// UnmarshalJSON implementa json.Unmarshaler.
func (a *ghAssets) UnmarshalJSON(data []byte) (err error) {
	type asset struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Size  int64  `json:"size"`
		State string `json:"state"` // uploaded | open
	}
	a.list, a.over, err = listFiles(data, func(x asset) ReleaseFile {
		f := ReleaseFile{ID: strconv.FormatInt(x.ID, 10), Name: x.Name, Size: x.Size}
		if x.State == "open" {
			f.Why = "en el origen no terminó de subirse" // idioma: no (se guarda en la migración)
		}
		return f
	})
	return err
}

// FetchFile implementa FileFetcher.
func (g *GitHub) FetchFile(ctx context.Context, f ReleaseFile, save func(io.Reader) error) error {
	return wrap(g.gh.Attachment(ctx, f.ID, save))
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
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	q := url.Values{"state": {"closed"}, "sort": {"created"}, "direction": {"asc"}}
	return each(ctx, g, "/pulls", q, func(x pr) error {
		p := PullRequest{Number: x.Number, Title: x.Title, Body: x.Body, Author: login(x.User), URL: x.HTMLURL, HeadRef: x.Head.Ref, BaseRef: x.Base.Ref,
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

func (g *GitHub) Conversation(ctx context.Context, number int) ([]Comment, error) {
	n := itoa(number)
	t := conversation{max: g.gh.Limits()}
	type c struct {
		ID        int64     `json:"id"`
		Body      string    `json:"body"`
		HTMLURL   string    `json:"html_url"`
		User      *ghUser   `json:"user"`
		CreatedAt time.Time `json:"created_at"`
		Path      string    `json:"path"`
		Line      int       `json:"line"`
		OrigLine  int       `json:"original_line"`
		State     string    `json:"state"`
		Submitted time.Time `json:"submitted_at"`
	}
	add := func(kind string) func(c) error {
		return func(x c) error {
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
			if kind == CommentReview {
				cm.CreatedAt = x.Submitted
				cm.Verdict = strings.ToLower(x.State)
			}
			return t.add(cm)
		}
	}
	err := each(ctx, g, "/issues/"+n+"/comments", nil, add(CommentIssue))
	if err == nil {
		err = each(ctx, g, "/pulls/"+n+"/reviews", nil, add(CommentReview))
	}
	if err == nil {
		err = each(ctx, g, "/pulls/"+n+"/comments", nil, add(CommentLine))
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
