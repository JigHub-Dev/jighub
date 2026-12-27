package notify

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un aviso de un proyecto lleva su contenido (título, extracto, enlace): solo llega, y solo se sigue enseñando, a quien puede
// leer el proyecto en ese momento. Tener la propuesta abierta o haber sido mencionado no basta si después el proyecto pasó a
// privado o la persona dejó de estar. Se comprueba al repartir (Hub), al enseñar lo guardado (web y API) y al enviar el correo.

// AboutAccount dice los avisos que llegan aunque no se pueda leer el proyecto: hablan de la propia cuenta (una sanción, el
// resultado de su apelación, un bloqueo, su seguridad), que es justo lo que puede haberle quitado el acceso.
func AboutAccount(kind Kind) bool {
	switch kind {
	case KindSanction, KindAppealResult, KindOrgBlock, KindSecurity, KindTakedown, KindTakedownResult, KindReportReviewed:
		return true
	}
	return false
}

// landOnly dice los avisos cuyo contenido es de quien puede entrar cambios y no de cualquiera que lea el proyecto: el de
// dependencias nombra paquetes con un fallo sin arreglar, el de análisis cuenta fallos de seguridad del código y el de la cola
// de agentes dice quién trabaja en qué.
func landOnly(kind Kind) bool {
	return kind == KindDependency || kind == KindAnalysis || kind == KindQueue || kind == KindRuleSkipped || kind == KindPassRequest
}

// alsoNeeds es el permiso que, además de leer el proyecto, pide el contenido de un aviso de esa clase; vacío, ninguno. El de lo
// que espera aprobación (KindHeld) cuenta textos que solo ve quien modera.
func alsoNeeds(kind Kind) authz.Action {
	switch {
	case landOnly(kind):
		return authz.ProjectLand
	case kind == KindHeld:
		return authz.ProjectSettings
	}
	return ""
}

// Reader responde si alguien puede leer un proyecto, recordando las respuestas mientras dura una pasada o una petición.
type Reader struct {
	q    store.Querier
	az   *authz.Authorizer
	seen map[[2]uuid.UUID]bool

	loaded map[uuid.UUID]store.Project // lo leído de una vez (Load)

	unchecked bool
}

// Unchecked dice si Shows o ShowsToToken dejaron fuera algún aviso porque no se pudo comprobar su permiso: a quien lee la lista
// hay que decírselo, que le puede faltar alguno.
func (r *Reader) Unchecked() bool { return r.unchecked }

// NewReader crea un Reader. No se guarda: los permisos cambian.
func NewReader(q store.Querier) *Reader {
	return &Reader{q: q, az: authz.New(q), seen: map[[2]uuid.UUID]bool{}}
}

