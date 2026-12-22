package jigd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"sync/atomic"
	"time"
)

// Crear, traer y borrar proyectos (docs/PROTOCOLO.md de jig). `project_create` crea uno cuyo `@1` son los archivos que viajan en la
// petición (clase `create`); `git_import` lo crea desde un repositorio git que ya está en el disco del servidor (clase `admin`, con ruta
// absoluta: jighub y jigd tienen que ver la misma carpeta) y `import_status` dice cómo va; `project_delete` lo borra, tras tomar un
// respaldo (clase `admin` del proyecto).
func init() {
	readOnlyOps["project_info"] = true
	readOnlyOps["import_status"] = true
	for op := range importOps {
		writeOps[op] = true
	}
	writeOps["project_create"] = true
	writeOps["project_delete"] = true
}

// importOps son las operaciones que crean un proyecto desde el disco de jigd: tardan (importTimeout). jighub las envía siempre a
// petición de una persona con permiso de crear proyectos en la organización. Por red piden `project:<nombre>:create`, con el que jig
// solo lee del disco las carpetas de `[intake] import_roots`.
var importOps = map[string]bool{"git_import": true}

// importTimeout es el plazo de `git_import`: el servidor lee todo el repositorio y escribe cada @N antes de contestar.
const importTimeout = 45 * time.Minute

// deleteTimeout es el plazo de `project_delete`: antes de borrar, el servidor toma y verifica un respaldo.
const deleteTimeout = 15 * time.Minute

type reqIDKey struct{}

// WithRequestID fija el `id` de la petición que haga Call con este contexto. Un `id` repetido en `project_create` y `git_import` hace que
// jigd compruebe el estado y devuelva la respuesta de la primera vez: es lo que permite reintentar una importación sin duplicarla.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, reqIDKey{}, id)
}

// reqSeq numera las peticiones de todos los clientes del proceso.
var reqSeq atomic.Uint64

// idPrefix distingue las peticiones de este proceso de las de otros. jigd recuerda la respuesta de `start`, `release`, `sync` y
// compañía por `id` (sin mirar los argumentos ni quién la pide): un contador que empieza en 1 en cada arranque devolvería, tras
// reiniciar jighub, la carpeta de otra petición en lugar de hacer la nueva.
var idPrefix = func() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read no devuelve error desde Go 1.24
	return "jh-" + hex.EncodeToString(b[:]) + "-"
}()

// RequestID es el `id` que puso WithRequestID, o "". Lo usa quien imita a jigd en las pruebas.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(reqIDKey{}).(string)
	return id
}

func (c *Client) requestID(ctx context.Context) string {
	if id := RequestID(ctx); id != "" {
		return id
	}
	return idPrefix + strconv.FormatUint(reqSeq.Add(1), 10)
}

// Created es lo que contesta `project_create`.
type Created struct {
	Project string `json:"project"`
	Tx      uint64 `json:"tx"`
	Files   int    `json:"files"`
}

// ProjectCreate crea el proyecto con un `@1` que tiene exactamente `files` (ruta relativa → texto). `human` y `agent` dicen quién lo
// pidió; vacíos, `@1` queda a nombre de la identidad del token (o de `jig` por el socket).
func (c *Client) ProjectCreate(ctx context.Context, project string, files map[string]string, human, agent string) (Created, error) {
	list := make([]map[string]any, 0, len(files))
	for _, path := range slices.Sorted(maps.Keys(files)) {
		list = append(list, map[string]any{"path": path, "content": files[path]})
	}
	args := map[string]any{"project": project, "files": list}
	if human != "" {
		args["human"] = human
	}
	if agent != "" {
		args["agent"] = agent
	}
	var out Created
	err := c.Call(ctx, "project_create", args, &out)
	return out, err
}

// GitImported es lo que contesta `git_import`.
type GitImported struct {
	Project          string   `json:"project"`
	Branch           string   `json:"branch"`
	Commits          int      `json:"commits"`
	Files            int      `json:"files"`
	Head             string   `json:"head"`
	Tx               uint64   `json:"tx"`
	History          bool     `json:"history"`
	ManifestChecked  int      `json:"manifest_checked"`
	ManifestMismatch int      `json:"manifest_mismatch_count"`
	SubmodulesSkiped []string `json:"submodules_skipped"`
	Ms               int64    `json:"ms"`
	// Excluded es lo que jig dejó fuera por no ser código fuente (los primeros); ExcludedCount, cuántos en total.
	Excluded      []ExcludedFile `json:"excluded"`
	ExcludedCount int            `json:"excluded_count"`
}

