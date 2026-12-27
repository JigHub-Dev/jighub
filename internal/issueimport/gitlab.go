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
	"sync/atomic"
	"time"

	"jighub/internal/issues"
	"jighub/internal/textos"
)

// DefaultGitLabServer es el GitLab público. Una instalación propia se indica con otro servidor.
const DefaultGitLabServer = "https://gitlab.com"

var (
	errGitLabRepo     = newErr(ErrRepoName, textos.IssuesIImpGlRepo.T)
	errGitLabServer   = newErr(ErrServer, textos.IssuesIImpGlServidor.T)
	errGitLabNotFound = newErr(ErrNotFound, textos.IssuesIImpGlNoEncontrado.T)
	errGitLabAuth     = newErr(ErrAuth, textos.IssuesIImpGlToken.T)
	errGitLabNoIssues = newErr(ErrNotFound, textos.IssuesIImpGlSinIssues.T)
)

// GitLabProject identifica un proyecto de GitLab: el servidor y la ruta completa (grupo/subgrupo/proyecto).
type GitLabProject struct {
	Server string // https://gitlab.com, sin barra final
	Path   string
}

var glSegmentRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// ParseGitLabServer valida el servidor: vacío es gitlab.com; una dirección sin esquema se toma como https; http solo
// vale para localhost. Devuelve la dirección normalizada, sin barra final.
func ParseGitLabServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return DefaultGitLabServer, nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return "", errGitLabServer
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopback(u.Hostname()) {
			return "", errGitLabServer
		}
	default:
		return "", errGitLabServer
	}
	out := u.Scheme + "://" + strings.ToLower(u.Host)
	if prefix := strings.Trim(u.EscapedPath(), "/"); prefix != "" { // una instalación bajo una subruta
		segs := strings.Split(prefix, "/")
		if len(segs) > maxGiteaPrefix {
			return "", errGitLabServer
		}
		for _, seg := range segs {
			if !glSegmentRE.MatchString(seg) || strings.Contains(seg, "..") {
				return "", errGitLabServer
			}
		}
		out += "/" + prefix
	}
	return out, nil
}

// underGitLab dice, para la dirección completa de un proyecto, qué queda de su ruta si cuelga de la subruta del servidor escrito
// aparte, o si trae la marca «//» con la que Ref separa la subruta del proyecto.
func underGitLab(server string, u *url.URL) (srv, rest string, ok bool) {
	if strings.TrimSpace(server) != "" {
		if srv, err := ParseGitLabServer(server); err == nil {
			if su, err := url.Parse(srv); err == nil && su.Path != "" && su.Scheme == u.Scheme && strings.EqualFold(su.Host, u.Host) {
				if rest, ok := strings.CutPrefix(u.Path, su.Path+"/"); ok {
					return srv, rest, true
				}
			}
		}
	}
	if i := strings.Index(u.Path, "//"); i > 0 {
		return u.Scheme + "://" + u.Host + u.Path[:i], u.Path[i+2:], true
	}
	return "", "", false
}

// Ref es la dirección que, leída sola por ParseGitLab, vuelve a dar este mismo proyecto. Las rutas de GitLab tienen la
// profundidad que quieran, así que con una subruta «//» dice dónde acaba el servidor.
func (p GitLabProject) Ref() string {
	if u, err := url.Parse(p.Server); err == nil && u.Path != "" {
		return p.Server + "//" + p.Path
	}
	return p.Server + "/" + p.Path
}

// ParseGitLab entiende `grupo/proyecto`, `grupo/subgrupo/proyecto`, `gitlab.com/grupo/proyecto` y la URL completa del
// proyecto (con o sin `.git`) o de una de sus páginas (`/-/issues?state=opened`: los filtros se descartan). Si se pega la URL
// completa, su servidor manda sobre el campo servidor. Una dirección con usuario o con un token no se admite.
func ParseGitLab(server, repo string) (GitLabProject, error) {
	repo = strings.TrimSpace(repo)
	if strings.HasPrefix(repo, "https://") || strings.HasPrefix(repo, "http://") {
		u, err := url.Parse(repo)
		if err != nil || u.Host == "" || u.User != nil || !pageFilters(u) {
			return GitLabProject{}, errGitLabRepo
		}
		if srv, rest, ok := underGitLab(server, u); ok {
			server, repo = srv, rest
		} else {
			server, repo = u.Scheme+"://"+u.Host, u.Path
		}
	}
	srv, err := ParseGitLabServer(server)
	if err != nil {
		return GitLabProject{}, err
	}
	if su, _ := url.Parse(srv); su != nil && strings.HasPrefix(strings.ToLower(repo), su.Host+"/") {
		repo = repo[len(su.Host)+1:]
	}
	if i := strings.Index(repo, "/-/"); i >= 0 {
		repo = repo[:i]
	}
	repo = strings.Trim(repo, "/")
	repo = strings.TrimSuffix(repo, ".git")
	segs := strings.Split(repo, "/")
	if len(segs) < 2 || len(segs) > 20 || len(repo) > 150 {
		return GitLabProject{}, errGitLabRepo
	}
	for _, s := range segs {
		if !glSegmentRE.MatchString(s) || strings.Contains(s, "..") || strings.HasSuffix(s, ".git") || strings.HasSuffix(s, ".atom") {
			return GitLabProject{}, errGitLabRepo
		}
	}
	return GitLabProject{Server: srv, Path: repo}, nil
}

