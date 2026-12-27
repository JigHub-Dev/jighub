package issueimport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/textos"
)

// DefaultGitHubBase es la API pública de GitHub.
const DefaultGitHubBase = "https://api.github.com"

var (
	errGitHubRepo     = newErr(ErrRepoName, textos.IssuesIImpGhRepo.T)
	errGitHubNotFound = newErr(ErrNotFound, textos.IssuesIImpGhNoEncontrado.T)
	errGitHubAuth     = newErr(ErrAuth, textos.IssuesIImpGhToken.T)
	errGitHubScope    = newErr(ErrAuth, textos.IssuesIImpGhPermiso.T)
)

// Repo identifica un repositorio de GitHub.
type Repo struct{ Owner, Name string }

// Full es dueño/repo.
func (r Repo) Full() string { return r.Owner + "/" + r.Name }

// Source es la clave del origen que se guarda en issue_imports.
func (r Repo) Source() string { return "github.com/" + strings.ToLower(r.Full()) }

var (
	ownerRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	nameRE  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ParseRepo entiende `dueño/repo`, `github.com/dueño/repo` y la URL completa (con o sin `.git`).
func ParseRepo(s string) (Repo, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s = strings.TrimPrefix(s, "www.")
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	parts := strings.Split(s, "/")
	if len(parts) < 2 || len(parts) > 3 || (len(parts) == 3 && parts[2] != "issues") {
		return Repo{}, errGitHubRepo
	}
	r := Repo{Owner: parts[0], Name: parts[1]}
	if !ownerRE.MatchString(r.Owner) || !nameRE.MatchString(r.Name) || r.Name == "." || r.Name == ".." {
		return Repo{}, errGitHubRepo
	}
	return r, nil
}

// GitHub lee los issues de un repositorio con la API REST de GitHub.
type GitHub struct {
	// pictureIssue, o pictureHTML si no es un issue, y signed son de aquello cuyas imágenes se copian (imagenes_github.go).
	pictureIssue int
	pictureHTML  func(context.Context) ([]string, error)
	signed       map[string]string
	// feed es la lista de comentarios del repositorio de esta importación; nil fuera de ella.
	feed *commentFeed
	// pictures son las imágenes que se están bajando por delante.
	pictures *early

	*Core
	repo Repo
}

// NewGitHub crea el cliente de una importación. El token puede ir vacío.
func NewGitHub(token string, repo Repo) *GitHub {
	return &GitHub{repo: repo, Core: newCore("GitHub", DefaultGitHubBase, token, spec{
		headers: func(h http.Header, token string) {
			h.Set("Accept", "application/vnd.github+json")
			h.Set("X-GitHub-Api-Version", "2022-11-28")
			if token != "" {
				h.Set("Authorization", "Bearer "+token)
			}
		},
		limits: func(h http.Header) Limit {
			// La búsqueda y GraphQL tienen su propio cupo (X-RateLimit-Resource: search, graphql): no cuentan contra el de las
			// peticiones normales. El de GraphQL lo mira quien lo pide (graphql.go).
			resource := h.Get("X-RateLimit-Resource")
			l := Limit{Remaining: -1, Ignore: resource == "search" || resource == "graphql"}
			if v, err := strconv.Atoi(h.Get("X-RateLimit-Remaining")); err == nil {
				l.Remaining = v
			}
			if v, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
				l.Reset = time.Unix(v, 0)
			}
			return l
		},
		notFound:  errGitHubNotFound,
		auth:      errGitHubAuth,
		scope:     errGitHubScope,
		anonymous: textos.IssuesIImpSin60,
		perMinute: ghPerMinute,
	})}
}

// Origin implementa Provider.
func (g *GitHub) Origin() Origin {
	repo := g.repo
	return Origin{
		Kind: KindGitHub, Name: "GitHub", Repo: repo.Full(), Source: repo.Source(), Label: "github.com/" + repo.Full(),
		UserURL:  func(login string) string { return "https://github.com/" + url.PathEscape(login) },
		IssueURL: func(n int) string { return "https://github.com/" + repo.Full() + "/issues/" + strconv.Itoa(n) },
	}
}

type ghUser struct {
	Login string `json:"login"`
}

type ghLabel struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// ghType es el tipo de issue de la organización de GitHub: viene dentro de cada issue.
type ghType struct {
	Name string `json:"name"`
}

