package jigd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"jighub/internal/tapado"
)

func errorsAs(err error, target any) bool { return errors.As(err, target) }

// Lo que sigue es lo que jighub lee de jigd para lo «vivo»: el tablero (`board`), el verificador completo (`verify_status`
// con su historia, pruebas inestables y estadísticas), las aprobaciones y la salud. Está aparte de reads.go para que quien
// toque las lecturas de código no choque con esto. Las formas salen de respuestas reales (docs/diseno/MODELO-JIG-PARA-LA-WEB.md §2).

// BoardFolder es una carpeta tal como la ve `board`: con la distancia al tronco y el tiempo parada.
type BoardFolder struct {
	AgeS      int64    `json:"age_s"`
	Agent     string   `json:"agent"`
	BaseTx    uint64   `json:"base_tx"`
	Behind    int      `json:"behind"`
	Files     int      `json:"files"`
	Folder    string   `json:"folder"`
	IdleS     int64    `json:"idle_s"`
	Paths     []string `json:"paths"`
	PathsMore int      `json:"paths_more"`
	Task      string   `json:"task"`
	Presence
}

// HotZone es una zona (un directorio del árbol) que dos o más carpetas tocan a la vez (solo avisa).
type HotZone struct {
	Zone    string      `json:"zone"`
	Folders []HotFolder `json:"folders"`
}

// HotFolder es una de las carpetas de una zona caliente.
type HotFolder struct {
	Folder string `json:"folder"`
	Agent  string `json:"agent"`
}

// RecentZone es la actividad reciente de una zona del árbol.
type RecentZone struct {
	Zone       string `json:"zone"`
	Changes    int    `json:"changes"`
	LastTx     uint64 `json:"last_tx"`
	LastAgent  string `json:"last_agent"`
	LastMotive string `json:"last_motive"`
}

// Concern es una nota de revisión con reparos (`review-concern`) abierta.
type Concern struct {
	ID   string `json:"id"`
	By   string `json:"by"`
	Text string `json:"text"`
	Tx   uint64 `json:"tx"`
	Time int64  `json:"time_unix_ms"`
	// Responsible es quien responde por el cambio observado (P13).
	Responsible *Responsibility `json:"responsible"`
}

// ApprovalCounts son los totales de aprobaciones del tablero.
type ApprovalCounts struct {
	Approved int `json:"approved"`
	Blocked  int `json:"blocked"`
	Pending  int `json:"pending"`
}

// Board es la respuesta de `board`.
type Board struct {
	Project   string         `json:"project"`
	NowMs     int64          `json:"now_ms"`
	Folders   []BoardFolder  `json:"folders"`
	HotZones  []HotZone      `json:"hot_zones"`
	Recent    []RecentZone   `json:"recent"`
	Approvals ApprovalCounts `json:"approvals"`
	Concerns  []Concern      `json:"-"` // llegan por `concerns`; Board las junta
}

// Board devuelve el tablero del proyecto con sus reparos abiertos.
func (c *Client) Board(ctx context.Context, project string) (Board, error) {
	var out Board
	if err := c.Call(ctx, "board", map[string]any{"project": project}, &out); err != nil {
		return out, err
	}
	for i := range out.Folders {
		if b := &out.Folders[i]; b.Folder == "" {
			b.Folder, b.BaseTx = b.ID, b.Base
		}
		out.Folders[i].Task = tapado.Texto(out.Folders[i].Task)
	}
	var notes struct {
		Concerns []Concern `json:"concerns"`
	}
	err := c.Call(ctx, "concerns", map[string]any{"project": project}, &notes)
	out.Concerns = notes.Concerns
	return out, err
}

// Responsible es el cambio al que el verificador atribuye un incidente.
type Responsible struct {
	Agent  string `json:"agent"`
	Folder string `json:"folder"`
	Motive string `json:"motive"`
	Task   string `json:"task"`
	Tx     uint64 `json:"tx"`
}

// Incident es un incidente abierto del verificador.
type Incident struct {
	ID          int64        `json:"id"`
	Reason      string       `json:"reason"`
	OpenedMs    int64        `json:"opened_ms"`
	Green       uint64       `json:"green"`
	Tip         uint64       `json:"tip"`
	Runs        int          `json:"runs"`
	Summary     string       `json:"summary"`
	Suspects    []uint64     `json:"suspects"`
	Tests       []string     `json:"tests"`
	Responsible *Responsible `json:"responsible"`
}

// ParseIncident lee un incidente de un valor JSON que puede ser null.
func ParseIncident(raw json.RawMessage) *Incident {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var in Incident
	if json.Unmarshal(raw, &in) != nil {
		return nil
	}
	return &in
}

