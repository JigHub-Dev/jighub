package tokens

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/nombres"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Tipos de token de RFC 8693.
const (
	GrantTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"
	TypeAccessToken    = "urn:ietf:params:oauth:token-type:access_token"
	TypeJWT            = "urn:ietf:params:oauth:token-type:jwt"
)

// scopeOps relaciona las operaciones de jigd con las acciones de jighub. El alcance de un token hacia jigd lista, por
// proyecto de jig, las operaciones que la persona o el agente puede hacer ahora mismo.
//
// `create` no está, para nadie: los proyectos se crean en jighub, que escribe en jigd con su identidad de servicio
// (internal/jigdauth).
//
// `approve` tampoco: jigd no sabe quién puso algo en un cambio retenido, así que aprobar solo se hace en jighub (web o API),
// donde approvals.Standing lo mira.
//
// `note` no está, a propósito: en jigd deja abrir notas `review-concern` (que bloquean) y cerrar las de otros con
// `resolve:<id>`, y jighub comenta también quien solo ve un proyecto por ser público. Las revisiones se escriben en jighub,
// con el rol que pide cada una.
//
// `verify_now` es la operación suelta, no `admin`: la recibe quien mantiene el proyecto y puede escribir en él, porque una
// verificación en rojo puede acabar revirtiendo. Nunca sale como `all:`.
var scopeOps = []struct {
	op  string
	act authz.Action
}{
	{scope.Read, authz.ProjectRead},
	{scope.Land, authz.ProjectLand},
	{scope.VerifyNow, authz.ProjectSettings},
}

// OAuthError es un error de la respuesta del endpoint (RFC 6749 §5.2).
type OAuthError struct {
	Status int
	Code   string
	Desc   string
}

func (e *OAuthError) Error() string { return e.Code + ": " + e.Desc }

func oerr(status int, code, desc string) *OAuthError { return &OAuthError{status, code, desc} }

// ExchangeRequest son los parámetros del intercambio de tokens (RFC 8693).
type ExchangeRequest struct {
	GrantType          string
	SubjectToken       string
	SubjectTokenType   string
	Audience           string
	Scope              string
	Org                string // solo CI: la organización de jighub cuyas políticas se miran (`jighub_org`)
	Project            string // solo CI: el proyecto (`jighub_project`); sin él solo se miran las políticas de toda la organización
	RequestedTokenType string
	DPoP               string // cabecera DPoP, si vino
	IP                 string
}

// ExchangeResponse es la respuesta del intercambio.
type ExchangeResponse struct {
	AccessToken     string `json:"access_token"`
	IssuedTokenType string `json:"issued_token_type"`
	TokenType       string `json:"token_type"`
	ExpiresIn       int    `json:"expires_in"`
	Scope           string `json:"scope"`
	// Frenos es por qué ahora no va `land` en algún proyecto (puerta_motivos.go). Extensión de jighub: RFC 8693 deja añadirlas.
	Frenos []Frenado `json:"jighub_frenos,omitempty"`
	// account es de quién es el token emitido, para contar el canje.
	account string
}

