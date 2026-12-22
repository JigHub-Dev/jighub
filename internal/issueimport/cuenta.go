package issueimport

// Los repositorios de una cuenta u organización de origen (docs/diseno/traer-cuenta.md). Usa la misma capa HTTP que las
// importaciones: el token solo viaja en la cabecera a la API del origen y la paginación no sale de ella.

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// MaxAccountRepos es lo más que se lista de una cuenta; si hay más, se dice.
const MaxAccountRepos = 500

// AccountRepo es un repositorio de una cuenta u organización de origen.
type AccountRepo struct {
	Path        string // cuenta/repo, o grupo/subgrupo/proyecto
	Description string
	Size        int64  // bytes; -1 si el origen no lo dice
	Visibility  string // public | internal | private: ante cualquier duda, private
	Archived    bool
	Fork        bool
	Empty       bool
}

var (
	errEnough        = errors.New("basta")
	errNoAccount     = newErr(ErrNotFound, "No existe esa cuenta u organización, o el token no alcanza a verla.")
	errGitHubAccount = newErr(ErrRepoName, "Escribe la cuenta u organización de GitHub, por ejemplo github.com/mi-equipo.")
	errGitLabAccount = newErr(ErrRepoName, "Escribe el grupo o la cuenta de GitLab, por ejemplo mi-grupo o mi-grupo/subgrupo.")
)

// ParseGitHubAccount entiende `cuenta`, `github.com/cuenta` y la URL completa.
func ParseGitHubAccount(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	s = strings.TrimPrefix(s, "www.")
	s = strings.TrimPrefix(s, "github.com/")
	s = strings.TrimPrefix(s, "orgs/")
	s = strings.Trim(s, "/")
	if !ownerRE.MatchString(s) {
		return "", errGitHubAccount
	}
	return s, nil
}

// ParseGitLabAccount entiende el grupo (`grupo`, `grupo/subgrupo`) o su dirección completa. server vacío es el de la dirección
// y, si no la trae, gitlab.com. Devuelve el servidor normalizado y la ruta del grupo.
func ParseGitLabAccount(server, account string) (GitLabProject, error) {
	account = strings.TrimSpace(account)
	if strings.Contains(account, "://") {
		u, err := url.Parse(account)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return GitLabProject{}, errGitLabAccount
		}
		if strings.TrimSpace(server) == "" {
			server = u.Scheme + "://" + u.Host
		}
		srv, err := ParseGitLabServer(server)
		if err != nil {
			return GitLabProject{}, err
		}
		if su, err := url.Parse(srv); err != nil || !strings.EqualFold(su.Host, u.Host) {
			return GitLabProject{}, newErr(ErrServer, "La dirección del grupo no es de ese servidor.")
		}
		account = u.Path
	}
	srv, err := ParseGitLabServer(server)
	if err != nil {
		return GitLabProject{}, err
	}
	account = strings.Trim(strings.TrimPrefix(account, "gitlab.com/"), "/")
	account = strings.TrimPrefix(account, "groups/")
	if account == "" || len(account) > 300 || !validGitLabPath(account) {
		return GitLabProject{}, errGitLabAccount
	}
	return GitLabProject{Server: srv, Path: account}, nil
}

func validGitLabPath(p string) bool {
	segs := strings.Split(p, "/")
	if len(segs) > 21 {
		return false
	}
	for _, s := range segs {
		if !glSegmentRE.MatchString(s) || strings.Contains(s, "..") {
			return false
		}
	}
	return true
}

// ---- GitHub ----

type ghAccountRepo struct {
	FullName    string `json:"full_name"`
	Description string `json:"description"`
	Private     *bool  `json:"private"`
	Visibility  string `json:"visibility"`
	Size        *int64 `json:"size"` // KiB
	Archived    bool   `json:"archived"`
	Fork        bool   `json:"fork"`
}

// visibility solo dice público o interno cuando GitHub lo dice sin contradecirse.
func (r ghAccountRepo) visibility() string {
	switch {
	case r.Visibility == "public" && r.Private != nil && !*r.Private:
		return "public"
	case r.Visibility == "internal":
		return "internal"
	}
	return "private"
}

// Visibility lee la visibilidad que tiene ahora el repositorio del cliente.
func (g *GitHub) Visibility(ctx context.Context) (string, error) {
	var r ghAccountRepo
	if err := g.GetJSON(ctx, "", nil, &r); err != nil {
		return "private", err
	}
	return r.visibility(), nil
}

