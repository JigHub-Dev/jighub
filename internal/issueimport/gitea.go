package issueimport

// Gitea y Forgejo (Codeberg es un Forgejo) comparten la API REST v1. Siempre es una instalación cuya dirección escribe la
// persona: solo https, sin servidor por omisión (el token no puede acabar en una máquina que nadie escribió) y con la misma
// capa HTTP que GitHub y GitLab. La instalación puede estar bajo una subruta (https://empresa.com/gitea): entonces todo lo
// que se pide, también tras una redirección, se queda bajo ese prefijo. Las direcciones que se guardan se arman aquí; las que
// manda el origen no se usan, y la paginación nunca sigue la dirección de la cabecera Link, solo sus números.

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

	"jighub/internal/issues"
	"jighub/internal/netguard"
)

// KindGitea es el origen Gitea o Forgejo.
const KindGitea = "gitea"

const giteaName = "Gitea/Forgejo"

// giteaPage es lo que se pide por página: el máximo que Gitea y Forgejo admiten de fábrica.
const giteaPage = 50

var (
	errGiteaRepo     = newErr(ErrRepoName, "escribe la dirección completa del repositorio, como https://codeberg.org/dueño/repo, o dueño/repo y aparte el servidor")
	errGiteaServer   = newErr(ErrServer, "escribe el servidor de Gitea o Forgejo como una dirección https, por ejemplo https://codeberg.org o, si está bajo una subruta, https://empresa.com/gitea")
	errGiteaNotFound = newErr(ErrNotFound, "Gitea/Forgejo no encontró ese repositorio. Si es privado, hace falta un token con permiso de lectura")
	errGiteaAuth     = newErr(ErrAuth, "Gitea/Forgejo rechazó el token: revisa que sea válido y que pueda leer repositorios, issues, organizaciones y usuarios")
	errGiteaNoIssues = newErr(ErrNotFound, "ese repositorio tiene los issues desactivados o los lleva en otro sitio")
	errGiteaAccount  = newErr(ErrRepoName, "Escribe la cuenta u organización de Gitea o Forgejo, como https://codeberg.org/mi-equipo, o su nombre y aparte el servidor.")
)

// GiteaProject identifica un repositorio (o una cuenta) de una instalación.
type GiteaProject struct {
	Server string // https://codeberg.org o https://empresa.com/gitea, sin barra final
	Path   string // dueño/repo; en una cuenta, su nombre
}

func (p GiteaProject) host() string { return strings.TrimPrefix(p.Server, "https://") }

// Source es la clave del origen que se guarda en las tablas de importación, en minúsculas y sin esquema.
func (p GiteaProject) Source() string { return strings.ToLower(p.host() + "/" + p.Path) }

// URL es la página del repositorio.
func (p GiteaProject) URL() string { return p.Server + "/" + p.Path }

// Ref es la dirección que, leída sola por ParseGitea, vuelve a dar este mismo proyecto: con una subruta, un repositorio que se
// llame como una página («wiki», «issues»…) solo se distingue con «.git».
func (p GiteaProject) Ref() string {
	if q, err := ParseGitea("", p.URL()); err == nil && q == p {
		return p.URL()
	}
	return p.URL() + ".git"
}

// maxGiteaPrefix son los tramos que admite la subruta de una instalación.
const maxGiteaPrefix = 4

// ParseGiteaServer valida el servidor: solo https, con o sin subruta; una dirección sin esquema se toma como https. La subruta
// no admite «..», «.», tramos vacíos ni caracteres escapados.
func ParseGiteaServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errGiteaServer
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
		u.RawPath != "" || len(u.Host) > 90 {
		return "", errGiteaServer
	}
	out := "https://" + strings.ToLower(u.Host)
	if prefix := strings.Trim(u.Path, "/"); prefix != "" {
		segs := strings.Split(prefix, "/")
		if len(segs) > maxGiteaPrefix {
			return "", errGiteaServer
		}
		for _, seg := range segs {
			if !validGiteaName(seg) {
				return "", errGiteaServer
			}
		}
		out += "/" + prefix
	}
	return out, nil
}