// Exchanger cambia un token largo por un JWT corto para un jigd concreto.
type Exchanger struct {
	Issuer      string   // origen público de jighub (iss)
	Audiences   []string // los jigd para los que se emite (aud); uno solo es el caso normal
	RequireDPoP bool     // exige DPoP en el intercambio (jigd lo exige por defecto en su lado: dpop = "required")
	// JigdProjects lista los proyectos que conoce el jigd destino. Hace falta para emitir `all:<op>`, que solo sale para
	// la administración y si puede esa operación en todos ellos.
	JigdProjects func(ctx context.Context) ([]string, error)
	// Allow limita las peticiones por IP; nil no limita. Al negar dice qué tope es (over) y cuánto falta.
	Allow func(ip string) (over string, retry time.Duration, ok bool)
	// Granted apunta un canje bueno de esa cuenta: no cuenta contra la dirección. nil: no hace nada.
	Granted func(ctx context.Context, ip, account string)
	// Frenos pueden cerrar la entrada de cambios (PuedeEntrar): quien los tiene no recibe `land`.
	Frenos []Freno
	// SoloRecibe dice si el proyecto de jig está enlazado (SoloRecibeVeto). nil: ninguno.
	SoloRecibe func(ctx context.Context, jigdProject string) bool
	// ReadOnly dice si la instalación está en solo lectura y con qué aviso (solo_lectura.go). nil: nunca.
	ReadOnly ReadOnlyState
	// Troncos son las reglas que no cierran el proyecto sino unos troncos (troncos.go): quien las tiene recibe `land:<tronco>`.
	Troncos []ReglaDeTroncos
	// TrunkScope dice si jigd entiende `land:<tronco>`. nil o false: se emite como antes (`land`) y solo jighub mira el tronco.
	TrunkScope func(ctx context.Context) (bool, error)
	// JigTrunks son los troncos abiertos de un proyecto de jig; hace falta para congelar uno sin cerrar los demás.
	JigTrunks func(ctx context.Context, jigdProject string) ([]string, error)
	// Emitidos apunta qué alcanza cada token hacia jigd antes de entregarlo (registro.go). nil: no se apunta.
	Emitidos Registro
	// Caps son los topes del agente que van en su token (0: sin tope); un error retiene el token. nil: ninguno.
	Caps func(ctx context.Context, agent uuid.UUID) (perHour, maxFiles int, err error)
	// OnMint ve lo ya firmado antes de entregarlo; un error lo retiene. nil: nadie.
	OnMint func(ctx context.Context, c Claims) error
	// Outside dice si un agente está fuera de donde puede actuar (el de una organización privada, en otra): allí solo recibe
	// alcance de lectura. nil: nadie.
	Outside func(ctx context.Context, actor authz.Actor, org uuid.UUID) bool

	// CI, si no es nil, activa el intercambio del token OIDC de un trabajo de CI (ci.go): verifica los tokens contra sus emisores.
	CI CIVerifier

	ciPurge ciPurge
	ciAudit ciAuditCap // tope de rechazos apuntados por organización
	tokens  *Service
	keys    *Keyring
	dpop    *DPoPVerifier
	az      *authz.Authorizer
	q       store.Querier
	au      *audit.Recorder
	now     func() time.Time
}

// NewExchanger arma el intercambio. issuer es el origen público (BaseURL), sin barra final.
func NewExchanger(tokens *Service, keys *Keyring, az *authz.Authorizer, q store.Querier, issuer string, audiences []string) *Exchanger {
	return &Exchanger{
		Issuer: strings.TrimRight(issuer, "/"), Audiences: audiences, tokens: tokens, keys: keys, dpop: NewDPoPVerifier(pgReplay{q}), az: az, q: q,
		au: audit.New(q), now: time.Now,
	}
}

// TokenURL es la dirección del endpoint, la que debe llevar `htu` en una prueba DPoP.
func (e *Exchanger) TokenURL() string { return e.Issuer + "/oauth/token" }

func (e *Exchanger) audienceOK(a string) bool {
	for _, x := range e.Audiences {
		if x == a {
			return true
		}
	}
	return false
}

// MaxTokenBytes es el `max_token_bytes` por omisión de jigd: un token mayor lo rechaza entero.
const MaxTokenBytes = 8192

// justCreated es cuánto va delante, al recortar, un proyecto que la propia cuenta creó.
const justCreated = 24 * time.Hour

// ProjectsIn cuenta los proyectos distintos que nombra una lista de alcances.
func ProjectsIn(scopes []string) int {
	seen := map[string]bool{}
	for _, s := range scopes {
		if name, ok := scopeProject(s); ok {
			seen[name] = true
		}
	}
	return len(seen)
}

// scopeProject es el proyecto de un alcance, también de uno limitado a un tronco: así el recorte los trata como los demás del
// proyecto (fuera o dentro, todos) y el token lleva su identificador de jig.
func scopeProject(s string) (string, bool) {
	name, _, _, ok := scope.Parse(s)
	return name, ok
}

// withoutVerify quita de una lista de alcances los de pedir una verificación.
func withoutVerify(scopes string) string {
	return strings.Join(slices.DeleteFunc(strings.Fields(scopes), func(s string) bool {
		_, op, _, ok := scope.Parse(s)
		return ok && op == scope.VerifyNow
	}), " ")
}