// pageFilters admite consulta y fragmento solo en una página del proyecto (`/-/…`), que es lo que se copia de la barra del
// navegador; nunca si la consulta lleva un token.
func pageFilters(u *url.URL) bool {
	if u.RawQuery == "" && u.Fragment == "" {
		return true
	}
	if !strings.Contains(u.Path, "/-/") || strings.Contains(strings.ToLower(u.RawQuery+u.Fragment), "token") {
		return false
	}
	return true
}

func (p GitLabProject) host() string {
	return strings.TrimPrefix(strings.TrimPrefix(p.Server, "https://"), "http://")
}

// Source es la clave del origen que se guarda en issue_imports: servidor y ruta, en minúsculas y sin esquema.
func (p GitLabProject) Source() string { return strings.ToLower(p.host() + "/" + p.Path) }

// GitLab lee los issues de un proyecto con la API v4 de GitLab.
type GitLab struct {
	*Core
	project GitLabProject
	// awardsClosed: el origen no deja leer las reacciones (reactions.go).
	awardsClosed bool
	// projectID es el número del proyecto en el origen, que llevan algunos enlaces de sus archivos (imagenes.go).
	projectID atomic.Int64
	// visibility es quién lee el proyecto, para saber si sus archivos se pueden pedir sin credencial (adjuntos.go).
	visibility atomic.Int32
}

// NewGitLab crea el cliente de una importación. El token puede ir vacío. Solo viaja al servidor del proyecto.
func NewGitLab(token string, p GitLabProject) *GitLab {
	g := &GitLab{project: p, Core: newCore("GitLab", p.Server+"/api/v4", token, spec{
		headers: func(h http.Header, token string) {
			h.Set("Accept", "application/json")
			if token != "" {
				h.Set("PRIVATE-TOKEN", token)
			}
		},
		limits: func(h http.Header) Limit {
			l := Limit{Remaining: -1}
			if v, err := strconv.Atoi(h.Get("RateLimit-Remaining")); err == nil {
				l.Remaining = v
			}
			if v, err := strconv.ParseInt(h.Get("RateLimit-Reset"), 10, 64); err == nil {
				l.Reset = time.Unix(v, 0)
			}
			return l
		},
		notFound:  errGitLabNotFound,
		auth:      errGitLabAuth,
		forbidden: true,
		anonymous: textos.IssuesIImpLimiteSinToken,
	})}
	// Bajo una subruta, una redirección solo se sigue dentro de ella: al lado, en la misma máquina, puede haber otra cosa que
	// recibiría el token.
	if root, err := url.Parse(p.Server); err == nil && root.Path != "" {
		same := g.HTTP.CheckRedirect
		g.HTTP.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if err := same(req, via); err != nil {
				return err
			}
			if !strings.HasPrefix(req.URL.Path, root.Path+"/") || strings.Contains(req.URL.Path, "/../") {
				return http.ErrUseLastResponse
			}
			return nil
		}
	}
	return g
}

// Origin implementa Provider.
func (g *GitLab) Origin() Origin {
	p := g.project
	return Origin{
		Kind: KindGitLab, Name: "GitLab", Repo: p.Path, Server: p.Server, Source: p.Source(), Label: p.host() + "/" + p.Path,
		UserURL:  func(login string) string { return p.Server + "/" + url.PathEscape(login) },
		IssueURL: func(n int) string { return p.Server + "/" + p.Path + "/-/issues/" + strconv.Itoa(n) },
	}
}

type glUser struct {
	Username string `json:"username"`
}

// glLabel es una etiqueta: con `with_labels_details` llega como objeto, y sin él, como texto.
type glLabel struct {
	Name, Color, Description string
}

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