// giteaPageName son las páginas de un repositorio cuya dirección se suele copiar de la barra del navegador.
func giteaPageName(s string) bool {
	switch s {
	case "issues", "pulls", "releases", "wiki", "src", "milestones", "labels", "commit", "commits", "branches", "tags", "compare":
		return true
	}
	return false
}

func validGiteaName(s string) bool { return nameRE.MatchString(s) && s != "." && s != ".." }

// underServer dice, para una dirección completa, qué queda de su ruta dentro del servidor escrito aparte (misma máquina y
// misma subruta). Sin servidor, o si no es de él, false.
func underServer(server string, u *url.URL) (srv, rest string, ok bool) {
	if strings.TrimSpace(server) == "" {
		return "", "", false
	}
	srv, err := ParseGiteaServer(server)
	if err != nil {
		return "", "", false
	}
	su, err := url.Parse(srv)
	if err != nil || !strings.EqualFold(su.Host, u.Host) {
		return "", "", false
	}
	rest, ok = strings.CutPrefix(u.Path+"/", su.Path+"/")
	return srv, strings.Trim(rest, "/"), ok
}

// ParseGitea entiende `https://servidor/dueño/repo` (con o sin `.git`), `servidor/dueño/repo` y, con el servidor aparte,
// `dueño/repo`; el servidor puede llevar subruta. Si se pega la dirección completa, manda sobre el campo servidor, que solo
// sirve entonces para decir dónde acaba la subruta. Sin él, lo que va delante de `dueño/repo` es la subruta.
func ParseGitea(server, repo string) (GiteaProject, error) {
	var none GiteaProject
	repo = strings.TrimSpace(repo)
	if !strings.Contains(repo, "://") && strings.TrimSpace(server) == "" {
		segs := strings.Split(strings.Trim(repo, "/"), "/")
		if len(segs) >= 3 && strings.Contains(segs[0], ".") && !giteaPageName(segs[2]) {
			repo = "https://" + strings.Trim(repo, "/")
		}
	}
	if strings.Contains(repo, "://") {
		u, err := url.Parse(repo)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
			return none, errGiteaRepo
		}
		if u.Scheme != "https" {
			return none, errGiteaServer
		}
		if srv, rest, ok := underServer(server, u); ok {
			return giteaRepo(srv, strings.Split(rest, "/"))
		}
		segs := strings.Split(strings.Trim(u.Path, "/"), "/")
		if !strings.HasSuffix(segs[len(segs)-1], ".git") {
			for i := 2; i < len(segs); i++ {
				if giteaPageName(segs[i]) {
					segs = segs[:i]
					break
				}
			}
		}
		if len(segs) < 2 {
			return none, errGiteaRepo
		}
		srv, err := ParseGiteaServer("https://" + u.Host + "/" + strings.Join(segs[:len(segs)-2], "/"))
		if err != nil {
			return none, err
		}
		return giteaRepo(srv, segs[len(segs)-2:])
	}
	srv, err := ParseGiteaServer(server)
	if err != nil {
		return none, err
	}
	repo = strings.Trim(repo, "/")
	if base := strings.TrimPrefix(srv, "https://"); strings.HasPrefix(strings.ToLower(repo), strings.ToLower(base)+"/") {
		repo = repo[len(base)+1:]
	}
	return giteaRepo(srv, strings.Split(repo, "/"))
}

func giteaRepo(srv string, segs []string) (GiteaProject, error) {
	var none GiteaProject
	if len(segs) > 2 && giteaPageName(segs[2]) {
		segs = segs[:2]
	}
	if len(segs) != 2 {
		return none, errGiteaRepo
	}
	name := strings.TrimSuffix(segs[1], ".git")
	if !validGiteaName(segs[0]) || !validGiteaName(name) {
		return none, errGiteaRepo
	}
	p := GiteaProject{Server: srv, Path: segs[0] + "/" + name}
	if len(p.Source()) > 200 { // lo que admite la columna del origen
		return none, errGiteaRepo
	}
	return p, nil
}