// mintFitting firma c. Si no le cabe a jigd, quita primero los de pedir una verificación (si queda algo más) y, si aún no cabe, deja
// fuera proyectos enteros hasta que quepa. Delante de todo, lo que la cuenta creó en el
// último día (`created_by`, que nadie puede ponerle a otra): quien acaba de crear un proyecto lo usa ya. Del resto, primero los que `user` no tiene por un rol
// propio, después aquellos donde solo lo sumaron, luego los que eligió (invitación, SSO, directorio, alta de la
// administración o estrella) y al final los de las organizaciones que creó; dentro de cada grupo, los que tiene desde hace
// menos (ProjectsOfOwn). Así quien meta a otra persona en cientos de proyectos suyos no le desplaza los propios, ni los viejos
// ni los nuevos.
func (e *Exchanger) mintFitting(ctx context.Context, c Claims, backer uuid.UUID, now time.Time) (string, Claims, error) {
	tok, out, err := e.keys.Mint(ctx, c, backer, now)
	if err != nil || len(tok) <= MaxTokenBytes {
		return tok, out, err
	}
	if less := withoutVerify(c.Scope); less != "" && less != c.Scope {
		c.Scope = less
		return e.mintFitting(ctx, c, backer, now)
	}
	user, _ := uuid.Parse(c.UID) // un runner no tiene cuenta: con él manda el nombre
	rows, err := e.q.ProjectsOfOwn(ctx, user)
	if err != nil {
		return "", c, err
	}
	since, joined := map[string]time.Time{}, map[string]int32{}
	for _, r := range rows {
		since[r.JigdProject], joined[r.JigdProject] = r.Since.Time, r.Joined
	}
	recent := map[string]time.Time{}
	if user != uuid.Nil {
		mine, err := e.q.ListProjectsVisibleTo(ctx, user)
		if err != nil {
			return "", c, err
		}
		for _, p := range mine {
			if p.CreatedBy != nil && *p.CreatedBy == user && now.Sub(p.CreatedAt.Time) < justCreated {
				recent[p.JigdProject] = p.CreatedAt.Time
			}
		}
	}
	all := strings.Fields(c.Scope)
	var names []string
	for _, s := range all {
		if name, ok := scopeProject(s); ok && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		ta, ownA := since[a]
		tb, ownB := since[b]
		ra, newA := recent[a]
		rb, newB := recent[b]
		switch {
		case newA && !newB:
			return -1
		case newB && !newA:
			return 1
		case newA: // entre los recién creados, el último primero
			return cmp.Or(rb.Compare(ra), cmp.Compare(a, b))
		case ownA && !ownB:
			return -1
		case ownB && !ownA:
			return 1
		}
		return cmp.Or(cmp.Compare(joined[a], joined[b]), ta.Compare(tb), cmp.Compare(a, b))
	})
	keeping := func(n int) Claims {
		kept := map[string]bool{}
		for _, name := range names[:n] {
			kept[name] = true
		}
		var scopes []string
		for _, s := range all {
			if name, ok := scopeProject(s); !ok || kept[name] {
				scopes = append(scopes, s)
			}
		}
		less := c
		less.Scope = strings.Join(scopes, " ")
		return less
	}
	fit := sort.Search(len(names), func(i int) bool {
		tok, _, mintErr := e.keys.Mint(ctx, keeping(i+1), backer, now)
		return mintErr != nil || len(tok) > MaxTokenBytes
	})
	slog.WarnContext(ctx, "el token no le cabe a jigd: quedan proyectos fuera", "cuenta", c.Sub, "fuera", len(names)-fit)
	return e.keys.Mint(ctx, keeping(fit), backer, now)
}

// allowedScopes calcula lo que el actor puede hacer en cada proyecto: la intersección de sus derechos, el alcance de su
// token largo y la visibilidad. Nunca más de lo que authz.Can concede. `requested` es el `scope` del intercambio: un proyecto
// ajeno solo entra si ahí se pide por su nombre (o con `all:`).
func (e *Exchanger) allowedScopes(ctx context.Context, actor authz.Actor, requested string, notes *[]Frenado) ([]string, error) {
	named, every := map[string]bool{}, false
	for _, f := range strings.Fields(requested) {
		if name, ok := scopeProject(f); ok {
			named[nombres.Key(name)] = true
		}
		every = every || strings.HasPrefix(f, "all:")
	}
	return e.scopesFor(ctx, actor, true, false, func(jigdName string) bool { return every || named[nombres.Key(jigdName)] }, notes)
}