// LastRun es la última corrida del verificador.
type LastRun struct {
	OK         bool   `json:"ok"`
	DurationMs int64  `json:"duration_ms"`
	Scope      string `json:"scope"`
	Tip        uint64 `json:"tip"`
	TimeMs     int64  `json:"time_ms"`
}

// IncidentHistory es un incidente ya cerrado (o descartado), con lo que jig sabía de él al cerrarlo. Los que cerró un jig
// anterior a `@150` no traen responsable ni sospechosos.
type IncidentHistory struct {
	Incident
	ClosedMs  int64      `json:"closed_ms"`
	ClosedBy  *uint64    `json:"closed_by"`
	Dismissed *Dismissal `json:"dismissed"`
	RevertTx  *uint64    `json:"revert_tx"`
}

// Dismissal es quién descartó un incidente (`verify_dismiss`) y por qué.
type Dismissal struct {
	Agent  string `json:"agent"`
	Reason string `json:"reason"`
}

// TestHistory es el historial de una prueba que ha fallado.
type TestHistory struct {
	Test        string `json:"test"`
	Fails       int    `json:"fails"`
	FlakyPasses int    `json:"flaky_passes"`
	Consecutive int    `json:"consecutive"`
	LastMs      int64  `json:"last_ms"`
	Unstable    bool   `json:"unstable"`
}

// VerifyStats son los totales del verificador.
type VerifyStats struct {
	Runs          int   `json:"runs"`
	GreenRuns     int   `json:"green_runs"`
	NarrowRuns    int   `json:"narrow_runs"`
	Incidents     int   `json:"incidents"`
	Reverts       int   `json:"reverts"`
	Interactions  int   `json:"interactions"`
	Flaky         int   `json:"flaky"`
	MsBrokenTotal int64 `json:"ms_broken_total"`
}

// VerifyFull es `verify_status` completo.
type VerifyFull struct {
	Enabled     bool              `json:"enabled"`
	Mode        string            `json:"mode"`
	Green       *GreenMark        `json:"green"`
	GreenFull   *GreenMark        `json:"green_full"`
	Incident    *Incident         `json:"-"`
	IncidentRaw json.RawMessage   `json:"incident"`
	RunningRaw  json.RawMessage   `json:"running"`
	Held        []Held            `json:"held"`
	LastRun     *LastRun          `json:"last_run"`
	Reverts     []Revert          `json:"reverts"`
	History     []IncidentHistory `json:"history"`
	TestHistory []TestHistory     `json:"test_history"`
	Flaky       json.RawMessage   `json:"flaky"`
	Stats       VerifyStats       `json:"stats"`
	Tip         uint64            `json:"tip"`
	Unfull      int               `json:"unfull"`
	Unverified  int               `json:"unverified"`
	UpdatedMs   int64             `json:"updated_ms"`
	Untested    *Untested         `json:"untested"`
	CanRun      *bool             `json:"can_run"`
	Blocked     *Blocked          `json:"blocked"`
}

// Running dice si hay una corrida en marcha y, si el servidor lo da, desde cuándo (ms) y sobre qué punta.
func (v VerifyFull) Running() (on bool, sinceMs int64, tip uint64) {
	if len(v.RunningRaw) == 0 || string(v.RunningRaw) == "null" {
		return false, 0, 0
	}
	var m map[string]any
	_ = json.Unmarshal(v.RunningRaw, &m)
	for _, k := range []string{"started_ms", "since_ms", "time_ms", "opened_ms"} {
		if f, ok := m[k].(float64); ok {
			sinceMs = int64(f)
			break
		}
	}
	if f, ok := m["tip"].(float64); ok {
		tip = uint64(f)
	}
	return true, sinceMs, tip
}

// Status es esta misma respuesta de `verify_status` como VerifyStatus: para QuienPrueba sin pedirla dos veces a jigd.
func (v VerifyFull) Status() VerifyStatus {
	return VerifyStatus{
		Enabled: v.Enabled, Mode: v.Mode, Green: v.Green, GreenFull: v.GreenFull, Incident: v.IncidentRaw, Running: v.RunningRaw,
		Held: v.Held, Reverts: v.Reverts, Tip: v.Tip, Unfull: v.Unfull, Unverified: v.Unverified, CanRun: v.CanRun, Blocked: v.Blocked, Untested: v.Untested,
	}
}

// VerifyFull devuelve el estado completo del verificador.
func (c *Client) VerifyFull(ctx context.Context, project string) (VerifyFull, error) {
	var out VerifyFull
	err := c.Call(ctx, "verify_status", map[string]any{"project": project}, &out)
	out.Incident = ParseIncident(out.IncidentRaw)
	out.Held = porDecidir(out.Held, out.Reverts)
	return out, err
}