type ghMilestone struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	State       string     `json:"state"`
	DueOn       *time.Time `json:"due_on"`
	CreatedAt   time.Time  `json:"created_at"`
	ClosedAt    *time.Time `json:"closed_at"`
}

// ghIssue es un issue (o un pull request: lleva PullRequest) de GitHub.
type ghIssue struct {
	Number      int              `json:"number"`
	Title       string           `json:"title"`
	Body        string           `json:"body"`
	State       string           `json:"state"`
	StateReason string           `json:"state_reason"`
	HTMLURL     string           `json:"html_url"`
	User        *ghUser          `json:"user"`
	ClosedBy    *ghUser          `json:"closed_by"`
	Labels      Bounded[ghLabel] `json:"labels"`
	Milestone   *ghMilestone     `json:"milestone"`
	Type        *ghType          `json:"type"`
	Assignees   Bounded[ghUser]  `json:"assignees"`
	Comments    int              `json:"comments"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
	ClosedAt    *time.Time       `json:"closed_at"`
	PullRequest *struct{}        `json:"pull_request"`
	Reactions   ghReactions      `json:"reactions"`
	// Los resúmenes dicen si merece la pena pedir sus sub-issues y lo que lo bloquea.
	SubIssues *struct {
		Total int `json:"total"`
	} `json:"sub_issues_summary"`
	Dependencies *struct {
		BlockedBy int `json:"total_blocked_by"`
	} `json:"issue_dependencies_summary"`
	Locked     bool   `json:"locked"`
	LockReason string `json:"active_lock_reason"`
}

type ghComment struct {
	ID        int64       `json:"id"`
	Body      string      `json:"body"`
	HTMLURL   string      `json:"html_url"`
	User      *ghUser     `json:"user"`
	CreatedAt time.Time   `json:"created_at"`
	Reactions ghReactions `json:"reactions"`
}

// neutral es el comentario como lo dan su hilo y la lista del repositorio, con los mismos recortes.
func (c ghComment) neutral() Comment {
	return Comment{ID: c.ID, Body: Clip(c.Body, conv.MaxBody), URL: Clip(c.HTMLURL, maxURL), Author: Clip(ghLogin(c.User), maxName),
		CreatedAt: c.CreatedAt, Reactions: c.Reactions.neutral()}
}

// ghLockReasons traduce el motivo del bloqueo de GitHub; el que no está queda sin motivo.
var ghLockReasons = map[string]string{"off-topic": "fuera-de-tema", "too heated": "acalorado", "resolved": "resuelto", "spam": "ruido"}

func ghLogin(u *ghUser) string {
	if u == nil {
		return ""
	}
	return u.Login
}

func (g *GitHub) neutral(i ghIssue) Issue {
	out := Issue{
		Number: i.Number, Title: i.Title, Body: i.Body, Open: i.State != "closed", URL: i.HTMLURL, Author: ghLogin(i.User),
		Comments: i.Comments, CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt, ClosedAt: i.ClosedAt, Skipped: i.PullRequest != nil,
		Reactions: i.Reactions.neutral(),
	}
	if !out.Open {
		out.Reason = issues.Resolved
		// Un duplicado entra como «no se hará»; de cuál es se pregunta aparte (github_duplicados.go).
		out.rel.duplicate = i.StateReason == "duplicate"
		if i.StateReason == "not_planned" || i.StateReason == "duplicate" {
			out.Reason = issues.NotPlanned
		}
		out.ClosedBy = ghLogin(i.ClosedBy)
	}
	labels, moreLabels := capped(i.Labels)
	assignees, moreAssignees := capped(i.Assignees)
	out.over = moreLabels || moreAssignees
	for _, l := range labels {
		out.Labels = append(out.Labels, issues.ImportLabel{Name: l.Name, Color: l.Color, Description: l.Description})
	}
	if m := i.Milestone; m != nil && m.Title != "" {
		out.Milestone = &issues.ImportMilestone{Title: m.Title, Description: m.Description, Due: m.DueOn, Closed: m.State == "closed", CreatedAt: m.CreatedAt, ClosedAt: m.ClosedAt}
	}
	for _, a := range assignees {
		out.Assignees = append(out.Assignees, a.Login)
	}
	if i.Type != nil {
		out.Type = i.Type.Name
	}
	if i.Locked {
		out.Locked, out.LockReason = true, ghLockReasons[i.LockReason]
	}
	out.rel.children = i.SubIssues != nil && i.SubIssues.Total > 0
	out.rel.blockers = i.Dependencies != nil && i.Dependencies.BlockedBy > 0
	return out
}

func (g *GitHub) path(rest string, q url.Values) string {
	u := g.Base + "/repos/" + url.PathEscape(g.repo.Owner) + "/" + url.PathEscape(g.repo.Name) + rest
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// Check lee el repositorio: comprueba que existe y que se puede leer.
func (g *GitHub) Check(ctx context.Context) error {
	var out struct {
		FullName string `json:"full_name"`
	}
	_, err := g.get(ctx, g.path("", nil), &out)
	return err
}

// Count cuenta los issues (sin pull requests) con la búsqueda de GitHub, solo para mostrar el avance. Si la búsqueda
// falla o se queda sin cupo devuelve 0: el avance se muestra sin total.
func (g *GitHub) Count(ctx context.Context, includeClosed bool) int {
	q := "repo:" + g.repo.Full() + " is:issue"
	if !includeClosed {
		q += " is:open"
	}
	v := url.Values{"q": {q}, "per_page": {"1"}}
	var out struct {
		Total int `json:"total_count"`
	}
	if _, err := g.get(ctx, g.Base+"/search/issues?"+v.Encode(), &out); err != nil {
		return 0
	}
	return out.Total
}

var linkRE = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?next"?`)

