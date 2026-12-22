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
	case KindSanction, KindAppealResult, KindOrgBlock, KindSecurity:
		return true
	}
	return false
}

// Reader responde si alguien puede leer un proyecto, recordando las respuestas mientras dura una pasada o una petición.
type Reader struct {
	q    store.Querier
	az   *authz.Authorizer
	seen map[[2]uuid.UUID]bool
}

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
	p, err := r.q.GetProjectByID(ctx, project)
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
	return r.Reads(authz.WithSession(ctx, nil), authz.ActorOf(u), project)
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
	} else if kind == string(KindFollowDigest) {
		if needs = followProjects(detail); len(needs) == 0 {
			return false
		}
	}
	for _, p := range needs {
		ok, err := r.Reads(ctx, actor, p)
		if err != nil {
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
	// Para leer un aviso no se vuelve a pedir `project.read` en la lista de permisos del token.
	scope := *t
	scope.Permissions = map[authz.Action]bool{authz.ProjectRead: true}
	actor.Token = &scope
	if len(t.ProjectIDs) == 0 && len(t.OrgIDs) == 0 && len(t.DenyOrgs) == 0 {
		return r.Shows(ctx, actor, kind, project, detail)
	}
	switch {
	case project != nil:
		ok, err := r.Reads(ctx, actor, *project)
		if err != nil {
			slog.Warn("notify: no se pudo comprobar el permiso de un aviso guardado; no se enseña", "error", err)
		}
		return ok && err == nil
	case Kind(kind) == KindFollowDigest: // nombra sus proyectos: tiene que alcanzarlos todos
		return r.Shows(ctx, actor, kind, nil, detail)
	}
	return false
}

// followProjects son los proyectos que nombra un resumen de seguidos.
func followProjects(detail []byte) []uuid.UUID {
	var d struct {
		Projects []uuid.UUID `json:"proyectos"`
	}
	_ = json.Unmarshal(detail, &d)
	return d.Projects
}