// porDecidir quita de las sospechas lo que ya se revirtió: jig las sigue dando, en rojo, aunque no quede nada que decidir.
// Se queda lo revertido del que un cambio posterior volvió a traer parte (RevertedBy): eso sí hay que decidirlo.
func porDecidir(held []Held, reverts []Revert) []Held {
	return slices.DeleteFunc(held, func(h Held) bool {
		return h.RevertedBy == 0 && slices.ContainsFunc(reverts, func(r Revert) bool { return r.Tx == h.Tx })
	})
}

// Event es una entrada del diario de eventos de jig (P4.1). El Watcher usa el diario como aviso de «algo cambió» y vuelve a leer
// el estado, así que casi no depende de la forma de cada tipo: la excepción es `land_entered` (Tx y CheckSkipped).
type Event struct {
	Seq        int64  `json:"seq"`
	Project    string `json:"project"`
	Trunk      string `json:"trunk"` // vacío o `principal` es el tronco principal
	Type       string `json:"type"`
	Agent      string `json:"agent"`
	Folder     string `json:"folder"`
	Task       string `json:"task"`
	TimeUnixMs int64  `json:"time_unix_ms"`
	// Los de subagentes (`child_started`, `child_finished`): quién lo lanzó y, al terminar, cuánto duró y qué dejó.
	AgentParent  string   `json:"agent_parent"`
	ParentFolder string   `json:"parent_folder"`
	Subtask      string   `json:"subtask"`
	DurationMs   int64    `json:"duration_ms"`
	Entered      []uint64 `json:"entered"`
	Unlanded     int      `json:"unlanded"`
	// De `land_entered`: el @N que entró y por qué sin `check` (como Landed.CheckSkipped; jig @234).
	Tx           uint64 `json:"tx"`
	CheckSkipped string `json:"check_skipped"`
	// De `conflict`: los archivos que chocaron (jig manda hasta 20). Sin tipo aquí: otros eventos usan el mismo nombre y una forma
	// inesperada no debe parar la lectura del diario.
	Paths json.RawMessage `json:"paths"`
}

// EventsResult es la respuesta de `events`.
type EventsResult struct {
	Project string  `json:"project"`
	Events  []Event `json:"events"`
	Cursor  int64   `json:"cursor"`
	Head    int64   `json:"head"`
	Oldest  int64   `json:"oldest"`
	More    bool    `json:"more"`
	Tip     uint64  `json:"tip"`
}

// Events lee el diario con cursor. after < 0 no lo manda: devuelve solo el cursor actual (empezar desde ahora). Con waitMs > 0
// espera (long-poll) hasta ese tiempo si no hay eventos; el cliente aguanta hasta 30 s por llamada.
func (c *Client) Events(ctx context.Context, project string, after int64, waitMs int) (EventsResult, error) {
	args := map[string]any{"project": project}
	if after >= 0 {
		args["after"] = after
	}
	if waitMs > 0 {
		args["wait_ms"] = waitMs
	}
	var out EventsResult
	err := c.Call(ctx, "events", args, &out)
	return out, err
}

// IsGone dice si el error es `Gone`: el cursor es anterior a lo que jig conserva y hay que volver a empezar.
func IsGone(err error) bool {
	var e *Error
	return errorsAs(err, &e) && e.Code == "Gone"
}

// Approve aprueba la aprobación `id` (A3...) a nombre de `by` y entra el cambio. Devuelve lo que diga jigd.
func (c *Client) Approve(ctx context.Context, project, id, by string) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.Call(ctx, "approve", map[string]any{"project": project, "id": id, "by": by, "human": by}, &out)
	return out, err
}

type withdrawKey struct{}

func withdrawing(ctx context.Context) bool {
	on, _ := ctx.Value(withdrawKey{}).(bool)
	return on
}

// Withdraw es el `reject` con el que quien puso algo en lo retenido lo retira. Por red pide un token que solo sirve para `reject`
// (`project:<nombre>:reject`), nunca el de aprobar: quien retira no tiene por qué poder aprobar. Quién puede lo
// comprueba antes internal/approvals.
func (c *Client) Withdraw(ctx context.Context, project, id, by, reason string) (json.RawMessage, error) {
	return c.Reject(context.WithValue(ctx, withdrawKey{}, true), project, id, by, reason)
}

// Reject rechaza la aprobación `id` con el motivo; el agente la recupera con `jig reclaim`.
func (c *Client) Reject(ctx context.Context, project, id, by, reason string) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.Call(ctx, "reject", map[string]any{"project": project, "id": id, "by": by, "human": by, "reason": reason}, &out)
	return out, err
}