// ParseGiteaAccount entiende `https://servidor/cuenta`, `servidor/cuenta` y, con el servidor aparte, `cuenta`; el servidor
// puede llevar subruta. La dirección completa de una cuenta tiene que ser del servidor escrito, si se escribió.
func ParseGiteaAccount(server, account string) (GiteaProject, error) {
	var none GiteaProject
	account = strings.TrimSpace(account)
	if !strings.Contains(account, "://") && strings.TrimSpace(server) == "" {
		if first, _, ok := strings.Cut(strings.Trim(account, "/"), "/"); ok && strings.Contains(first, ".") {
			account = "https://" + strings.Trim(account, "/")
		}
	}
	srv := ""
	if strings.Contains(account, "://") {
		u, err := url.Parse(account)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
			return none, errGiteaAccount
		}
		if u.Scheme != "https" {
			return none, errGiteaServer
		}
		if strings.TrimSpace(server) != "" {
			if _, err := ParseGiteaServer(server); err != nil {
				return none, err
			}
			s, rest, ok := underServer(server, u)
			if !ok {
				return none, newErr(ErrServer, "La dirección de la cuenta no es de ese servidor.")
			}
			srv, account = s, rest
		} else {
			segs := strings.Split(strings.Trim(u.Path, "/"), "/")
			if srv, err = ParseGiteaServer("https://" + u.Host + "/" + strings.Join(segs[:len(segs)-1], "/")); err != nil {
				return none, err
			}
			account = segs[len(segs)-1]
		}
	} else {
		var err error
		if srv, err = ParseGiteaServer(server); err != nil {
			return none, err
		}
		account = strings.Trim(account, "/")
		if base := strings.TrimPrefix(srv, "https://"); strings.HasPrefix(strings.ToLower(account), strings.ToLower(base)+"/") {
			account = account[len(base)+1:]
		}
	}
	if !validGiteaName(account) {
		return none, errGiteaAccount
	}
	return GiteaProject{Server: srv, Path: account}, nil
}

// Gitea lee la API v1 de una instalación de Gitea o Forgejo.
type Gitea struct {
	*Core
	project GiteaProject
}

// NewGitea crea el cliente de una importación. El token puede ir vacío. Solo viaja al servidor del repositorio; como los
// demás, quien lo arma llama a BlockPrivate salvo que la instalación admita la red interna.
func NewGitea(token string, p GiteaProject) *Gitea {
	g := &Gitea{project: p, Core: newCore(giteaName, p.Server+giteaAPI, token, spec{
		headers: func(h http.Header, token string) {
			h.Set("Accept", "application/json")
			if token != "" {
				h.Set("Authorization", "token "+token)
			}
		},
		// Gitea y Forgejo no anuncian el cupo en cabeceras: solo el 429 con Retry-After, que ya lee la capa común.
		limits:    func(http.Header) Limit { return Limit{Remaining: -1} },
		notFound:  errGiteaNotFound,
		auth:      errGiteaAuth,
		forbidden: true,
		underBase: true,
		anonymous: "el límite de peticiones de ese servidor",
	})}
	// Una redirección solo se sigue dentro de la instalación que escribió la persona: la misma máquina no basta si va bajo una
	// subruta, porque al lado puede haber otra cosa que recibiría el token.
	same := netguard.Redirects(4)
	g.HTTP.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := same(req, via); err != nil {
			return err
		}
		root, err := url.Parse(strings.TrimSuffix(g.Base, giteaAPI))
		if err != nil || !under(req.URL, root) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return g
}

// giteaAPI es donde vive la API v1 dentro de la instalación.
const giteaAPI = "/api/v1"

// Project es el repositorio de origen.
func (g *Gitea) Project() GiteaProject { return g.project }

// Origin implementa Provider.
func (g *Gitea) Origin() Origin {
	p := g.project
	return Origin{
		Kind: KindGitea, Name: giteaName, Repo: p.Path, Server: p.Server, Source: p.Source(), Label: p.host() + "/" + p.Path,
		UserURL:  func(login string) string { return p.Server + "/" + url.PathEscape(login) },
		IssueURL: func(n int) string { return p.URL() + "/issues/" + strconv.Itoa(n) },
	}
}

