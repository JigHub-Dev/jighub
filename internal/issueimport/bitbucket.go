package issueimport

// Bitbucket Cloud (API 2.0), sobre la misma capa HTTP que GitHub, GitLab y Gitea. No importa issues: Atlassian retiró el
// issue tracker y las wikis de Bitbucket Cloud el 20 de agosto de 2026, con su API. De aquí salen el repositorio, los de un
// workspace y las listas paginadas que usa la migración (internal/migrate/bitbucket.go).
//
// El token va siempre como «Authorization: Bearer», que sirve para los API tokens de Atlassian y para los tokens de acceso
// de repositorio, proyecto o workspace, sin pedir el correo. Las app passwords están retiradas.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// KindBitbucket es el origen Bitbucket Cloud.
const KindBitbucket = "bitbucket"

// DefaultBitbucketBase es la API de Bitbucket Cloud. Es un servicio fijo: no hay servidor propio.
const DefaultBitbucketBase = "https://api.bitbucket.org/2.0"

// bitbucketPage es lo que se pide por página y bitbucketSmall, el mínimo que admite la API, si no cabe.
const (
	bitbucketPage  = 50
	bitbucketSmall = 10
)

var (
	errBitbucketRepo     = newErr(ErrRepoName, "escribe el repositorio de Bitbucket como workspace/repositorio o con su dirección de bitbucket.org")
	errBitbucketNotFound = newErr(ErrNotFound, "Bitbucket no encontró ese repositorio. Si es privado, hace falta un token con permiso de lectura")
	errBitbucketAuth     = newErr(ErrAuth, "Bitbucket rechazó el token: usa un API token de Atlassian o un token de acceso que pueda leer repositorios y pull requests (las app passwords ya no sirven)")
	errBitbucketAccount  = newErr(ErrRepoName, "Escribe el workspace de Bitbucket, por ejemplo bitbucket.org/mi-equipo.")

	bbWorkspaceRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
)

// BitbucketRepo identifica un repositorio. En una cuenta (workspace) Slug va vacío.
type BitbucketRepo struct{ Workspace, Slug string }

// Full es workspace/repositorio.
func (r BitbucketRepo) Full() string { return r.Workspace + "/" + r.Slug }

// Source es la clave del origen que se guarda en las tablas de importación.
func (r BitbucketRepo) Source() string { return "bitbucket.org/" + strings.ToLower(r.Full()) }

// URL es la página del repositorio.
func (r BitbucketRepo) URL() string { return "https://bitbucket.org/" + r.Full() }

// bitbucketPath saca la ruta de lo escrito: una dirección https de bitbucket.org (también con el usuario que Bitbucket pone
// delante al copiar la orden de clonar, que se ignora), «bitbucket.org/…» o la ruta sola. false si es otra cosa.
func bitbucketPath(s string) ([]string, bool) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
			return nil, false
		}
		if h := strings.ToLower(u.Host); h != "bitbucket.org" && h != "www.bitbucket.org" {
			return nil, false
		}
		if u.User != nil {
			if _, secret := u.User.Password(); secret {
				return nil, false
			}
		}
		s = u.Path
	} else {
		for _, prefix := range []string{"www.", "bitbucket.org/"} {
			if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
				s = s[len(prefix):]
			}
		}
	}
	return strings.Split(strings.Trim(s, "/"), "/"), true
}

// bitbucketPageName son las páginas de un repositorio cuya dirección se suele copiar del navegador.
func bitbucketPageName(s string) bool {
	switch s {
	case "src", "pull-requests", "commits", "branches", "downloads", "wiki", "issues", "admin", "pipelines":
		return true
	}
	return false
}

// ParseBitbucket entiende `workspace/repo`, `bitbucket.org/workspace/repo` y la dirección https (con o sin `.git`).
func ParseBitbucket(s string) (BitbucketRepo, error) {
	segs, ok := bitbucketPath(s)
	if ok && len(segs) > 2 && bitbucketPageName(segs[2]) {
		segs = segs[:2]
	}
	if !ok || len(segs) != 2 {
		return BitbucketRepo{}, errBitbucketRepo
	}
	r := BitbucketRepo{Workspace: segs[0], Slug: strings.TrimSuffix(segs[1], ".git")}
	if !bbWorkspaceRE.MatchString(r.Workspace) || !nameRE.MatchString(r.Slug) || r.Slug == "." || r.Slug == ".." {
		return BitbucketRepo{}, errBitbucketRepo
	}
	return r, nil
}

