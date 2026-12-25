// Package tasks son las tareas en runners (docs/diseno/TAREAS-EN-RUNNERS.md): órdenes declaradas en `jig.toml` que las
// máquinas del proyecto ejecutan. Nada corre en el servidor: jighub lee las definiciones, guarda secretos y resultados.
//
// CONTRATO ENTRE LAS DOS PARTES. Cada archivo tiene un solo escritor.
//
// Parte A (definiciones, aceptación, secretos, tapado): contrato.go, define.go, accept.go, secrets.go, mask.go. Declara los
// tipos Jig, Definition, Param, Defs, Masker, Secrets, SecretInfo, Acceptance, RunnerInfo, Delivery, LastRun y RunViews.
// Parte B (ejecuciones): runs.go, triggers.go, delivery.go, files.go, sweep.go. No redeclara ninguno de esos nombres; sus
// topes (registro, archivos, ejecuciones esperando) los declara B.
//
// Lo que B usa de A, con sus firmas exactas:
//
//	Load(ctx context.Context, jig Jig, jigdProject string, tx uint64) (Defs, error)   // tx 0: la punta del tronco principal
//	(Defs) Find(name string) (Definition, bool)
//	(Definition) Runnable() error                                   // nil si se puede lanzar (Problem vacío)
//	(Definition) HasSecrets() bool
//	(Definition) Fingerprint() string
//	(Definition) Triggered(event string) bool                       // EventLand, EventGreen, EventRelease
//	(Definition) Due(now time.Time) (slot time.Time, ok bool)       // horario `at`/`days`: la última hora prevista <= now, de hoy
//	(Definition) Env(given map[string]string) (map[string]string, error) // PARAM_X=valor; rechaza parámetros desconocidos
//	NewSecrets(pool *pgxpool.Pool, q store.Querier, az *authz.Authorizer, master []byte) *Secrets
//	(*Secrets) CanAdmin(ctx context.Context, actor authz.Actor, p store.Project) bool       // persona que administra
//	(*Secrets) CanRun(ctx context.Context, actor authz.Actor, p store.Project, d Definition) bool // ejecutar o repetir
//	(*Secrets) Accepted(ctx context.Context, projectID uuid.UUID, d Definition) (bool, error) // sin secretos: true
//	(*Secrets) For(ctx context.Context, del Delivery) (map[string]string, error)
//	(*Secrets) Approved(ctx context.Context, projectID uuid.UUID, task, fingerprint string) (bool, error) // lo automático
//	(*Secrets) Masker(ctx context.Context, run store.TaskRun) (*Masker, error)
//	(*Masker) Mask(data []byte) []byte            // líneas enteras
//	(*Masker) MaskString(s string) string
//	(*Masker) Contains(data []byte) bool          // un archivo que contenga un secreto tal cual no se guarda
//
// Lo que For comprueba: la definición es la de `@N` de la ejecución (B la vuelve a cargar con Load), la tarea nombra los
// secretos, un administrador aceptó ESA huella, la máquina es del proyecto, no está revocada y está autorizada para
// secretos, y todos los secretos nombrados existen. B deja la línea de auditoría `task.secrets.delivered` junto con lo
// entregado. Lo que comprueba B
// ANTES de llamar: la máquina demostró su clave (DPoP sobre el buzón), es la que jig dice que tiene el trabajo
// (job_status) y a esa ejecución no se le habían entregado ya (una sola vez).
//
// Secretos y derivados: todo va por `project_id`; un derivado es otro proyecto y no tiene nada del original.
//
// WEB. La parte A pinta la pestaña «Tareas» (GET /{org}/{proj}/tareas) y la de secretos (/{org}/{proj}/tareas/secretos),
// y registra esas rutas y las de aceptar y autorizar máquinas. B escribe en internal/web/ejecuciones.go:
//
//	func (s *Server) wireTaskRuns()                        // lo llama New() antes de routes(), después de crear s.taskSecrets
//	func (s *Server) routesTaskRuns(g, p *http.ServeMux)   // lo llama routes(): p es el mux de proyecto, g el global
//
// Campos de web.Server que ya existen (los declara A en server.go): `taskSecrets *tasks.Secrets` (lo crea A) y
// `taskRuns tasks.RunViews` (lo rellena wireTaskRuns; si queda nil la pestaña no enseña «última ejecución»). Si B necesita
// otro estado en Server, lo guarda en el campo `taskState any` para no tocar server.go.
//
// El botón «Ejecutar» de la pestaña envía POST /{org}/{proj}/tareas/ejecutar (lo registra y atiende B) con los campos `task`,
// `tx` (el @N que se enseñó) y `param.<nombre>` por cada parámetro. Las demás rutas de B van bajo
// /{org}/{proj}/tareas/ejecuciones[/{id}…].
//
// El buzón de la máquina va en g bajo OutboxPrefix: server.go ya lo exime de la comprobación de origen (se autentica con
// token y DPoP, sin cookie) y le sube el tope de cuerpo. En modo cloud esas peticiones llegan SIN organización en el
// contexto: B fija la suya (rls.Maintenance para saber de quién es la ejecución y después rls.WithOrg).
//
// JIGD. `task_list` la declara A (jigd/tareas_definiciones.go) y ya queda registrada en readOnlyOps y en opScopes como
// lectura: no hace falta añadirla en alcances.go.
//
// AUDITORÍA. Las acciones `task.*` están en internal/audit/tareas.go (de A), incluidas TaskRunRequested y TaskRunCanceled
// para B.
package tasks

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// OutboxPrefix es la ruta del buzón de las máquinas (secretos, registro y archivos de una ejecución).
const OutboxPrefix = "/hooks/tareas/"

// Jig es lo que las definiciones piden a jig; *jigd.Client lo cumple.
type Jig interface {
	TaskList(ctx context.Context, project string, tx uint64) (jigd.TaskList, error)
}

// Delivery es una petición de secretos que la parte B ya comprobó (clave demostrada, trabajo tomado por esa máquina).
type Delivery struct {
	Project  store.Project
	Task     Definition // la del @N de la ejecución
	RunnerID uuid.UUID
	RunID    uuid.UUID
	IP       string
}

// LastRun es lo que la pestaña «Tareas» enseña de la última ejecución de una tarea. Lo rellena la parte B.
type LastRun struct {
	Label string // estado en palabras: «bien», «falló», «esperando máquina»…
	Tx    uint64
	At    time.Time
	URL   string // la página de la ejecución
}

// RunViews es lo que la pestaña pide a las ejecuciones: la última de cada tarea, por nombre.
type RunViews interface {
	Latest(ctx context.Context, p store.Project) (map[string]LastRun, error)
}
