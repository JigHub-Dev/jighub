// Package jigdauth es el emisor de tokens de jighub hacia jigd cuando habla por red: firma un JWT RFC 9068 (Ed25519, 5 minutos)
// ligado a la clave DPoP del cliente con las mismas claves que publica en su JWKS. Es jighub quien emite, así que no hace falta
// pasar por /oauth/token.
//
// El de importar es del servicio y es el único que lleva `all:admin` por una importación: tiene su propio camino (importar.go).
//
// Hay dos identidades y ninguna otra:
//
//   - El de una persona (o agente): para escribir en un proyecto (`land`, `trunk`, `approve`, `note` o `admin`), con el alcance
//     de una sola clase en ese proyecto. El emisor lo da solo si quien hace la petición es esa cuenta y puede hacerlo en ese proyecto
//     con las reglas de jighub (authz.Can, que incluye los límites de su token de API).
//   - El de la identidad de servicio `jighub`: para leer, crear proyectos y administrarlos (espejo, visibilidad, cuota). Nunca
//     entra cambios ni aprueba, y nunca declara autores. De los troncos solo puede cerrar el de una propuesta que jighub ya retiró
//     (`project:<nombre>:trunk_close`, que jig no deja usar para nada más).
//
// Qué operación pide qué está en internal/jigd (alcances.go). Ante la duda, no se emite.
package jigdauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/scope"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// ServiceHandle es el nombre con el que jighub se presenta cuando actúa por su cuenta.
const ServiceHandle = "jighub"

// Accounts es lo que el emisor lee para decidir (lo cumple *store.Queries).
type Accounts interface {
	GetUser(ctx context.Context, id uuid.UUID) (store.User, error)
	GetUserByHandle(ctx context.Context, handle string) (store.User, error)
	ListProjectsByJigdName(ctx context.Context, jigdProject string) ([]store.Project, error)
	ProposalTrunkRetired(ctx context.Context, arg store.ProposalTrunkRetiredParams) (bool, error)
	GetImport(ctx context.Context, id uuid.UUID) (store.ProjectImport, error)
	GetImportWrite(ctx context.Context, importID uuid.UUID) (store.ProjectImportWrite, error)
	GetMirror(ctx context.Context, id uuid.UUID) (store.ProjectMirror, error)
	GetProjectByID(ctx context.Context, id uuid.UUID) (store.Project, error)
}

// proposalTrunk son los nombres que jighub da a los troncos de sus propuestas (proposals.TrunkName).
var proposalTrunk = regexp.MustCompile(`^propuesta/[1-9][0-9]*(-r[1-9][0-9]*)?$`)

// Issuer emite los tokens. El anillo de claves llega después de crear el servidor web (SetKeys): lo crea él.
type Issuer struct {
	Iss string // origen público de jighub (JIGHUB_BASE_URL)
	Aud string // el `aud` que espera jigd (su `audience`)
	// Accounts y Authz deciden los tokens de persona; sin ellos no se emite ninguno.
	Accounts Accounts
	Authz    *authz.Authorizer
	// ImportDir es JIGHUB_IMPORT_DIR como ruta absoluta, la misma que usa onboarding; vacío, no se firma ningún `git_import`.
	ImportDir string

	keys atomic.Pointer[tokens.Keyring]
	now  func() time.Time
}

// SetKeys entrega el anillo de claves de firma.
func (i *Issuer) SetKeys(k *tokens.Keyring) { i.keys.Store(k) }

// personActions es, por clase de jig, lo que la persona tiene que poder hacer en el proyecto. `admin` es el suelo: quien borra o
// publica un proyecto ya pasó antes por una regla más estricta. `note` es la copia de una revisión posterior y pide lo mismo que
// revisar; el intercambio de tokens (internal/tokens) no la da a nadie.
var personActions = map[string]authz.Action{
	scope.Land:    authz.ProjectLand,
	scope.Note:    authz.ProjectLand,
	scope.Trunk:   authz.ProjectLand,
	scope.Approve: authz.ProjectApprove,
	scope.Admin:   authz.ProjectSettings,
}