// ParseBitbucketWorkspace entiende `workspace`, `bitbucket.org/workspace` y su dirección https.
func ParseBitbucketWorkspace(s string) (string, error) {
	segs, ok := bitbucketPath(s)
	if ok && len(segs) > 1 && segs[1] == "workspace" { // bitbucket.org/equipo/workspace/repositories
		segs = segs[:1]
	}
	if !ok || len(segs) != 1 || !bbWorkspaceRE.MatchString(segs[0]) {
		return "", errBitbucketAccount
	}
	return segs[0], nil
}

// Bitbucket lee la API 2.0 de Bitbucket Cloud.
type Bitbucket struct {
	*Core
	repo BitbucketRepo
}

// NewBitbucket crea el cliente de una migración o de la lista de un workspace. El token puede ir vacío.
func NewBitbucket(token string, repo BitbucketRepo) *Bitbucket {
	return &Bitbucket{repo: repo, Core: newCore("Bitbucket", DefaultBitbucketBase, token, spec{
		headers: func(h http.Header, token string) {
			h.Set("Accept", "application/json")
			if token != "" {
				h.Set("Authorization", "Bearer "+token)
			}
		},
		// Bitbucket no dice cuántas peticiones quedan: solo contesta 429 al pasarse.
		limits:    func(http.Header) Limit { return Limit{Remaining: -1} },
		notFound:  errBitbucketNotFound,
		auth:      errBitbucketAuth,
		forbidden: true,
		anonymous: "60 peticiones por hora sin token",
	})}
}

// Repo es el repositorio de origen.
func (b *Bitbucket) Repo() BitbucketRepo { return b.repo }

// repoURL es una dirección de la API del repositorio (`rest` empieza por «/», o vacío para el repositorio mismo).
func (b *Bitbucket) repoURL(rest string, q url.Values) string {
	u := b.Base + "/repositories/" + url.PathEscape(b.repo.Workspace) + "/" + url.PathEscape(b.repo.Slug) + rest
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// sameAPI dice si una dirección que anuncia el origen es de la misma máquina y esquema que la API.
func (b *Bitbucket) sameAPI(raw string) bool {
	u, err := url.Parse(raw)
	base, berr := url.Parse(b.Base)
	return err == nil && berr == nil && u.User == nil && u.Scheme == base.Scheme && u.Host == base.Host
}

// bitbucketSmaller pide lo mismo en páginas de bitbucketSmall; false si ya no se puede.
func bitbucketSmaller(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	q := u.Query()
	if q.Get("pagelen") != strconv.Itoa(bitbucketPage) {
		return "", false
	}
	if p := q.Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 { // un cursor: con otro tamaño no se sabe dónde caería
			return "", false
		}
		q.Set("page", strconv.Itoa((n-1)*(bitbucketPage/bitbucketSmall)+1))
	}
	q.Set("pagelen", strconv.Itoa(bitbucketSmall))
	u.RawQuery = q.Encode()
	return u.String(), true
}