type glMilestone struct {
	Title       string    `json:"title"`
	Description string    `json:"description"`
	State       string    `json:"state"` // active | closed
	DueDate     string    `json:"due_date"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type glIssue struct {
	IID            int              `json:"iid"`
	ProjectID      int64            `json:"project_id"`
	Title          string           `json:"title"`
	Description    string           `json:"description"`
	Weight         *int             `json:"weight"`            // solo en los planes de pago
	Locked         bool             `json:"discussion_locked"` // puede venir null
	State          string           `json:"state"`             // opened | closed
	WebURL         string           `json:"web_url"`
	Author         *glUser          `json:"author"`
	ClosedBy       *glUser          `json:"closed_by"`
	Labels         Bounded[glLabel] `json:"labels"`
	Milestone      *glMilestone     `json:"milestone"`
	DueDate        string           `json:"due_date"`
	IssueType      string           `json:"issue_type"` // issue | incident | test_case | task
	Assignees      Bounded[glUser]  `json:"assignees"`
	UserNotesCount int              `json:"user_notes_count"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
	ClosedAt       *time.Time       `json:"closed_at"`
	Confidential   bool             `json:"confidential"`
	Upvotes        int              `json:"upvotes"`
	Downvotes      int              `json:"downvotes"`
	MovedToID      *int64           `json:"moved_to_id"`
	DuplicatedToID *int64           `json:"duplicated_to_id"`
}

type glNote struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	Author    *glUser   `json:"author"`
	CreatedAt time.Time `json:"created_at"`
	System    bool      `json:"system"`
	Internal  bool      `json:"internal"`
	// GitLab da los dos nombres.
	Confidential bool `json:"confidential"`
}

func glLogin(u *glUser) string {
	if u == nil {
		return ""
	}
	return u.Username
}

var shortHexRE = regexp.MustCompile(`^#?([0-9a-fA-F])([0-9a-fA-F])([0-9a-fA-F])$`)

// glColor deja el color de una etiqueta como seis cifras hexadecimales sin `#` (GitLab da `#d73a4a` o `#fff`).
func glColor(c string) string {
	c = strings.TrimSpace(c)
	if m := shortHexRE.FindStringSubmatch(c); m != nil {
		return strings.ToLower(m[1] + m[1] + m[2] + m[2] + m[3] + m[3])
	}
	return strings.ToLower(strings.TrimPrefix(c, "#"))
}

// glType es el nombre del tipo de un issue de GitLab. «issue» es el de siempre: aquí es no tener tipo.
func glType(s string) string {
	switch s {
	case "", "issue":
		return ""
	case "incident":
		return "Incident"
	case "task":
		return "Task"
	case "test_case":
		return "Test case"
	}
	return Clip(s, maxName)
}

func (g *GitLab) neutral(i glIssue) Issue {
	g.projectID.Store(i.ProjectID)
	out := Issue{
		Number: i.IID, Title: i.Title, Body: g.project.Links(i.Description), Open: i.State != "closed", URL: i.WebURL, Author: glLogin(i.Author),
		Comments: i.UserNotesCount, CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt, ClosedAt: i.ClosedAt, Skipped: i.Confidential,
		Type: glType(i.IssueType), Due: i.DueDate, rel: linkHint{project: i.ProjectID, duplicate: i.DuplicatedToID != nil}, Locked: i.Locked,
	}
	if w := i.Weight; w != nil && *w >= 0 && *w <= issues.MaxEstimate {
		points := int32(*w)
		out.Estimate = &points
	}
	out.Reactions = out.Reactions.set("+1", i.Upvotes).set("-1", i.Downvotes)
	if !out.Open {
		out.Reason = issues.Resolved
		// Trasladado a otro proyecto o duplicado de otro issue: aquí no se hará.
		if i.MovedToID != nil || i.DuplicatedToID != nil {
			out.Reason = issues.NotPlanned
		}
		out.ClosedBy = glLogin(i.ClosedBy)
	}
	labels, moreLabels := capped(i.Labels)
	assignees, moreAssignees := capped(i.Assignees)
	out.over = moreLabels || moreAssignees
	for _, l := range labels {
		out.Labels = append(out.Labels, issues.ImportLabel{Name: l.Name, Color: glColor(l.Color), Description: l.Description})
	}
	if m := i.Milestone; m != nil && m.Title != "" {
		im := &issues.ImportMilestone{Title: m.Title, Description: g.project.Links(m.Description), Closed: m.State == "closed", CreatedAt: m.CreatedAt}
		// GitLab no dice cuándo se cerró un hito: su último cambio es lo más cercano, y no la hora de importarlo.
		if im.Closed && !m.UpdatedAt.IsZero() {
			im.ClosedAt = &m.UpdatedAt
		}
		if d, err := time.Parse("2006-01-02", m.DueDate); err == nil {
			im.Due = &d
		}
		out.Milestone = im
	}
	for _, a := range assignees {
		out.Assignees = append(out.Assignees, a.Username)
	}
	return out
}