// AccountRepos lista los repositorios de una cuenta u organización. truncated dice que había más de MaxAccountRepos. El cliente
// se arma con NewGitHub(token, Repo{}).
func (g *GitHub) AccountRepos(ctx context.Context, account string) (out []AccountRepo, truncated bool, err error) {
	add := func(raw json.RawMessage) error {
		var r ghAccountRepo
		if err := json.Unmarshal(raw, &r); err != nil {
			return g.unreadable(err)
		}
		owner, name, ok := strings.Cut(r.FullName, "/")
		if !ok || !strings.EqualFold(owner, account) || !nameRE.MatchString(name) || name == "." || name == ".." {
			return nil
		}
		if len(out) >= MaxAccountRepos {
			truncated = true
			return errEnough
		}
		a := AccountRepo{Path: r.FullName, Description: Clip(r.Description, 300), Size: -1, Visibility: r.visibility(), Archived: r.Archived, Fork: r.Fork}
		if r.Size != nil && *r.Size >= 0 && *r.Size < 1<<50 {
			a.Size = *r.Size * 1024
		}
		out = append(out, a)
		return nil
	}
	list := func(rest string) error {
		out, truncated = nil, false
		if err := g.each(ctx, g.Base+rest, g.Max.Pages, add); err != nil && !errors.Is(err, errEnough) {
			return err
		}
		return nil
	}
	if g.Authenticated() {
		// Los privados de una cuenta personal solo salen preguntando por «mis» repositorios.
		var me struct {
			Login string `json:"login"`
		}
		_, merr := g.get(ctx, g.Base+"/user", &me)
		var rl *RateLimitError
		switch {
		case errors.Is(merr, ErrAuth), errors.As(merr, &rl):
			return nil, false, merr
		case merr == nil && strings.EqualFold(me.Login, account):
			err = list("/user/repos?affiliation=owner&per_page=100&sort=full_name")
			return out, truncated, err
		}
	}
	esc := url.PathEscape(account)
	err = list("/orgs/" + esc + "/repos?type=all&per_page=100&sort=full_name")
	if errors.Is(err, ErrNotFound) {
		err = list("/users/" + esc + "/repos?type=owner&per_page=100&sort=full_name")
	}
	if errors.Is(err, ErrNotFound) {
		err = errNoAccount
	}
	return out, truncated, err
}

// ---- GitLab ----

type glAccountProject struct {
	PathWithNamespace string `json:"path_with_namespace"`
	Description       string `json:"description"`
	Visibility        string `json:"visibility"`
	Archived          bool   `json:"archived"`
	EmptyRepo         bool   `json:"empty_repo"`
	ForkedFrom        *struct {
		ID int `json:"id"`
	} `json:"forked_from_project"`
	Statistics *struct {
		RepositorySize int64 `json:"repository_size"`
		WikiSize       int64 `json:"wiki_size"`
	} `json:"statistics"`
	RepositoryAccess    string `json:"repository_access_level"`
	IssuesAccess        string `json:"issues_access_level"`
	MergeRequestsAccess string `json:"merge_requests_access_level"`
	WikiAccess          string `json:"wiki_access_level"`
	ReleasesAccess      string `json:"releases_access_level"`
}

// visibility: un proyecto público o interno con algo de lo que se trae reservado a sus miembros cuenta como privado, porque en
// jighub quien ve el proyecto lo ve entero.
func (p glAccountProject) visibility() string {
	for _, level := range []string{p.RepositoryAccess, p.IssuesAccess, p.MergeRequestsAccess, p.WikiAccess, p.ReleasesAccess} {
		if level == "private" {
			return "private"
		}
	}
	if p.Visibility == "public" || p.Visibility == "internal" {
		return p.Visibility
	}
	return "private"
}

// Visibility lee la visibilidad que tiene ahora el proyecto del cliente.
func (g *GitLab) Visibility(ctx context.Context) (string, error) {
	var p glAccountProject
	if err := g.GetJSON(ctx, "", nil, &p); err != nil {
		return "private", err
	}
	return p.visibility(), nil
}

// AccountRepos lista los proyectos de un grupo (con sus subgrupos) o de una cuenta. El cliente se arma con NewGitLab y la ruta
// del grupo como proyecto (ParseGitLabAccount).
func (g *GitLab) AccountRepos(ctx context.Context) (out []AccountRepo, truncated bool, err error) {
	group := g.project.Path
	prefix := strings.ToLower(group) + "/"
	add := func(raw json.RawMessage) error {
		var p glAccountProject
		if err := json.Unmarshal(raw, &p); err != nil {
			return g.unreadable(err)
		}
		if !strings.HasPrefix(strings.ToLower(p.PathWithNamespace), prefix) || !validGitLabPath(p.PathWithNamespace) {
			return nil
		}
		if len(out) >= MaxAccountRepos {
			truncated = true
			return errEnough
		}
		a := AccountRepo{Path: p.PathWithNamespace, Description: Clip(p.Description, 300), Size: -1, Visibility: p.visibility(),
			Archived: p.Archived, Fork: p.ForkedFrom != nil, Empty: p.EmptyRepo}
		if s := p.Statistics; s != nil && s.RepositorySize >= 0 && s.WikiSize >= 0 && s.RepositorySize < 1<<60 && s.WikiSize < 1<<60 {
			a.Size = s.RepositorySize + s.WikiSize
		}
		out = append(out, a)
		return nil
	}
	list := func(rest string, q url.Values) error {
		out, truncated = nil, false
		for page, n := 1, 0; n < g.Max.Pages; n++ {
			q.Set("page", strconv.Itoa(page))
			h, err := g.list(ctx, g.Base+rest+"?"+q.Encode(), add)
			if errors.Is(err, errEnough) {
				return nil
			}
			if err != nil {
				return err
			}
			next, err := strconv.Atoi(h.Get("X-Next-Page"))
			if err != nil || next <= page {
				return nil
			}
			page = next
		}
		truncated = true
		return nil
	}
	q := url.Values{"per_page": {"100"}, "order_by": {"path"}, "sort": {"asc"}, "statistics": {"true"}}
	gq := url.Values{"include_subgroups": {"true"}, "with_shared": {"false"}}
	for k, v := range q {
		gq[k] = v
	}
	err = list("/groups/"+url.PathEscape(group)+"/projects", gq)
	if errors.Is(err, ErrNotFound) && !strings.Contains(group, "/") {
		err = list("/users/"+url.PathEscape(group)+"/projects", q)
	}
	if errors.Is(err, ErrNotFound) {
		err = errNoAccount
	}
	return out, truncated, err
}