// scopesFor es allowedScopes; withAll=false deja fuera los alcances `all:<op>` y no consulta a jigd (la identidad de CI nunca los lleva).
//
// Con un tronco congelado o un agente limitado a unos, en vez de `land` salen los `land:<tronco>` que le quedan (troncos.go);
// notes, si no es nil, recibe por qué.
//
// Un proyecto donde el actor no tiene un rol propio (lo ve por ser público, o porque administra la instalación) no entra, salvo
// que su token nombre proyectos o que `foreign` lo admita: cualquiera puede hacer proyectos, y con unas decenas ajenos el token de
// otra persona dejaría de caber. Un proyecto archivado es de solo lectura.
//
// Lo público se lee sin alcance: de un proyecto público solo lleva alcance quien tiene un rol en él, lo nombre o no, o quien
// administra la instalación. tope=true es la excepción: lo que no se emite, solo se cruza con lo de un agente.
func (e *Exchanger) scopesFor(ctx context.Context, actor authz.Actor, withAll, tope bool, foreign func(jigdName string) bool, notes *[]Frenado) ([]string, error) {
	ctx = porPeticion(ctx)
	projects, err := e.az.ReadableProjects(ctx, actor)
	if err != nil {
		return nil, err
	}
	rows, err := e.q.ProjectsOfOwn(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	own := map[uuid.UUID]bool{}
	for _, r := range rows {
		own[r.ID] = true
	}
	// Lo que jighub ya cerró y jig todavía no, y los nombres en duda, no entran en ningún token.
	closing, err := e.q.ListCutoffCloses(ctx)
	if err != nil {
		return nil, err
	}
	// En mantenimiento: el canje de CI llega aquí viendo solo la organización de su política, y el nombre lo puede tener en
	// duda otra.
	held, err := e.q.ListHeldJigdNames(rls.Maintenance(ctx, "alcance hacia jigd: los nombres en duda son de toda la instalación")) // idioma: no: motivo para los registros
	if err != nil {
		return nil, err
	}
	closing = append(closing, held...)
	// Con revisión exigida no se entra directo: nadie lleva `land` (docs/diseno/reglas-de-organizacion.md). Basta que una fila de
	// jighub sobre ese proyecto de jig la pida.
	names := make([]string, len(projects))
	for i, p := range projects {
		names[i] = p.JigdProject
	}
	reviewed, err := e.q.ListJigProjectsRequiringReview(rls.Maintenance(ctx, "token hacia jigd: qué proyectos exigen revisión"), names) // idioma: no: motivo para los registros
	if err != nil {
		return nil, err
	}
	var out []string
	can := map[string]map[string]bool{} // operación -> proyectos de jigd donde puede
	for _, p := range projects {
		// jigd no admitiría el nombre, o está cerrándose; o la fila está en duda.
		if !scope.ValidProject(p.JigdProject) || slices.Contains(closing, p.JigdProject) || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
			continue
		}
		chosen := actor.Token != nil && len(actor.Token.ProjectIDs) > 0
		if !own[p.ID] && !chosen && (foreign == nil || !foreign(p.JigdProject)) {
			continue
		}
		if !tope && p.Visibility == authz.VisPublic && !(actor.Admin && actor.IsHuman()) {
			member, err := e.az.HasRole(ctx, actor, authz.ProjectRes(p))
			if err != nil {
				return nil, err
			}
			if !member {
				continue
			}
		}
		outside := actor.Kind == "agent" && e.Outside != nil && e.Outside(ctx, actor, p.OrgID)
		// Lo que le queda de `land` en este proyecto, sin mirar si exige revisión.
		entry := sync.OnceValues(func() ([]string, *Veto) {
			closed, proposals := e.puertaDelToken(ctx, actor, p)
			if closed {
				return nil, nil
			}
			return e.landScopes(ctx, actor, p, proposals)
		})
		for _, op := range scopeOps {
			if !e.az.Can(ctx, actor, op.act, authz.ProjectRes(p)) || (outside || p.ArchivedAt.Valid) && op.op != scope.Read ||
				op.op == scope.Land && slices.Contains(reviewed, p.JigdProject) {
				continue
			}
			granted := []string{scope.Project(p.JigdProject, op.op)}
			if op.op == scope.VerifyNow {
				if e.az.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
					// Con `land` limitado a unos troncos, o cerrado, tampoco se pide.
					if land, _ := entry(); slices.Contains(land, scope.Project(p.JigdProject, scope.Land)) {
						out = append(out, granted...)
					}
				}
				continue
			}
			if op.op == scope.Land {
				land, why := entry()
				if why != nil && len(land) > 0 && notes != nil { // sin ninguno, lo cuenta frenados()
					*notes = append(*notes, frenado(p, *why))
				}
				if !slices.Equal(land, granted) { // limitado a unos troncos o nada: no cuenta para `all:land`
					out = append(out, land...)
					continue
				}
			}
			if can[op.op] == nil {
				can[op.op] = map[string]bool{}
			}
			can[op.op][p.JigdProject] = true
			out = append(out, granted...)
		}
	}
	// `all:<op>` vale para todos los proyectos, también los que se creen después de firmar o de leer la lista, y para las operaciones
	// del servidor entero: solo se emite a la persona que administra la instalación (nunca a un agente, responda quien responda por
	// él) y si además puede esa operación en todos los proyectos de ese jigd. Sin saber qué proyectos tiene jigd, no se emite.
	// Tampoco a un token con límites: cubrir hoy todos los proyectos no le da los de mañana.
	if withAll && actor.Admin && actor.IsHuman() && !bounded(actor.Token) && e.JigdProjects != nil {
		if names, err := e.JigdProjects(ctx); err == nil && len(names) > 0 {
			for op, have := range can {
				every := true
				for _, name := range names {
					every = every && have[name]
				}
				if every {
					out = append(out, scope.All(op))
				}
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// bounded dice si el token está limitado a unos proyectos u organizaciones, o no vale en alguna.
func bounded(t *authz.TokenScope) bool {
	return t != nil && (t.ListsProjects() || len(t.Ceilings) > 0 || len(t.DenyOrgs) > 0)
}

// asAllowed reescribe lo pedido con cada nombre de proyecto como está en allowed, cuando solo cambia en mayúsculas («JigHub» por
// «jighub»). Se hace una vez, a la entrada, y todo lo demás (frenos, recorte) compara exacto. Casa solo contra lo que quien pide ya
// alcanza: no amplía nada ni dice si existe otro proyecto. Si hay dos que solo cambian en mayúsculas (jig las distingue), no adivina.
func asAllowed(requested string, allowed []string) string {
	fields := strings.Fields(requested)
	for i, r := range fields {
		name, op, trunk, ok := scope.Parse(r)
		if !ok || !scope.ValidProject(name) {
			continue
		}
		found, sure := "", true
		for _, a := range allowed {
			n, _, _, ok := scope.Parse(a)
			if !ok || !nombres.SameProject(n, name) {
				continue
			}
			sure = sure && n != name && (found == "" || found == n)
			found = n
		}
		switch {
		case found == "" || !sure:
		case trunk != "":
			fields[i] = scope.LandTrunk(found, trunk)
		default:
			fields[i] = scope.Project(found, op)
		}
	}
	return strings.Join(fields, " ")
}

func narrow(allowed []string, requested string) ([]string, error) {
	if strings.TrimSpace(requested) == "" {
		return allowed, nil
	}
	have := map[string]bool{}
	for _, a := range allowed {
		have[a] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range strings.Fields(requested) {
		var matches []string
		if have[r] {
			matches = []string{r}
		} else if name, op, trunk, ok := scope.Parse(r); ok && op == scope.Land {
			// Pedir `land` a quien solo tiene unos troncos le da esos; pedir un tronco teniendo `land` entero es pedir menos.
			switch {
			case trunk == "":
				for _, a := range allowed {
					if n, o, t, ok := scope.Parse(a); ok && n == name && o == scope.Land && t != "" {
						matches = append(matches, a)
					}
				}
			case have[scope.Project(name, scope.Land)]:
				matches = []string{r}
			}
		}
		if len(matches) == 0 && strings.HasSuffix(r, ":"+scope.Create) {
			return nil, errors.New("no se emiten tokens para crear proyectos en jigd: créalo primero en jighub (web en /nuevo, API o jh)") // idioma: no: lo lee la API
		}
		if len(matches) == 0 && strings.HasSuffix(r, ":"+scope.Approve) {
			return nil, errors.New("no se emiten tokens para aprobar en jigd: aprueba el cambio retenido en jighub (web o API …/approvals/{id}/approve)") // idioma: no: lo lee la API
		}
		if len(matches) == 0 {
			if _, op, _, ok := scope.Parse(r); ok && op == scope.Land {
				return nil, errors.New("el alcance «" + r + "» no está permitido para ese token. Si el proyecto exige revisión no se entra directo: sube el cambio como propuesta") // idioma: no: lo lee la API
			}
			if _, op, _, ok := scope.Parse(r); ok && op == scope.Read {
				return nil, errors.New("el alcance «" + r + "» no está permitido para ese token. Si es un proyecto público en el que no tienes un rol, derívalo en jighub y trabaja sobre tu copia") // idioma: no: lo lee la API
			}
			return nil, errors.New("el alcance «" + r + "» no está permitido para ese token") // idioma: no: lo lee la API
		}
		for _, m := range matches {
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// expandAll cambia en lo pedido cada `all:<op>` que no se concede por los `project:<nombre>:<op>` que sí: quien no administra la
// instalación pide `all:read` y recibe sus proyectos. Si no hay ninguno lo deja como estaba, y narrow lo niega.
func expandAll(requested string, allowed []string) string {
	var out []string
	for _, r := range strings.Fields(requested) {
		var mine []string
		if op, every := strings.CutPrefix(r, scope.All("")); every && !slices.Contains(allowed, r) {
			for _, a := range allowed {
				if _, ok := scopeProject(a); ok && strings.HasSuffix(a, ":"+op) {
					mine = append(mine, a)
				}
			}
		}
		if len(mine) == 0 {
			mine = []string{r}
		}
		out = append(out, mine...)
	}
	return strings.Join(out, " ")
}

// Backer es la persona que responde por lo que hace quien actúa además de él mismo: quien emitió su token largo.
func Backer(actor authz.Actor) uuid.UUID {
	if actor.Token == nil || actor.Token.Issuer == nil {
		return uuid.Nil
	}
	return *actor.Token.Issuer
}

// AccountClaims es lo que dice un token de su titular: quién es, qué persona hay detrás y quién responde. El emisor hacia jigd
// (internal/jigdauth) usa lo mismo.
func AccountClaims(ctx context.Context, q interface {
	GetUser(ctx context.Context, id uuid.UUID) (store.User, error)
}, owner store.User) Claims {
	claims := Claims{
		Sub: owner.Handle, UID: owner.ID.String(), Handle: owner.Handle, Kind: owner.Kind, Human: owner.Handle,
		// Una persona responde por sí misma: jig guarda ese id, verificado, en la ficha de sus lands, y así jighub sabe que son suyos
		// aunque cambie de nombre (internal/autoria.Observar).
		Responsible: "user:" + owner.ID.String(),
	}
	if owner.Kind == "agent" {
		claims.Human, claims.Responsible = "", ""
		switch {
		case owner.ResponsibleUserID != nil:
			claims.Responsible = "user:" + owner.ResponsibleUserID.String()
			if h, err := q.GetUser(ctx, *owner.ResponsibleUserID); err == nil {
				claims.Human = h.Handle
			}
		case owner.ResponsibleOrgID != nil:
			claims.Responsible = "org:" + owner.ResponsibleOrgID.String()
		}
	}
	return claims
}

func (e *Exchanger) accountClaims(ctx context.Context, owner store.User) Claims {
	claims := AccountClaims(ctx, e.q, owner)
	claims.Iss = e.Issuer
	return claims
}

// Exchange valida el token largo y emite el JWT corto. Nunca amplía derechos: el alcance sale del titular y del token.
func (e *Exchanger) Exchange(ctx context.Context, r ExchangeRequest) (ExchangeResponse, *OAuthError) {
	var zero ExchangeResponse
	reject := func(oe *OAuthError, why string) (ExchangeResponse, *OAuthError) {
		e.au.Log(ctx, audit.Event{Action: audit.TokenRejected, ResourceKind: "token", Result: audit.Denied, IP: r.IP, Detail: map[string]any{"motivo": why}})
		return zero, oe
	}
	if r.GrantType != GrantTokenExchange {
		return zero, oerr(400, "unsupported_grant_type", "usa grant_type="+GrantTokenExchange)
	}
	if r.SubjectToken == "" {
		return zero, oerr(400, "invalid_request", "falta subject_token")
	}
	// La foto va antes de mirar nada: lo que se cierre desde aquí no sale en el token.
	ctx, errAntes := e.Antes(ctx)
	if errAntes != nil {
		slog.ErrorContext(ctx, "canje: no se pudo preparar el registro", "error", errAntes)
		return zero, oerr(500, "server_error", "no se pudo firmar el token") // idioma: no: lo lee la API
	}
	if r.SubjectTokenType == TypeJWT { // el token OIDC de un trabajo de CI (ci.go)
		return e.exchangeCI(ctx, r)
	}
	if r.SubjectTokenType != "" && r.SubjectTokenType != TypeAccessToken {
		return zero, oerr(400, "invalid_request", "subject_token_type admitido: "+TypeAccessToken)
	}
	if r.RequestedTokenType != "" && r.RequestedTokenType != TypeAccessToken && r.RequestedTokenType != TypeJWT {
		return zero, oerr(400, "invalid_request", "requested_token_type admitido: access_token o jwt") // idioma: no: lo lee la API
	}
	aud := r.Audience
	if aud == "" && len(e.Audiences) == 1 {
		aud = e.Audiences[0]
	}
	if aud == "" || !e.audienceOK(aud) {
		return zero, oerr(400, "invalid_target", "audience desconocida: indica el jigd para el que pides el token") // idioma: no: lo lee la API
	}
	if oe := e.refusedByMaintenance(ctx, r.Scope); oe != nil {
		return zero, oe
	}
	// El iat es el de antes de mirar el token: un corte hecho mientras se canjea (token_revoke, «iat anterior a») también lo alcanza.
	now := e.now()
	pr, err := e.tokens.Authenticate(ctx, r.SubjectToken, r.IP)
	if err != nil {
		if errors.Is(err, ErrAgentPaused) {
			// El token es bueno, así que se sabe quién pide: la negativa queda a su nombre.
			ev := audit.Event{Action: audit.TokenRejected, ResourceKind: "token", Result: audit.Denied, IP: r.IP, Detail: map[string]any{"motivo": "agente en pausa"}} // idioma: no: lo lee la API
			if row, errFila := e.q.GetTokenByHash(ctx, secret.Hash(r.SubjectToken)); errFila == nil {
				ev.ActorID, ev.ActorKind, ev.TokenID = row.UserID, row.OwnerKind, &row.ID
			}
			e.au.Log(ctx, ev)
			return zero, oerr(400, "invalid_grant", PausedMessage)
		}
		if errors.Is(err, ErrInvalidToken) {
			return reject(oerr(400, "invalid_grant", "el token no es válido, venció o se revocó"), "token inválido") // idioma: no: lo lee la API
		}
		return zero, oerr(500, "server_error", "no se pudo validar el token") // idioma: no: lo lee la API
	}
	// Desde aquí se sabe quién pide: sus negativas quedan a su nombre.
	reject = func(oe *OAuthError, why string) (ExchangeResponse, *OAuthError) {
		e.au.Log(ctx, audit.Event{ActorID: pr.Actor.ID, ActorKind: pr.Actor.Kind, TokenID: audit.Credential(pr.Actor), Action: audit.TokenRejected, ResourceKind: "token", Result: audit.Denied, IP: r.IP, Detail: map[string]any{"motivo": why}})
		return zero, oe
	}
	var jkt string
	switch {
	case r.DPoP != "":
		if jkt, err = e.dpop.Verify(ctx, r.DPoP, http.MethodPost, e.TokenURL()); err != nil {
			if !errors.Is(err, ErrDPoP) {
				return zero, oerr(500, "server_error", "no se pudo comprobar la prueba DPoP") // idioma: no: lo lee la API
			}
			return reject(oerr(400, "invalid_dpop_proof", err.Error()), "dpop")
		}
	case e.RequireDPoP:
		return reject(oerr(400, "invalid_dpop_proof", "este servidor exige DPoP: envía la cabecera DPoP"), "dpop requerido") // idioma: no: lo lee la API
	}
	ctx = porPeticion(ctx)
	var limited []Frenado // entra, pero no en cualquier tronco
	allowed, err := e.allowedScopes(ctx, pr.Actor, r.Scope, &limited)
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo calcular el alcance") // idioma: no: lo lee la API
	}
	r.Scope = asAllowed(r.Scope, allowed)
	stopped, err := e.frenados(ctx, pr.Actor, landCandidates(r.Scope, allowed))
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo calcular el alcance") // idioma: no: lo lee la API
	}
	scopes, err := narrow(allowed, sinFrenados(expandAll(r.Scope, allowed), stopped))
	if err != nil {
		why := err.Error()
		if all := append(slices.Clone(stopped), limited...); len(all) > 0 {
			why += ". " + motivos(all)
		}
		// Si algo se quedó fuera porque el token no está autorizado con SSO, decir dónde se arregla (solo le pasa a un miembro).
		if shut := authz.SSORejections(ctx); len(shut) > 0 {
			if org, gerr := e.q.GetOrg(ctx, shut[0].Org); gerr == nil {
				why += ". La organización " + org.Slug + " exige autorizar este token con su inicio de sesión único (SSO): " + // idioma: no: lo lee la API
					strings.TrimRight(e.Issuer, "/") + "/orgs/" + org.Slug + "/autorizaciones"
			}
		}
		if pr.Actor.Unmarked {
			why += ". " + authz.NeedsAdminMark
		}
		return reject(oerr(400, "invalid_scope", why), "alcance")
	}
	owner, err := e.q.GetUser(ctx, pr.Actor.ID)
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo leer la cuenta") // idioma: no: lo lee la API
	}
	claims := e.accountClaims(ctx, owner)
	claims.Aud, claims.ClientID, claims.Scope, claims.Nbf = aud, "pat:"+pr.Token.ID.String(), strings.Join(scopes, " "), now.Unix()
	if jkt != "" {
		claims.Cnf = &Cnf{JKT: jkt}
	}
	tok, claims, err := e.mint(ctx, claims, Backer(pr.Actor), now)
	if err != nil {
		return zero, oerr(500, "server_error", "no se pudo firmar el token") // idioma: no: lo lee la API
	}
	e.au.Log(ctx, audit.Event{OrgID: owner.ResponsibleOrgID, ActorID: owner.ID, ActorKind: owner.Kind, TokenID: audit.Credential(pr.Actor), Action: audit.TokenExchanged,
		ResourceKind: "token", ResourceID: claims.Jti, IP: r.IP,
		Detail: map[string]any{"aud": aud, "alcances": len(scopes), "proyectos_fuera": ProjectsIn(scopes) - ProjectsIn(strings.Fields(claims.Scope)), "dpop": jkt != "", "vence": time.Unix(claims.Exp, 0).UTC().Format(time.RFC3339)}})
	typ, issued := "Bearer", TypeAccessToken
	if jkt != "" {
		typ = "DPoP"
	}
	if r.RequestedTokenType == TypeJWT {
		issued = TypeJWT
	}
	return ExchangeResponse{AccessToken: tok, IssuedTokenType: issued, TokenType: typ, ExpiresIn: int(claims.Exp - claims.Iat), Scope: claims.Scope, Frenos: append(stopped, limited...), account: owner.ID.String()}, nil
}

func writeJSON(w http.ResponseWriter, status int, v any, cache string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cache)
	if cache == "no-store" {
		w.Header().Set("Pragma", "no-cache")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// HandleToken es POST /oauth/token (intercambio de tokens, RFC 8693).
func (e *Exchanger) HandleToken(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if e.Allow != nil {
		if over, retry, ok := e.Allow(ip); !ok {
			tope.SetRetryAfter(w.Header(), retry)
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "slow_down", "error_description": over}, "no-store")
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": "usa Content-Type: application/x-www-form-urlencoded"}, "no-store")
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": "formulario ilegible"}, "no-store")
		return
	}
	aud := r.PostForm.Get("audience")
	if aud == "" {
		aud = r.PostForm.Get("resource") // RFC 8707
	}
	proofs := r.Header.Values("DPoP")
	if len(proofs) > 1 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_dpop_proof", "error_description": "más de una cabecera DPoP"}, "no-store") // idioma: no: lo lee la API
		return
	}
	req := ExchangeRequest{
		GrantType: r.PostForm.Get("grant_type"), SubjectToken: r.PostForm.Get("subject_token"), SubjectTokenType: r.PostForm.Get("subject_token_type"),
		Audience: aud, Scope: r.PostForm.Get("scope"), Org: r.PostForm.Get("jighub_org"), Project: r.PostForm.Get("jighub_project"), RequestedTokenType: r.PostForm.Get("requested_token_type"), IP: ip,
	}
	if len(proofs) == 1 {
		req.DPoP = proofs[0]
	}
	resp, oe := e.Exchange(r.Context(), req)
	if oe != nil {
		if oe.Code == "invalid_dpop_proof" {
			w.Header().Set("WWW-Authenticate", `DPoP error="invalid_dpop_proof", algs="Ed25519 ES256"`)
		}
		if oe.Code == "temporarily_unavailable" {
			w.Header().Set("Retry-After", "120")
		}
		writeJSON(w, oe.Status, map[string]string{"error": oe.Code, "error_description": oe.Desc}, "no-store")
		return
	}
	if e.Granted != nil && resp.account != "" {
		e.Granted(r.Context(), ip, resp.account)
	}
	writeJSON(w, http.StatusOK, resp, "no-store")
}

// HandleJWKS es GET /.well-known/jwks.json.
func (e *Exchanger) HandleJWKS(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, e.keys.JWKS(r.Context()), "public, max-age=300")
}

// HandleMetadata es GET /.well-known/oauth-authorization-server (RFC 8414).
func (e *Exchanger) HandleMetadata(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                e.Issuer,
		"token_endpoint":                        e.TokenURL(),
		"jwks_uri":                              e.Issuer + "/.well-known/jwks.json",
		"grant_types_supported":                 []string{GrantTokenExchange},
		"response_types_supported":              []string{},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"subject_token_types_supported":         e.subjectTypes(),
		"dpop_signing_alg_values_supported":     []string{AlgEd25519, AlgES256},
		"access_token_signing_alg_values":       []string{AlgEd25519},
	}, "public, max-age=300")
}

func (e *Exchanger) subjectTypes() []string {
	if e.CI != nil {
		return []string{TypeAccessToken, TypeJWT}
	}
	return []string{TypeAccessToken}
}

func clientIP(r *http.Request) string {
	h := r.RemoteAddr
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	return strings.Trim(h, "[]")
}