// ExcludedFile es un archivo que una importación dejó fuera y por qué.
type ExcludedFile struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// GitImport crea el proyecto desde la rama `branch` del repositorio git `repo` (ruta absoluta en el disco de jigd). Con `history` hay un
// `@N` por confirmación de primer padre; sin ella, un solo `@1` con el árbol de la punta.
func (c *Client) GitImport(ctx context.Context, project, repo, branch string, history bool) (GitImported, error) {
	args := map[string]any{"project": project, "repo": repo, "history": history}
	if branch != "" {
		args["branch"] = branch
	}
	var out GitImported
	err := c.Call(ctx, "git_import", args, &out)
	return out, err
}

// ImportStatus es cómo va un `git_import`. State: `importing`, `done`, `failed` (con Error) o `unknown`. Done y Total son
// confirmaciones ya escritas como `@N`; el avance vive en la memoria de jigd, así que tras reiniciarlo solo viene State.
type ImportStatus struct {
	State string `json:"state"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// ImportStatus pregunta, por otra conexión, por el `git_import` del proyecto.
func (c *Client) ImportStatus(ctx context.Context, project string) (ImportStatus, error) {
	var out ImportStatus
	err := c.Call(ctx, "import_status", map[string]any{"project": project}, &out)
	return out, err
}

// Deleted es lo que contesta `project_delete`: el respaldo que quedó, por qué no quedó (BackupSkipped, "over_cap" si no cabía en
// el tope del servidor) y los restos que no se pudieron borrar. Cuando se lee, el proyecto ya está borrado: por eso leerlo no falla
// nunca y lo que venga con otra forma queda sin confirmar.
type Deleted struct {
	Backup        Backup
	BackupSkipped string
	Warnings      []string
}

// Backup es el respaldo que jig dice haber guardado al borrar.
type Backup struct {
	Bytes     *int64 `json:"bytes"`
	ExpiresMs int64  `json:"expires_ms"` // hasta cuándo lo guarda, en ms desde 1970; 0 (jig manda nulo) si no caduca
	Raw       string `json:"-"`          // lo que mandó jig si fue un texto (uno anterior manda la ruta): no confirma nada
}

// Confirmed dice si jig confirmó el respaldo con su forma: `{bytes, expires_ms}`.
func (b Backup) Confirmed() bool { return b.Bytes != nil }

// String es lo que se anota en el registro y en la auditoría.
func (b Backup) String() string {
	switch {
	case b.Confirmed() && b.ExpiresMs == 0:
		return "sin caducidad"
	case b.Confirmed():
		return "hasta " + time.UnixMilli(b.ExpiresMs).UTC().Format(time.RFC3339)
	case b.Raw != "":
		return b.Raw
	}
	return "sin confirmar"
}

// UnmarshalJSON nunca devuelve error (ver Deleted).
func (d *Deleted) UnmarshalJSON(raw []byte) error {
	var f map[string]json.RawMessage
	_ = json.Unmarshal(raw, &f)
	*d = Deleted{}
	if json.Unmarshal(f["backup"], &d.Backup.Raw) != nil && json.Unmarshal(f["backup"], &d.Backup) != nil {
		d.Backup = Backup{}
	}
	_ = json.Unmarshal(f["backup_skipped"], &d.BackupSkipped)
	_ = json.Unmarshal(f["warnings"], &d.Warnings)
	return nil
}

// ProjectDelete borra el proyecto en jigd, sin vuelta atrás. `confirm` es su nombre escrito otra vez.
func (c *Client) ProjectDelete(ctx context.Context, project, confirm, agent string) (Deleted, error) {
	args := map[string]any{"project": project, "confirm": confirm}
	if agent != "" {
		args["agent"] = agent
	}
	var out Deleted
	err := c.Call(ctx, "project_delete", args, &out)
	return out, err
}

// BusyFolders son las carpetas ocupadas que hicieron que `project_delete` se negara (nil si fue por otra cosa).
func BusyFolders(err error) []string {
	var e *Error
	if !errors.As(err, &e) || e.Code != "Conflict" {
		return nil
	}
	var d struct {
		Reason  string            `json:"reason"`
		Folders []json.RawMessage `json:"folders"`
	}
	if json.Unmarshal(e.Details, &d) != nil || d.Reason != "busy_folders" {
		return nil
	}
	out := make([]string, 0, len(d.Folders))
	for _, raw := range d.Folders { // el nombre suelto o un objeto con `folder`
		var name string
		if json.Unmarshal(raw, &name) != nil {
			var o struct {
				Folder string `json:"folder"`
			}
			_ = json.Unmarshal(raw, &o)
			name = o.Folder
		}
		if name != "" {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		out = append(out, "una carpeta")
	}
	return out
}

// IsBusy dice si jigd contestó que está ocupado con eso mismo.
func IsBusy(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "Busy"
}

// IsConflict dice si el error es un Conflict de jigd (por ejemplo, un proyecto con ese nombre ya existe).
func IsConflict(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "Conflict"
}
