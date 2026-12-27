package authz

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// JIGHUB_PROJECT_CREATION decide quién puede hacer llegar código, corridas y cualquier otra acción a jigd. Con `all` (por
// defecto) no cambia nada. Con `admin` solo la administración de la instalación, sus agentes y las tareas propias de jighub:
// hace falta mientras jigd ejecute comandos de un `jig.toml` ajeno.

// CodeClosed es lo que se le dice a quien todavía no puede.
var CodeClosed = textos.OrgBCodigoCerrado.En(idioma.ES)

// codeActions son las acciones de Can que acaban en jigd (o entregan un permiso para escribir o ejecutar en él). `comment` no
// está: comentar vive en jighub; su alcance `note` hacia jigd lo quita el firmado del token (internal/tokens).
var codeActions = map[Action]bool{
	OrgProjectCreate: true, ProjectCreate: true, ProjectPropose: true, ProjectLand: true, ProjectApprove: true,
	ProjectSettings: true, ProjectVisibility: true, ProjectDelete: true,
	ProjectArchive: true, ProjectCredentials: true, ProjectRename: true, ProjectTasksRun: true,
}

// Accounts es lo que hace falta para saber quién responde por una cuenta.
type Accounts interface {
	GetUser(ctx context.Context, id uuid.UUID) (store.User, error)
}

var codeAccounts atomic.Pointer[Accounts]

// RestrictCode pone la restricción de `admin`; nil la quita. La llama quien arma el servidor, con la configuración.
func RestrictCode(accounts Accounts) {
	if accounts == nil {
		codeAccounts.Store(nil)
		return
	}
	codeAccounts.Store(&accounts)
}

// CodeRestricted dice si la instalación tiene puesta la restricción.
func CodeRestricted() bool { return codeAccounts.Load() != nil }

// MayReachJigd dice si detrás de actor hay alguien que puede hacer llegar código, corridas u otras acciones a jigd. Ante un
// fallo de lectura, no. Sirve para negar un acceso; quien con un no hace algo que no se deshace solo (caducar, pausar, dar por
// fallido) pregunta con CheckReachJigd.
//
// No concede nada por sí misma: los permisos de cada acción los sigue decidiendo Can.
func MayReachJigd(ctx context.Context, actor Actor) bool {
	ok, err := CheckReachJigd(ctx, actor)
	if err != nil {
		slog.Error("authz: no se pudo leer la cuenta; no escribe en jig", "error", err)
	}
	return ok
}

// CheckReachJigd es la única decisión sobre JIGHUB_PROJECT_CREATION, y distingue «no puede» (false, nil) de «no pude
// comprobarlo» (false, error). Solo mira actor.ID: la cuenta se lee de la base, y un agente (o su token) vale lo que su
// responsable; una organización no es administradora.
func CheckReachJigd(ctx context.Context, actor Actor) (bool, error) {
	p := codeAccounts.Load()
	if p == nil {
		return true, nil
	}
	// users no tiene seguridad por filas: no hace falta mantenimiento, que con una transacción abierta en ctx mandaría la lectura
	// a otra conexión del pool.
	return reachJigd(ctx, *p, actor)
}

// reachJigd es CheckReachJigd, ya con la restricción puesta, leyendo las cuentas por `from`. Can lee por la consulta de su
// Authorizer: dentro de una transacción es la de la transacción, y pedir otra conexión con sus cerrojos tomados cuelga el pool.
// users no tiene seguridad por filas, así que desde ahí se lee entera.
func reachJigd(ctx context.Context, from Accounts, actor Actor) (bool, error) {
	// Una sesión recortada a una organización no ejerce de administrador de la instalación, aunque la cuenta lo sea.
	if actor.IsAnonymous() || actor.Disabled || Narrowed(ctx, actor.ID) {
		return false, nil
	}
	u, err := from.GetUser(ctx, actor.ID)
	if err == nil && u.Kind == "agent" {
		if u.DisabledAt.Valid || u.ResponsibleUserID == nil {
			return false, nil
		}
		u, err = from.GetUser(ctx, *u.ResponsibleUserID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("authz: comprobar quién puede escribir en jig: %w", err) // idioma: no
	}
	return u.Kind != "agent" && u.IsInstanceAdmin && !u.DisabledAt.Valid, nil
}

type systemKey struct{}

// AsSystem marca una tarea propia de jighub que no actúa por nadie (poner jigd al día con lo que jighub ya decidió). Nunca
// sobre el contexto de una petición.
func AsSystem(ctx context.Context) context.Context { return context.WithValue(ctx, systemKey{}, true) }

// IsSystem dice si ctx es de una de esas tareas.
func IsSystem(ctx context.Context) bool {
	v, _ := ctx.Value(systemKey{}).(bool)
	return v
}