func (g *Gitea) repoURL(rest string, q url.Values) string {
	owner, name, _ := strings.Cut(g.project.Path, "/")
	u := g.Base + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name) + rest
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// GetJSON lee una dirección de la API del repositorio (`rest` empieza por «/», o vacío para el repositorio mismo).
func (g *Gitea) GetJSON(ctx context.Context, rest string, q url.Values, out any) error {
	_, err := g.get(ctx, g.repoURL(rest, q), out)
	return err
}

// ---- paginación ----

var lastLinkRE = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?last"?`)

func giteaTotal(h http.Header) (int, bool) {
	n, err := strconv.Atoi(h.Get("X-Total-Count"))
	return n, err == nil && n >= 0
}

func giteaLimit(q url.Values) int {
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		return n
	}
	return giteaPage
}

// shrinkLimit y skipLimit son smaller y skip (topes.go) con el nombre que Gitea da al tamaño de página.
func shrinkLimit(q url.Values) bool {
	q.Set("per_page", q.Get("limit"))
	ok := smaller(q)
	q.Set("limit", q.Get("per_page"))
	q.Del("per_page")
	return ok
}

func skipLimit(q url.Values) bool {
	q.Set("per_page", q.Get("limit"))
	ok := skip(q)
	q.Del("per_page")
	return ok
}

// walk recorre una lista en el orden en que la da el origen. Sigue mientras la cabecera Link anuncie otra página o, si la
// lista no la manda (tags), mientras falte para el total: una página corta o vacía no es el final, porque Gitea filtra por
// permisos después de paginar.
func (g *Gitea) walk(ctx context.Context, address func(url.Values) string, q url.Values, max int, each func(json.RawMessage) error) error {
	q.Set("limit", strconv.Itoa(giteaPage))
	q.Set("page", "1")
	seen := 0
	for spent, skips := 0, 0; spent < max*perPage; {
		n := 0
		h, err := g.list(ctx, address(q), func(raw json.RawMessage) error { n++; return each(raw) })
		if errors.Is(err, errPageSize) && shrinkLimit(q) {
			continue
		}
		if errors.Is(err, errPageSize) && skips < maxSkips && skipLimit(q) {
			g.skipped()
			skips, spent = skips+1, spent+1
			continue
		}
		if err != nil {
			return err
		}
		skips = 0
		spent += giteaLimit(q)
		seen += n
		more := false
		if h.Get("Link") != "" {
			more = nextLink(h.Values("Link")) != ""
		} else if total, ok := giteaTotal(h); ok {
			more = n > 0 && seen < total
		}
		if !more {
			return nil
		}
		page, err := strconv.Atoi(q.Get("page"))
		if err != nil {
			return nil
		}
		q.Set("page", strconv.Itoa(page+1))
	}
	return limitf("una lista de Gitea/Forgejo pasa de %d elementos", max*perPage)
}

// Items recorre una lista paginada del repositorio y entrega cada elemento, todavía sin decodificar, a fn.
func (g *Gitea) Items(ctx context.Context, rest string, q url.Values, fn func(json.RawMessage) error) error {
	if q == nil {
		q = url.Values{}
	}
	return g.walk(ctx, func(q url.Values) string { return g.repoURL(rest, q) }, q, g.Max.Pages, fn)
}

// Unpaged lee una lista que Gitea entrega entera de una vez (los comentarios de un issue o de una reseña), con su propio
// tope de elementos; si algún servidor la paginase, sigue las páginas que anuncie.
func (g *Gitea) Unpaged(ctx context.Context, rest string, fn func(json.RawMessage) error) error {
	q := url.Values{}
	for page := 1; page <= g.Max.ThreadPages; page++ {
		if page > 1 {
			q.Set("page", strconv.Itoa(page))
		}
		h, err := g.listN(ctx, g.repoURL(rest, q), g.Max.Comments+1, fn)
		if err != nil {
			return err
		}
		if nextLink(h.Values("Link")) == "" {
			return nil
		}
	}
	return limitf("los comentarios pasan de %d páginas", g.Max.ThreadPages)
}