// walk recorre una lista paginada ({"values": [...], "next": "…"}) siguiendo `next` solo hacia la misma API, hasta pages
// peticiones. El elemento que pasa de ElementBytes se salta y se cuenta (Oversized).
func (b *Bitbucket) walk(ctx context.Context, first string, pages int, each func(json.RawMessage) error) error {
	next := first
	seen := map[string]bool{}
	for n := 0; n < pages; {
		var page struct {
			Values []json.RawMessage `json:"values"`
			Next   string            `json:"next"`
		}
		if _, err := b.get(ctx, next, &page); err != nil {
			if smaller, ok := bitbucketSmaller(next); ok && errors.Is(err, errPageSize) {
				next = smaller
				continue
			}
			return err
		}
		n++
		if len(page.Values) > b.Max.PageItems {
			return limitf("una página de Bitbucket trae más de %d elementos", b.Max.PageItems)
		}
		for _, raw := range page.Values {
			if len(raw) > b.Max.ElementBytes {
				b.skipped()
				continue
			}
			if err := each(raw); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		if !b.sameAPI(page.Next) {
			return &plainErr{msg: "Bitbucket anunció la página siguiente en otra dirección: no se sigue"}
		}
		if seen[page.Next] {
			return limitf("la paginación de Bitbucket se repite")
		}
		seen[page.Next] = true
		next = page.Next
	}
	return limitf("una lista de Bitbucket pasa de %d páginas", pages)
}

// listPages es el tope de páginas de una lista: el mismo número de elementos que en los demás orígenes.
func (b *Bitbucket) listPages() int { return b.Max.Pages * perPage / bitbucketPage }

// Items recorre una lista del repositorio con como mucho pages peticiones (0: el tope de una lista).
func (b *Bitbucket) Items(ctx context.Context, rest string, q url.Values, pages int, fn func(json.RawMessage) error) error {
	if q == nil {
		q = url.Values{}
	}
	q.Set("pagelen", strconv.Itoa(bitbucketPage))
	if pages <= 0 {
		pages = b.listPages()
	}
	return b.walk(ctx, b.repoURL(rest, q), pages, fn)
}

// ---- el repositorio y el workspace ----

// BitbucketInfo es lo que se lee de un repositorio.
type BitbucketInfo struct {
	FullName    string    `json:"full_name"`
	Description string    `json:"description"`
	IsPrivate   *bool     `json:"is_private"`
	Size        *int64    `json:"size"` // bytes
	Parent      *struct{} `json:"parent"`
	MainBranch  *struct{} `json:"mainbranch"`
}

// Visibility es la que corresponde aquí: público solo si Bitbucket dice que no es privado. Ante cualquier duda, privado.
func (r BitbucketInfo) Visibility() string {
	if r.IsPrivate != nil && !*r.IsPrivate {
		return "public"
	}
	return "private"
}

// Repository lee el repositorio del cliente.
func (b *Bitbucket) Repository(ctx context.Context) (BitbucketInfo, error) {
	var r BitbucketInfo
	_, err := b.get(ctx, b.repoURL("", nil), &r)
	return r, err
}

// Visibility lee la visibilidad que tiene ahora el repositorio.
func (b *Bitbucket) Visibility(ctx context.Context) (string, error) {
	r, err := b.Repository(ctx)
	if err != nil {
		return "private", err
	}
	return r.Visibility(), nil
}

// AccountRepos lista los repositorios del workspace del cliente. Con token salen también los privados a los que alcanza.
func (b *Bitbucket) AccountRepos(ctx context.Context) (out []AccountRepo, truncated bool, err error) {
	workspace := b.repo.Workspace
	add := func(raw json.RawMessage) error {
		var r BitbucketInfo
		if err := json.Unmarshal(raw, &r); err != nil {
			return b.unreadable(err)
		}
		owner, name, ok := strings.Cut(r.FullName, "/")
		if !ok || !strings.EqualFold(owner, workspace) || !nameRE.MatchString(name) || name == "." || name == ".." {
			return nil
		}
		if len(out) >= MaxAccountRepos {
			truncated = true
			return errEnough
		}
		a := AccountRepo{Path: r.FullName, Description: Clip(r.Description, 300), Size: -1, Visibility: r.Visibility(),
			Fork: r.Parent != nil, Empty: r.MainBranch == nil}
		if r.Size != nil && *r.Size >= 0 && *r.Size < 1<<60 {
			a.Size = *r.Size
		}
		out = append(out, a)
		return nil
	}
	first := b.Base + "/repositories/" + url.PathEscape(workspace) + "?pagelen=" + strconv.Itoa(bitbucketPage)
	err = b.walk(ctx, first, b.listPages(), add)
	switch {
	case errors.Is(err, errEnough):
		err = nil
	case errors.Is(err, ErrNotFound):
		err = errNoAccount
	}
	return out, truncated, err
}