// nextLink saca la dirección de la página siguiente de la cabecera Link.
func nextLink(values []string) string {
	for _, v := range values {
		if m := linkRE.FindStringSubmatch(v); m != nil {
			return m[1]
		}
	}
	return ""
}

// each recorre las páginas de una lista hasta que no haya siguiente o se llegue a `pages`.
func (g *GitHub) each(ctx context.Context, next string, pages int, fn func(json.RawMessage) error) error {
	for spent, skips := 0, 0; next != ""; {
		if spent >= pages*perPage {
			return limited(say1(textos.IssuesIImpGhLista, pages*perPage))
		}
		u, err := url.Parse(next)
		if err != nil {
			return g.unreadable(err)
		}
		q := u.Query()
		h, err := g.list(ctx, next, fn)
		if errors.Is(err, errPageSize) && smaller(q) {
			u.RawQuery = q.Encode()
			next = u.String()
			continue
		}
		if errors.Is(err, errPageSize) && skips < maxSkips && skip(q) {
			g.skipped()
			skips, spent = skips+1, spent+1
			u.RawQuery = q.Encode()
			next = u.String()
			continue
		}
		if err != nil {
			return err
		}
		skips = 0
		spent += asked(q)
		next = nextLink(h.Values("Link"))
		if err := pageEnd(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Issues implementa Provider. Los pull requests, que GitHub mezcla con los issues, se entregan con Skipped.
func (g *GitHub) Issues(ctx context.Context, includeClosed bool, fn func(Issue) error) error {
	state := "open"
	if includeClosed {
		state = "all"
	}
	first := g.path("/issues", url.Values{"state": {state}, "sort": {"created"}, "direction": {"asc"}, "per_page": {"100"}})
	g.feed = newCommentFeed()
	g.startAhead(ctx)
	// La página siguiente de la lista de issues se pide mientras se escribe la anterior.
	return g.each(context.WithValue(ctx, chainKey{}, true), first, g.Max.Pages, func(raw json.RawMessage) error {
		var i ghIssue
		if err := json.Unmarshal(raw, &i); err != nil {
			return g.unreadable(err)
		}
		n := g.neutral(i)
		g.feed.seen(n)
		return fn(n)
	})
}

// Comments implementa Provider. Si puede, los saca de la lista de todo el repositorio (github_comentarios.go).
func (g *GitHub) Comments(ctx context.Context, i Issue) ([]Comment, error) {
	if list, ok, err := g.fromFeed(ctx, i); ok || err != nil {
		return list, err
	}
	t := thread{max: g.Max}
	err := g.each(ctx, g.threadURL(i.Number, "/comments"), g.Max.ThreadPages, func(raw json.RawMessage) error {
		var c ghComment
		if err := json.Unmarshal(raw, &c); err != nil {
			return g.unreadable(err)
		}
		return t.add(c.neutral())
	})
	return t.all, err
}