// ---- issues ----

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
	Color       string `json:"color"` // seis cifras sin «#»
	Description string `json:"description"`
}

type gtMilestone struct {
	Title       string     `json:"title"`
	Description string     `json:"description"`
	State       string     `json:"state"` // open | closed
	DueOn       *time.Time `json:"due_on"`
}

type gtIssue struct {
	Number    int              `json:"number"`
	Title     string           `json:"title"`
	Body      string           `json:"body"`
	State     string           `json:"state"` // open | closed
	User      *gtUser          `json:"user"`
	Labels    Bounded[gtLabel] `json:"labels"`
	Milestone *gtMilestone     `json:"milestone"`
	Assignees Bounded[gtUser]  `json:"assignees"`
	Comments  int              `json:"comments"`
	CreatedAt time.Time        `json:"created_at"`
	UpdatedAt time.Time        `json:"updated_at"`
	ClosedAt  *time.Time       `json:"closed_at"`
	PullReq   *struct{}        `json:"pull_request"`
}

func (g *Gitea) neutral(i gtIssue) Issue {
	out := Issue{
		Number: i.Number, Title: i.Title, Body: i.Body, Open: i.State != "closed", URL: g.project.URL() + "/issues/" + strconv.Itoa(i.Number),
		Author: gtLogin(i.User), Comments: i.Comments, CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt, ClosedAt: i.ClosedAt, Skipped: i.PullReq != nil,
	}
	if !out.Open {
		out.Reason = issues.Resolved
	}
	for _, l := range i.Labels {
		out.Labels = append(out.Labels, issues.ImportLabel{Name: l.Name, Color: glColor(l.Color), Description: l.Description})
	}
	if m := i.Milestone; m != nil && m.Title != "" {
		out.Milestone = &issues.ImportMilestone{Title: m.Title, Description: m.Description, Due: m.DueOn, Closed: m.State == "closed"}
	}
	for _, a := range i.Assignees {
		out.Assignees = append(out.Assignees, a.Login)
	}
	return out
}

type gtRepoIssues struct {
	HasIssues       *bool     `json:"has_issues"`
	ExternalTracker *struct{} `json:"external_tracker"`
}

// Check lee el repositorio: comprueba que existe, que se puede leer y que lleva sus issues aquí.
func (g *Gitea) Check(ctx context.Context) error {
	var r gtRepoIssues
	if err := g.GetJSON(ctx, "", nil, &r); err != nil {
		return err
	}
	if r.HasIssues != nil && !*r.HasIssues || r.ExternalTracker != nil {
		return errGiteaNoIssues
	}
	return nil
}

func issueQuery(includeClosed bool) url.Values {
	state := "open"
	if includeClosed {
		state = "all"
	}
	return url.Values{"type": {"issues"}, "state": {state}}
}

// Count cuenta los issues con la cabecera del total, solo para mostrar el avance. Si falla devuelve 0.
func (g *Gitea) Count(ctx context.Context, includeClosed bool) int {
	q := issueQuery(includeClosed)
	q.Set("limit", "1")
	var out []json.RawMessage
	h, err := g.get(ctx, g.repoURL("/issues", q), &out)
	if err != nil {
		return 0
	}
	n, _ := giteaTotal(h)
	return n
}