// Token implementa jigd.Auth.
func (i *Issuer) Token(ctx context.Context, r jigd.TokenRequest) (string, time.Time, error) {
	k := i.keys.Load()
	if k == nil {
		return "", time.Time{}, errors.New("el anillo de claves todavía no está listo")
	}
	now := time.Now()
	if i.now != nil {
		now = i.now()
	}
	var c tokens.Claims
	var backer uuid.UUID
	service := tokens.Claims{Sub: ServiceHandle, Handle: ServiceHandle, Kind: "agent"}
	switch {
	case r.GitImport != nil:
		if err := i.gitImport(ctx, r); err != nil {
			return "", time.Time{}, err
		}
		c = service
		c.Exp = now.Add(FolderTTL).Unix()
	case r.GitPush != nil:
		if err := i.gitPush(ctx, r); err != nil {
			return "", time.Time{}, err
		}
		c = service
		c.Exp = now.Add(FolderTTL).Unix()
	case r.Retired != "":
		if err := i.retiredTrunk(ctx, r); err != nil {
			return "", time.Time{}, err
		}
		c = service
	case r.Handle != "":
		var err error
		if c, err = i.personClaims(ctx, r); err != nil {
			return "", time.Time{}, err
		}
		if actor, ok := authz.ActorFrom(ctx); ok {
			backer = tokens.Backer(actor)
		}
	case !serviceScope(r.Scope) || r.ActAs != "":
		return "", time.Time{}, refuse(r, "jighub no hace esto por su cuenta: hace falta una persona con permiso en el proyecto")
	default:
		may, err := serviceMayAsk(ctx, r.Scope)
		if err != nil {
			return "", time.Time{}, fmt.Errorf("%w: %w", jigd.ErrUnavailable, err)
		}
		if !may {
			return "", time.Time{}, refuse(r, authz.CodeClosed)
		}
		c = service
	}
	c.Iss, c.Aud, c.ClientID, c.Scope, c.Nbf = strings.TrimRight(i.Iss, "/"), i.Aud, "jighub-server", r.Scope, now.Unix()
	if r.JKT != "" {
		c.Cnf = &tokens.Cnf{JKT: r.JKT}
	}
	tok, c, err := k.Mint(ctx, c, backer, now)
	if errors.Is(err, tokens.ErrNobody) { // hoy no hay quien responda (un agente de organización sin token): negativa, no fallo
		return "", time.Time{}, refuse(r, "nadie responde hoy por este token")
	}
	if err != nil {
		return "", time.Time{}, err
	}
	return tok, time.Unix(c.Exp, 0), nil
}

// retiredTrunk deja al servicio cerrar un tronco y nada más: el alcance es el de esa sola operación y el tronco es de una propuesta,
// en un proyecto que jighub tiene, abierto por jighub y ya dado por cerrado. Ni uno vivo ni uno que alguien creó a mano.
func (i *Issuer) retiredTrunk(ctx context.Context, r jigd.TokenRequest) error {
	refused := refuse(r, "por su cuenta jighub solo cierra el tronco de una propuesta que ya dio por cerrado")
	name, what, ok := projectScope(r.Scope)
	if !ok || what != scope.TrunkClose || r.Handle != "" || r.ActAs != "" || !proposalTrunk.MatchString(r.Retired) || i.Accounts == nil {
		return refused
	}
	ctx = rls.Maintenance(ctx, "emisor de tokens hacia jigd")
	retired, err := i.Accounts.ProposalTrunkRetired(ctx, store.ProposalTrunkRetiredParams{JigdProject: name, Name: r.Retired})
	if err != nil {
		return fmt.Errorf("no se pudo leer el tronco %q: %w", r.Retired, err)
	}
	if !retired {
		return refused
	}
	return nil
}