func (g *GitLab) projectPath(rest string, q url.Values) string {
	u := g.Base + "/projects/" + url.PathEscape(g.project.Path) + rest
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// Check lee el proyecto: comprueba que existe, que se puede leer y que tiene los issues activados.
func (g *GitLab) Check(ctx context.Context) error {
	var out struct {
		IssuesEnabled *bool  `json:"issues_enabled"`
		Visibility    string `json:"visibility"`
	}
	if _, err := g.get(ctx, g.projectPath("", nil), &out); err != nil {
		return err
	}
	g.seeVisibility(out.Visibility)
	if out.IssuesEnabled != nil && !*out.IssuesEnabled {
		return errGitLabNoIssues
	}
	return nil
}

// Count cuenta los issues con las estadísticas del proyecto, solo para mostrar el avance. Si fallan devuelve 0: el avance
// se muestra sin total.
func (g *GitLab) Count(ctx context.Context, includeClosed bool) int {
	var out struct {
		Statistics struct {
			Counts struct {
				All    int `json:"all"`
				Opened int `json:"opened"`
			} `json:"counts"`
		} `json:"statistics"`
	}
	if _, err := g.get(ctx, g.projectPath("/issues_statistics", nil), &out); err != nil {
		return 0
	}
	if includeClosed {
		return out.Statistics.Counts.All
	}
	return out.Statistics.Counts.Opened
}

// pages recorre como mucho `max` páginas de cien elementos de una lista: pide page=1, 2… mientras la cabecera X-Next-Page diga cuál sigue. Si la respuesta no trae
// X-Next-Page (paginación por cursor, «keyset») usa la consulta de la cabecera Link con rel="next", pero nunca su servidor: la Link lleva
// la dirección pública, que puede no ser la de esta conexión.
func (g *GitLab) pages(ctx context.Context, rest string, q url.Values, max int, each func(raw json.RawMessage) error) error {
	page := 1
	q.Set("page", strconv.Itoa(page))
	for spent, skips := 0, 0; spent < max*perPage; {
		h, err := g.list(ctx, g.projectPath(rest, q), each)
		if errors.Is(err, errPageSize) && smaller(q) {
			if n, err := strconv.Atoi(q.Get("page")); err == nil {
				page = n
			}
			continue
		}
		if errors.Is(err, errPageSize) && skips < maxSkips && skip(q) {
			g.skipped()
			skips, spent = skips+1, spent+1
			page++
			continue
		}
		if err != nil {
			return err
		}
		skips = 0
		spent += asked(q)
		if err := pageEnd(ctx); err != nil {
			return err
		}
		if hv := h.Get("X-Next-Page"); hv != "" {
			next, err := strconv.Atoi(hv)
			if err != nil || next <= page {
				return nil
			}
			page = next
			q.Set("page", strconv.Itoa(page))
			continue
		}
		link := nextLink(h.Values("Link"))
		if link == "" {
			return nil
		}
		lu, err := url.Parse(link)
		if err != nil || lu.RawQuery == "" || lu.Query().Encode() == q.Encode() {
			return nil
		}
		q = lu.Query()
	}
	return limited(say1(textos.IssuesIImpGlLista, max*perPage))
}

// Issues implementa Provider. GitLab no mezcla merge requests con los issues; los confidenciales se entregan con Skipped:
// el proyecto de jighub puede tener más lectores que el de GitLab.
func (g *GitLab) Issues(ctx context.Context, includeClosed bool, fn func(Issue) error) error {
	state := "opened"
	if includeClosed {
		state = "all"
	}
	q := url.Values{"state": {state}, "order_by": {"created_at"}, "sort": {"asc"}, "per_page": {"100"}, "with_labels_details": {"true"}}
	return g.pages(ctx, "/issues", q, g.Max.Pages, func(raw json.RawMessage) error {
		var i glIssue
		if err := json.Unmarshal(raw, &i); err != nil {
			return g.unreadable(err)
		}
		return fn(g.neutral(i))
	})
}

// Comments implementa Provider. Se omiten las notas del sistema («cambió la etiqueta», «cerró») y las internas.
func (g *GitLab) Comments(ctx context.Context, i Issue) ([]Comment, error) {
	t := thread{max: g.Max}
	q := url.Values{"order_by": {"created_at"}, "sort": {"asc"}, "per_page": {"100"}}
	err := g.pages(ctx, "/issues/"+strconv.Itoa(i.Number)+"/notes", q, g.Max.ThreadPages, func(raw json.RawMessage) error {
		var n glNote
		if err := json.Unmarshal(raw, &n); err != nil {
			return g.unreadable(err)
		}
		if n.System || n.Internal || n.Confidential {
			return nil
		}
		link := ""
		if i.URL != "" {
			link = i.URL + "#note_" + strconv.FormatInt(n.ID, 10)
		}
		return t.add(Comment{ID: n.ID, Body: g.project.Links(n.Body), URL: link, Author: glLogin(n.Author), CreatedAt: n.CreatedAt})
	})
	if !g.Authenticated() && errors.Is(err, ErrAuth) { // gitlab.com da los issues sin token, pero no sus notas
		return nil, nil
	}
	return t.all, err
}