// Issues implementa Provider. Gitea solo lista del más nuevo al más antiguo (no admite ordenar), así que las páginas se
// recorren de la última a la primera y cada una al revés. Un issue abierto mientras tanto empuja a los demás a la página
// siguiente: si el total crece se retrocede, y los ya entregados no se repiten.
func (g *Gitea) Issues(ctx context.Context, includeClosed bool, fn func(Issue) error) error {
	q := issueQuery(includeClosed)
	q.Set("limit", strconv.Itoa(giteaPage))
	q.Set("page", "1")
	var buf []json.RawMessage
	fetch := func() (http.Header, error) {
		buf = buf[:0]
		return g.list(ctx, g.repoURL("/issues", q), func(raw json.RawMessage) error {
			buf = append(buf, raw)
			return nil
		})
	}
	// La primera página solo dice cuántas hay.
	var h http.Header
	var err error
	for {
		h, err = fetch()
		if errors.Is(err, errPageSize) && shrinkLimit(q) {
			continue
		}
		if errors.Is(err, errPageSize) { // ni uno solo cabe: se salta al recorrerlas; aquí solo faltan las cabeceras
			break
		}
		if err != nil {
			return err
		}
		break
	}
	total, known := 0, false
	if h != nil {
		total, known = giteaTotal(h)
	}
	limit := giteaLimit(q)
	last := 1
	switch {
	case h == nil:
		if n := g.Count(ctx, includeClosed); n > 0 {
			total, known = n, true
			last = (n + limit - 1) / limit
		}
	case lastLinkRE.MatchString(h.Get("Link")):
		u, perr := url.Parse(lastLinkRE.FindStringSubmatch(h.Get("Link"))[1])
		if perr != nil {
			return g.unreadable(perr)
		}
		if last, perr = strconv.Atoi(u.Query().Get("page")); perr != nil {
			return g.unreadable(perr)
		}
	case known:
		last = max((total+limit-1)/limit, 1)
	case nextLink(h.Values("Link")) != "":
		return g.unreadable(errors.New("la lista de issues no dice cuántas páginas tiene"))
	}
	most := g.Max.Pages * perPage
	if last > most/limit {
		return limitf("una lista de Gitea/Forgejo pasa de %d elementos", most)
	}
	seen := map[int]bool{}
	each := func(raw json.RawMessage) error {
		var i gtIssue
		if err := json.Unmarshal(raw, &i); err != nil {
			return g.unreadable(err)
		}
		if seen[i.Number] {
			return nil
		}
		seen[i.Number] = true
		return fn(g.neutral(i))
	}
	page := last
	for spent, skips := 0, 0; page >= 1; {
		if spent >= most {
			return limitf("una lista de Gitea/Forgejo pasa de %d elementos", most)
		}
		q.Set("page", strconv.Itoa(page))
		h, err := fetch()
		if errors.Is(err, errPageSize) {
			per := giteaLimit(q)
			if shrinkLimit(q) { // la misma franja, en trozos: se sigue por el último
				page *= per / giteaLimit(q)
				continue
			}
			if skips < maxSkips {
				g.skipped()
				skips, spent = skips+1, spent+1
				page--
				continue
			}
		}
		if err != nil {
			return err
		}
		skips = 0
		limit = giteaLimit(q)
		spent += limit
		if now, ok := giteaTotal(h); ok && known && now > total {
			page += (now - total + limit - 1) / limit
			total = now
			continue
		}
		for n := len(buf) - 1; n >= 0; n-- {
			if err := each(buf[n]); err != nil {
				return err
			}
		}
		page--
	}
	return nil
}

type gtComment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	User      *gtUser   `json:"user"`
	CreatedAt time.Time `json:"created_at"`
}

// Comments implementa Provider. Este camino solo da los comentarios de personas.
func (g *Gitea) Comments(ctx context.Context, i Issue) ([]Comment, error) {
	t := thread{max: g.Max}
	err := g.Unpaged(ctx, "/issues/"+strconv.Itoa(i.Number)+"/comments", func(raw json.RawMessage) error {
		var c gtComment
		if err := json.Unmarshal(raw, &c); err != nil {
			return g.unreadable(err)
		}
		link := g.project.URL() + "/issues/" + strconv.Itoa(i.Number) + "#issuecomment-" + strconv.FormatInt(c.ID, 10)
		return t.add(Comment{ID: c.ID, Body: c.Body, URL: link, Author: gtLogin(c.User), CreatedAt: c.CreatedAt})
	})
	return t.all, err
}

// ---- el repositorio y la cuenta ----