// personClaims comprueba que la petición es de r.Handle y que esa cuenta puede hacer en ese proyecto lo que pide el alcance.
func (i *Issuer) personClaims(ctx context.Context, r jigd.TokenRequest) (tokens.Claims, error) {
	var none tokens.Claims
	if i.Accounts == nil || i.Authz == nil {
		return none, refuse(r, "este emisor no puede comprobar permisos")
	}
	actor, ok := authz.ActorFrom(ctx)
	if !ok || actor.IsAnonymous() || actor.Handle != r.Handle {
		return none, refuse(r, "la petición no viene de esa cuenta")
	}
	// `revert` pide además leer el mismo proyecto. Es la única pareja que se le da a una persona, y exige también poder leerlo.
	asked, reads := r.Scope, false
	if first, second, two := strings.Cut(r.Scope, " "); two {
		if name, class, ok := projectScope(first); ok && class == scope.Land && second == scope.Project(name, scope.Read) {
			asked, reads = first, true
		}
	}
	name, class, ok := projectScope(asked)
	action, known := personActions[class]
	if class == scope.Reject && r.Withdraw {
		// Retirar: solo desde la sesión, nunca con un token, y sin haber perdido de vista el proyecto. Quién puede retirar ese
		// cambio ya lo comprobó internal/approvals; aquí el alcance no deja aprobar nada.
		if !actor.IsHuman() || actor.Token != nil {
			return none, refuse(r, "solo una persona con su sesión retira un cambio")
		}
		action, known = authz.ProjectPropose, true
	}
	if !ok || !known {
		return none, refuse(r, "jighub no emite a una persona un token con ese alcance")
	}
	if class == scope.Approve && !actor.IsHuman() {
		return none, refuse(r, "solo una persona aprueba")
	}
	// El proyecto se busca por su nombre en jigd, que no es de ninguna organización; authz decide igual con la cuenta.
	ctx = rls.Maintenance(ctx, "emisor de tokens hacia jigd")
	projects, err := i.Accounts.ListProjectsByJigdName(ctx, name)
	if err != nil {
		return none, fmt.Errorf("no se pudo leer el proyecto %q: %w", name, err)
	}
	if len(projects) == 0 {
		return none, refuse(r, "jighub no tiene ese proyecto")
	}
	// Ni una fila en duda cuyo nombre ya es de otra (decide la otra) ni una desligada.
	projects = slices.DeleteFunc(projects, func(p store.Project) bool { return p.JigdDoubtTaken || p.JigdUnlinkedName != nil })
	if len(projects) == 0 {
		return none, refuse(r, "jighub no tiene ese proyecto")
	}
	u, err := i.Accounts.GetUser(ctx, actor.ID)
	if err != nil {
		return none, fmt.Errorf("no se pudo leer la cuenta: %w", err)
	}
	// Quien pide puede llevar minutos en marcha (una cola, un cerrojo): decide la cuenta de ahora, no la de cuando entró.
	now := authz.ActorOf(u)
	now.Token = actor.Token
	for _, p := range projects {
		if p.JigdDoubtMs != nil { // nadie escribe en jig, tampoco su dueño, hasta que se diga si es el mismo proyecto
			return none, refuse(r, "el proyecto está en espera de que alguien diga si es el mismo")
		}
		if !i.Authz.Can(ctx, now, action, authz.ProjectRes(p)) || reads && !i.Authz.Can(ctx, now, authz.ProjectRead, authz.ProjectRes(p)) {
			return none, refuse(r, "no tienes permiso para esto en el proyecto")
		}
	}
	if u.Handle != r.Handle || u.DisabledAt.Valid {
		return none, refuse(r, "la cuenta no puede escribir")
	}
	c := tokens.AccountClaims(ctx, i.Accounts, u)
	if r.ActAs != "" {
		if class != scope.Land && class != scope.Trunk {
			return none, refuse(r, "solo al entrar un cambio se declara su autor")
		}
		author, err := i.Accounts.GetUserByHandle(ctx, r.ActAs)
		if err != nil || author.Handle != r.ActAs {
			return none, refuse(r, "quien escribió el cambio no es una cuenta de esta instalación")
		}
		c.ActAs = author.Handle
	}
	return c, nil
}

// projectScope lee un alcance de una sola clase sobre un solo proyecto (`project:<nombre>:<clase>`).
func projectScope(s string) (name, class string, ok bool) {
	rest, ok := strings.CutPrefix(s, "project:")
	if !ok || strings.ContainsAny(s, " \t\n") {
		return "", "", false
	}
	name, class, ok = strings.Cut(rest, ":")
	return name, class, ok && scope.ValidProject(name)
}

// serviceScope dice si s es uno de los alcances que la identidad de servicio puede pedir.
func serviceScope(s string) bool {
	switch s {
	case scope.All(scope.Read), scope.All(scope.Read) + " " + scope.All(scope.Create): // leer y copiar un proyecto
		return true
	}
	// Fijar la cuota de un proyecto pide además `all:admin` a jig (que quien administra un proyecto no suba su propio tope).
	s, quota := strings.CutSuffix(s, " "+scope.All(scope.Admin))
	_, class, ok := projectScope(s)
	return ok && (class == scope.Admin || (class == scope.Create || class == scope.Jobs) && !quota)
}

// serviceMayAsk aplica a la identidad de servicio el cierre del código (authz/codigo.go): sus tokens no pasan por authz.Can, así
// que uno que escriba solo sale para la administración o para una tarea de jighub. La cuota de disco la decide jighub.
func serviceMayAsk(ctx context.Context, s string) (bool, error) {
	if !authz.CodeRestricted() || authz.IsSystem(ctx) || s == scope.All(scope.Read) || strings.HasSuffix(s, " "+scope.All(scope.Admin)) {
		return true, nil
	}
	who, ok := authz.ActorFrom(ctx)
	if !ok {
		return false, nil
	}
	return authz.CheckReachJigd(ctx, who)
}

// refuse es la negativa del emisor, con la forma de un `Forbidden` de jigd para que quien llama la trate igual.
func refuse(r jigd.TokenRequest, why string) error {
	d, _ := json.Marshal(map[string]string{"reason": jigd.ReasonNoRole, "needed": r.Scope})
	return &jigd.Error{Op: "token", Code: "Forbidden", Message: why, Details: d}
}

var _ jigd.Auth = (*Issuer)(nil)