// Reads pregunta por el permiso de lectura de ahora. ctx lleva la sesión de la petición si quien se pregunta es quien la hace;
// para preguntar por otra persona hay que quitarla (authz.WithSession(ctx, nil)). Un proyecto que ya no existe no se lee; un
// fallo al preguntar se devuelve y quien llama decide, sin darlo por permitido.
func (r *Reader) Reads(ctx context.Context, actor authz.Actor, project uuid.UUID) (bool, error) {
	k := [2]uuid.UUID{actor.ID, project}
	if ok, done := r.seen[k]; done {
		return ok, nil
	}
	p, err := r.project(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	d, err := r.az.Decide(ctx, actor, authz.ProjectRead, authz.ProjectRes(p))
	if err != nil {
		return false, err
	}
	r.seen[k] = d.Allowed
	return d.Allowed, nil
}

// User es Reads para una cuenta que no está haciendo la petición.
func (r *Reader) User(ctx context.Context, user, project uuid.UUID) (bool, error) {
	u, err := r.q.GetUser(ctx, user)
	if err != nil {
		return false, err
	}
	return r.Reads(authz.WithoutOrigin(authz.WithSession(ctx, nil)), authz.ActorOf(u), project)
}

// Sees es Reads para el contenido de un aviso de esa clase: algunas piden además otro permiso (alsoNeeds).
func (r *Reader) Sees(ctx context.Context, actor authz.Actor, kind string, project uuid.UUID) (bool, error) {
	ok, err := r.Reads(ctx, actor, project)
	need := alsoNeeds(Kind(kind))
	if !ok || err != nil || need == "" {
		return ok, err
	}
	p, err := r.project(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	d, err := r.az.Decide(ctx, actor, need, authz.ProjectRes(p))
	return err == nil && d.Allowed, err
}

// UserSees es Sees para una cuenta que no está haciendo la petición.
func (r *Reader) UserSees(ctx context.Context, user uuid.UUID, kind string, project uuid.UUID) (bool, error) {
	u, err := r.q.GetUser(ctx, user)
	if err != nil {
		return false, err
	}
	return r.Sees(authz.WithoutOrigin(authz.WithSession(ctx, nil)), authz.ActorOf(u), kind, project)
}

// Shows dice si un aviso guardado se le puede seguir enseñando: el de un proyecto, si lo lee; el resumen de las cuentas que
// sigue, si lee todos los proyectos que nombra, y si no nombra ninguno (los guardados antes de anotarlos) no hay con qué
// comprobarlo y no se enseña. Ante un fallo, tampoco.
func (r *Reader) Shows(ctx context.Context, actor authz.Actor, kind string, project *uuid.UUID, detail []byte) bool {
	if AboutAccount(Kind(kind)) {
		return true
	}
	var needs []uuid.UUID
	if project != nil {
		needs = []uuid.UUID{*project}
		if kind == string(KindPath) { // el de una función puede nombrar en su texto a quién la usa (internal/pathwatch)
			needs = append(needs, followProjects(detail)...)
		}
		if kind == string(KindAffected) { // habla de dos proyectos: sin saber cuál es el otro, no se enseña
			source := followProjects(detail)
			if len(source) == 0 {
				return false
			}
			needs = append(needs, source...)
		}
	} else if kind == string(KindFollowDigest) || kind == string(KindDayDigest) {
		if needs = followProjects(detail); len(needs) == 0 {
			return false
		}
	}
	for _, p := range needs {
		ok, err := r.Sees(ctx, actor, kind, p)
		if err != nil {
			r.unchecked = true
			slog.Warn("notify: no se pudo comprobar el permiso de un aviso guardado; no se enseña", "error", err)
		}
		if !ok {
			return false
		}
	}
	return true
}

// ShowsToToken es Shows para quien pide sus avisos por la API con un token que ya tiene permiso para leerlos (`user.read`): a
// qué proyectos y organizaciones llega el token sigue mandando. Un token limitado a proyectos u organizaciones, o al que una
// organización no dio su aprobación, solo ve lo que se puede atar a proyectos que alcanza: ni los avisos de la cuenta se libran.
func (r *Reader) ShowsToToken(ctx context.Context, actor authz.Actor, kind string, project *uuid.UUID, detail []byte) bool {
	t := actor.Token
	if t == nil {
		return r.Shows(ctx, actor, kind, project, detail)
	}
	// Para leer un aviso no se vuelve a pedir `project.read` en la lista de permisos del token; lo que algunos avisos piden
	// además (alsoNeeds) sí tiene que estar en ella.
	scope := *t
	scope.Permissions = map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: t.Permissions[authz.ProjectLand],
		authz.ProjectSettings: t.Permissions[authz.ProjectSettings]}
	// El techo de una aprobación sin instalar solo acota permisos: no deja sin avisos a los tokens que ya había. Se filtra
	// sobre un mapa nuevo, que el del token lo siguen usando las demás comprobaciones de la petición.
	scope.Ceilings = map[uuid.UUID]authz.Ceiling{}
	for org, c := range t.Ceilings {
		if !c.ScopesOnly {
			scope.Ceilings[org] = c
		}
	}
	actor.Token = &scope
	if len(t.ProjectIDs) == 0 && len(t.OrgIDs) == 0 && len(t.DenyOrgs) == 0 && t.Only == nil && len(scope.Ceilings) == 0 {
		return r.Shows(ctx, actor, kind, project, detail)
	}
	switch {
	case Kind(kind) == KindAffected, Kind(kind) == KindPath && len(followProjects(detail)) > 0: // todos los que nombra
		return r.Shows(ctx, actor, kind, project, detail)
	case project != nil:
		ok, err := r.Sees(ctx, actor, kind, *project)
		if err != nil {
			r.unchecked = true
			slog.Warn("notify: no se pudo comprobar el permiso de un aviso guardado; no se enseña", "error", err)
		}
		return ok && err == nil
	case Kind(kind) == KindFollowDigest, Kind(kind) == KindDayDigest: // nombra sus proyectos: tiene que alcanzarlos todos
		return r.Shows(ctx, actor, kind, nil, detail)
	}
	return false
}

// followProjects son los proyectos que nombra un resumen de seguidos o del día.
func followProjects(detail []byte) []uuid.UUID {
	var d struct {
		Projects []uuid.UUID `json:"proyectos"`
	}
	_ = json.Unmarshal(detail, &d)
	return d.Projects
}