// GiteaRepo es lo que se lee de un repositorio.
type GiteaRepo struct {
	FullName        string    `json:"full_name"`
	Description     string    `json:"description"`
	Private         *bool     `json:"private"`
	Internal        bool      `json:"internal"`
	Empty           bool      `json:"empty"`
	Archived        bool      `json:"archived"`
	Fork            bool      `json:"fork"`
	Size            *int64    `json:"size"` // KiB
	HasIssues       *bool     `json:"has_issues"`
	HasWiki         *bool     `json:"has_wiki"`
	HasPulls        *bool     `json:"has_pull_requests"`
	HasReleases     *bool     `json:"has_releases"`
	HasWikiContents *bool     `json:"has_wiki_contents"` // solo Forgejo
	ExternalTracker *struct{} `json:"external_tracker"`
	ExternalWiki    *struct{} `json:"external_wiki"`
	Owner           *struct {
		Visibility string `json:"visibility"` // public | limited | private
	} `json:"owner"`
}

// Visibility es la que corresponde aquí según lo que declara el origen. Un repositorio no privado de una cuenta «limited»
// solo lo ven quienes entran en esa instalación: es interno. Ante cualquier duda, privado.
func (r GiteaRepo) Visibility() string {
	if r.Private == nil || *r.Private || r.Internal || r.Owner == nil {
		return "private"
	}
	switch r.Owner.Visibility {
	case "public":
		return "public"
	case "limited":
		return "internal"
	}
	return "private"
}

// Repository lee el repositorio del cliente.
func (g *Gitea) Repository(ctx context.Context) (GiteaRepo, error) {
	var r GiteaRepo
	err := g.GetJSON(ctx, "", nil, &r)
	return r, err
}

// Visibility lee la visibilidad que tiene ahora el repositorio. «Público» se confirma además sin token: una instalación que
// exige entrar para verlo todo sigue declarando sus repositorios como no privados.
func (g *Gitea) Visibility(ctx context.Context) (string, error) {
	r, err := g.Repository(ctx)
	if err != nil {
		return "private", err
	}
	v := r.Visibility()
	if v != "public" || !g.Authenticated() {
		return v, nil
	}
	anon := NewGitea("", g.project)
	anon.Base, anon.Now = g.Base, g.Now
	anon.HTTP = g.HTTP // la misma política de red
	seen, err := anon.Repository(ctx)
	switch {
	case errors.Is(err, ErrAuth), errors.Is(err, ErrNotFound):
		return "private", nil
	case err != nil:
		return "private", err
	}
	return seen.Visibility(), nil
}

// AccountRepos lista los repositorios de la cuenta u organización del cliente (ParseGiteaAccount). Con token salen también
// los privados a los que alcanza.
func (g *Gitea) AccountRepos(ctx context.Context) (out []AccountRepo, truncated bool, err error) {
	account := g.project.Path
	add := func(raw json.RawMessage) error {
		var r GiteaRepo
		if err := json.Unmarshal(raw, &r); err != nil {
			return g.unreadable(err)
		}
		owner, name, ok := strings.Cut(r.FullName, "/")
		if !ok || !strings.EqualFold(owner, account) || !validGiteaName(name) {
			return nil
		}
		if len(out) >= MaxAccountRepos {
			truncated = true
			return errEnough
		}
		a := AccountRepo{Path: r.FullName, Description: Clip(r.Description, 300), Size: -1, Visibility: r.Visibility(), Archived: r.Archived, Fork: r.Fork, Empty: r.Empty}
		if r.Size != nil && *r.Size >= 0 && *r.Size < 1<<50 {
			a.Size = *r.Size * 1024
		}
		out = append(out, a)
		return nil
	}
	list := func(rest string) error {
		out, truncated = nil, false
		err := g.walk(ctx, func(q url.Values) string { return g.Base + rest + "?" + q.Encode() }, url.Values{}, g.Max.Pages, add)
		if errors.Is(err, errEnough) {
			return nil
		}
		return err
	}
	esc := url.PathEscape(account)
	err = list("/orgs/" + esc + "/repos")
	// Un token sin permiso de organizaciones recibe 403 antes de saber que es una cuenta personal.
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrAuth) {
		first := err
		if err = list("/users/" + esc + "/repos"); errors.Is(err, ErrNotFound) {
			if err = errNoAccount; errors.Is(first, ErrAuth) {
				err = first
			}
		}
	}
	return out, truncated, err
}
