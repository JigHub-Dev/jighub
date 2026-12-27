package jigd

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// Operaciones de P4.3 (cola de land), P4.5 (corridas y pruebas) y P4.6 (zonas y aprobaciones). Formas de docs/PROTOCOLO.md de jig.

// ---------- aprobaciones (P4.6) ----------

// WhyLineIn traduce una línea de Why que ya estaba escrita en español.
func WhyLineIn(ctx context.Context, line string) string {
	for _, t := range []idioma.Texto{textos.EntregaFAprobSinOrigen, textos.EntregaFAprobConfig} {
		if line == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	if what, ok := strings.CutPrefix(line, "comando sensible: "); ok { // idioma: no, se busca en Why
		return textos.EntregaFAprobComando.T(ctx, what)
	}
	return line
}

// ApprovalReason dice por qué un cambio espera a una persona: una zona, un comando sensible, una política o la configuración.
type ApprovalReason struct {
	Kind         string          `json:"kind"`    // zone | command | policy | config
	Trigger      string          `json:"trigger"` // path | command | policy | config
	Zone         string          `json:"zone"`
	Rule         []string        `json:"rule"`          // patrones de la zona
	MatchedPaths []string        `json:"matched_paths"` // hasta 12
	Omitted      int             `json:"omitted"`
	What         string          `json:"what"` // comando sensible
	From         json.RawMessage `json:"from"`
	To           json.RawMessage `json:"to"`
}

// ApprovalPath es un archivo del cambio retenido.
type ApprovalPath struct {
	Path       string `json:"path"`
	Op         string `json:"op"`
	SecretLike bool   `json:"secret_like"`
}

// ApprovalDecision es lo que decidió una persona. Human es la persona que autentica el token de red, si la hay.
type ApprovalDecision struct {
	By     string `json:"by"`
	Human  string `json:"human"`
	Reason string `json:"reason"`
	Time   int64  `json:"time"`
}

// ApprovalParty es quien responde por el autor del cambio (P13): `id` opaco (jighub usa `user:<uuid>` u `org:<uuid>`).
type ApprovalParty struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// IsOwnApproval dice si jig rechazó una decisión porque quien decide hizo el cambio o responde por él.
func IsOwnApproval(err error) bool {
	var e *Error
	if !errors.As(err, &e) || e.Code != "InvalidArgument" {
		return false
	}
	var d struct {
		Reason string `json:"reason"`
	}
	return json.Unmarshal(e.Details, &d) == nil && (d.Reason == "self_approval" || d.Reason == "same_responsible")
}

// Approval es un cambio retenido por una zona (A3...) o ya decidido.
type Approval struct {
	ID          string            `json:"id"`
	State       string            `json:"state"` // pending | approved | landed | rejected | blocked
	Motive      string            `json:"motive"`
	Task        string            `json:"task"`
	Agent       string            `json:"agent"`
	Author      string            `json:"author"` // autor declarado de un cambio delegado (`land`/`graft` con `author`); vacío si no lo hay
	Responsible *ApprovalParty    `json:"responsible"`
	Folder      string            `json:"folder"`
	BaseTx      uint64            `json:"base_tx"`
	CreatedMs   int64             `json:"created_unix_ms"`
	Reasons     []ApprovalReason  `json:"reasons"`
	FilesTotal  int               `json:"files_total"`
	Paths       []ApprovalPath    `json:"paths"`
	Decision    *ApprovalDecision `json:"decision"`
	Tx          *uint64           `json:"tx"`
	ReclaimedMs *int64            `json:"reclaimed_unix_ms"`
	// Report es por qué una aprobación ya aprobada no pudo entrar (`blocked`): {code, message, details}.
	Report json.RawMessage `json:"report"`
	Provenance
}

// ReportMessage es el mensaje de Report, si lo hay.
func (a Approval) ReportMessage() string {
	var r struct {
		Message string `json:"message"`
	}
	if len(a.Report) > 0 && json.Unmarshal(a.Report, &r) == nil {
		return r.Message
	}
	return ""
}

// Pending dice si espera a una persona.
func (a Approval) Pending() bool { return a.State == "pending" }

// Zones son las zonas que lo retienen, sin repetir y en orden.
func (a Approval) Zones() []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range a.Reasons {
		if r.Kind == "zone" && r.Zone != "" && !seen[r.Zone] {
			seen[r.Zone] = true
			out = append(out, r.Zone)
		}
	}
	return out
}

// Why resume los motivos que no son una zona (comando sensible, política, configuración) y avisa si no consta de dónde viene.
func (a Approval) Why() []string { return a.WhyIn(textos.EntregaAES()) }

// WhyIn es Why en el idioma de ctx.
func (a Approval) WhyIn(ctx context.Context) []string {
	var out []string
	if a.Unknown {
		out = append(out, textos.EntregaFAprobSinOrigen.T(ctx))
	}
	for _, r := range a.Reasons {
		switch r.Kind {
		case "zone":
		case "command":
			out = append(out, textos.EntregaFAprobComando.T(ctx, r.What))
		case "config":
			out = append(out, textos.EntregaFAprobConfig.T(ctx))
		default:
			out = append(out, r.Kind+" ("+r.Trigger+")")
		}
	}
	return out
}

// Approvals devuelve las aprobaciones del proyecto (hasta 200, las más nuevas primero según jigd).
func (c *Client) Approvals(ctx context.Context, project string) ([]Approval, error) {
	var out struct {
		Approvals []Approval `json:"approvals"`
	}
	if err := c.Call(ctx, "approvals", map[string]any{"project": project, "limit": 200}, &out); err != nil {
		return nil, err
	}
	return out.Approvals, nil
}

// ApprovalsAll devuelve las aprobaciones del proyecto para el historial: las abiertas y hasta `limit` decididas, la más nueva primero.
// Sin `state` jig solo da 20 decididas por defecto y `limit` cuenta solo las decididas. Nunca manda `ack`: marcaría como leídos los
// avisos de los agentes.
func (c *Client) ApprovalsAll(ctx context.Context, project string, limit int) ([]Approval, error) {
	var out struct {
		Approvals []Approval `json:"approvals"`
	}
	if err := c.Call(ctx, "approvals", map[string]any{"project": project, "state": "all", "limit": limit}, &out); err != nil {
		return nil, err
	}
	return out.Approvals, nil
}

// Approval devuelve una aprobación por su id (`A3`).
func (c *Client) Approval(ctx context.Context, project, id string) (Approval, error) {
	var out Approval
	err := c.Call(ctx, "approval", map[string]any{"project": project, "id": id}, &out)
	return out, err
}

// Zone es una zona de la política de aprobación.
type Zone struct {
	Name  string   `json:"name"`
	Paths []string `json:"paths"`
}

// ApprovalPolicy es la política vigente, tal como está en el jig.toml de la punta.
type ApprovalPolicy struct {
	Project           string   `json:"project"`
	Enabled           bool     `json:"enabled"`
	Zones             []Zone   `json:"zones"`
	SensitiveCommands []string `json:"sensitive_commands"`
	Source            struct {
		File string `json:"file"`
		Tx   uint64 `json:"tx"`
	} `json:"source"`
}

// ApprovalPolicy lee la política de aprobación del proyecto.
func (c *Client) ApprovalPolicy(ctx context.Context, project string) (ApprovalPolicy, error) {
	var out ApprovalPolicy
	err := c.Call(ctx, "approval_policy", map[string]any{"project": project}, &out)
	return out, err
}

// ZoneHit es una zona que cubre una ruta.
type ZoneHit struct {
	Zone string   `json:"zone"`
	Rule []string `json:"rule"`
}

// ZoneFor dice qué zonas cubren una ruta y si un cambio que la toque esperaría a una persona.
type ZoneFor struct {
	Path  string    `json:"path"`
	Zones []ZoneHit `json:"zones"`
	Held  bool      `json:"held"`
}

// ZoneFor pregunta qué zonas cubren una ruta.
func (c *Client) ZoneFor(ctx context.Context, project, path string) (ZoneFor, error) {
	var out ZoneFor
	err := c.Call(ctx, "zone_for", map[string]any{"project": project, "path": path}, &out)
	return out, err
}

// ---------- cola de land (P4.3) ----------

// QueueWaiting es un land que espera su turno.
type QueueWaiting struct {
	Agent   string   `json:"agent"`
	Model   *string  `json:"model"`
	Folder  string   `json:"folder"`
	Task    string   `json:"task"`
	SinceMs int64    `json:"since_ms"`
	Files   int      `json:"files"`
	Zones   []string `json:"zones"`
	// Responsible es quien responde por el agente que espera (P13).
	Responsible *Responsibility `json:"responsible"`
}

// BatchMember es un miembro de un lote.
type BatchMember struct {
	Responsible *Responsibility `json:"responsible"`
	Agent       string          `json:"agent"`
	Folder      string          `json:"folder"`
	Task        string          `json:"task"`
	Outcome     string          `json:"outcome"` // entered | empty | conflict | check_failed | refused (solo en lotes ya cerrados)
	Tx          uint64          `json:"tx"`
}

// QueueRunning es el lote que se está uniendo ahora.
type QueueRunning struct {
	BatchID   int64         `json:"batch_id"`
	StartedMs int64         `json:"started_ms"`
	ElapsedMs int64         `json:"elapsed_ms"`
	Phase     string        `json:"phase"` // merge | check
	Members   []BatchMember `json:"members"`
}

// QueueBatch es un lote ya cerrado.
type QueueBatch struct {
	BatchID   int64         `json:"batch_id"`
	StartedMs int64         `json:"started_ms"`
	TookMs    int64         `json:"took_ms"`
	Size      int           `json:"size"`
	Txs       []uint64      `json:"txs"`
	Outcome   string        `json:"outcome"` // entered | conflict | check_failed | refused
	Members   []BatchMember `json:"members"`
}

// Queue es la cola de land y los lotes en vivo.
type Queue struct {
	Project string         `json:"project"`
	Tip     uint64         `json:"tip"`
	Waiting []QueueWaiting `json:"waiting"`
	Running *QueueRunning  `json:"running"`
	Recent  []QueueBatch   `json:"recent"`
}

// Clean dice si el lote entró sin que ningún miembro chocara, no compilara o fuera rechazado. «Ya estaba» cuenta como limpio:
// no hubo nada que unir.
func (b QueueBatch) Clean() bool {
	if b.Outcome != "entered" && b.Outcome != "empty" {
		return false
	}
	for _, m := range b.Members {
		if m.Outcome != "entered" && m.Outcome != "empty" {
			return false
		}
	}
	return true
}

// Clashed dice si algún miembro chocó (o el lote entero lo hizo).
func (b QueueBatch) Clashed() bool {
	return b.Outcome == "conflict" || slices.ContainsFunc(b.Members, func(m BatchMember) bool { return m.Outcome == "conflict" })
}

// MedianTookMs es la duración mediana de los lotes; 0 sin lotes.
func MedianTookMs(batches []QueueBatch) int64 {
	if len(batches) == 0 {
		return 0
	}
	took := make([]int64, 0, len(batches))
	for _, b := range batches {
		took = append(took, b.TookMs)
	}
	slices.Sort(took)
	mid := len(took) / 2
	if len(took)%2 == 0 {
		return (took[mid-1] + took[mid]) / 2
	}
	return took[mid]
}

// LandOutcomeWhy dice en una frase por qué un miembro de un lote no entró, y qué hacer; "" si entró.
func LandOutcomeWhy(outcome string) string {
	switch outcome {
	case "conflict":
		return "Tocó lo mismo que otro cambio y el servidor no pudo unirlos. Que el agente haga jig sync, resuelva y vuelva a entrar." // idioma: no, lo lee la API
	case "check_failed":
		return "No compiló al unirlo con el resto del lote, así que no entró." // idioma: no, lo lee la API
	case "refused":
		return "El servidor lo rechazó." // idioma: no, lo lee la API
	case "empty":
		return "Su cambio ya estaba en el tronco: no había nada que sumar." // idioma: no, lo lee la API
	}
	return ""
}

// Queue lee la cola de land del proyecto.
func (c *Client) Queue(ctx context.Context, project string) (Queue, error) {
	var out Queue
	err := c.Call(ctx, "queue", map[string]any{"project": project}, &out)
	tapado.Campos(&out, nil, "task")
	return out, err
}

// ---------- corridas y pruebas (P4.5) ----------

// RunCovers dice qué cambios cubrió una corrida: los posteriores a la punta de la última que pasó, hasta la suya.
type RunCovers struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}

// RunCounts son los totales de una corrida; null es «no se sabe».
type RunCounts struct {
	Pass    *int `json:"pass"`
	Fail    int  `json:"fail"`
	Flaky   int  `json:"flaky"`
	Skipped *int `json:"skipped"`
}

// Run es una corrida del verificador.
type Run struct {
	RunID      uint64    `json:"run_id"`
	Scope      string    `json:"scope"` // full | affected | narrow | receipt | unchanged
	Tip        uint64    `json:"tip"`
	StartedMs  int64     `json:"started_ms"`
	FinishedMs int64     `json:"finished_ms"`
	OK         bool      `json:"ok"`
	Covers     RunCovers `json:"covers"`
	Receipt    *string   `json:"receipt"` // archivo del comprobante; nil si la corrida no dejó uno (`unchanged`)
	Counts     RunCounts `json:"counts"`
	// Output es el final de lo que imprimió una corrida fallida; solo lo trae RunsWithOutput.
	Output *string `json:"output,omitempty"`
}

// Runs es el historial de corridas, la más nueva primero.
type Runs struct {
	Project    string  `json:"project"`
	Tip        uint64  `json:"tip"`
	Runs       []Run   `json:"runs"`
	NextBefore *uint64 `json:"next_before"` // run_id desde el que seguir hacia atrás
	Kept       int     `json:"kept"`
}

// Runs lee las últimas corridas (limit hasta 200; before pagina por run_id, 0 es desde la más nueva).
func (c *Client) Runs(ctx context.Context, project string, limit int, before uint64) (Runs, error) {
	args := map[string]any{"project": project, "limit": limit}
	if before > 0 {
		args["before"] = before
	}
	var out Runs
	err := c.Call(ctx, "runs", args, &out)
	return out, err
}

// RunsWithOutput son las últimas corridas con lo que imprimieron las que fallaron (hasta 64 KiB cada una).
func (c *Client) RunsWithOutput(ctx context.Context, project string, limit int) (Runs, error) {
	var out Runs
	err := c.Call(ctx, "runs", map[string]any{"project": project, "limit": limit, "output": true}, &out)
	return out, err
}

// RunsOutputFrom son hasta limit corridas anteriores a before (run_id), con lo que imprimieron las que fallaron.
func (c *Client) RunsOutputFrom(ctx context.Context, project string, limit int, before uint64) (Runs, error) {
	var out Runs
	err := c.Call(ctx, "runs", map[string]any{"project": project, "limit": limit, "before": before, "output": true}, &out)
	return out, err
}

// TestFailure es una prueba que falló; File y Line solo si el proyecto configura `[verify] failure_format`.
type TestFailure struct {
	Test    string `json:"test"`
	Package string `json:"package"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Flaky   bool   `json:"flaky"`
}

// Coverage es cómo cubrió el verificador un cambio.
type Coverage struct {
	Tx         uint64        `json:"tx"`
	Tip        uint64        `json:"tip"`
	Position   string        `json:"position"`   // before_green | after_green | reverted
	CoveredBy  *Run          `json:"covered_by"` // la corrida que pasó y lo incluye
	FailedIn   *Run          `json:"failed_in"`  // una corrida que falló y lo juzgó
	Counts     RunCounts     `json:"counts"`
	Failures   []TestFailure `json:"failures"`
	RevertedBy *uint64       `json:"reverted_by"`
}

// Tests dice cómo cubrió el verificador el cambio tx (0 es la punta).
func (c *Client) Tests(ctx context.Context, project string, tx uint64) (Coverage, error) {
	args := map[string]any{"project": project}
	if tx > 0 {
		args["tx"] = tx
	}
	var out Coverage
	err := c.Call(ctx, "tests", args, &out)
	return out, err
}

// HeldDiff es lo que cambiaría un cambio retenido frente a la base con la que se hizo (`approval` con `diff`, jig @284; clase de
// lectura). ok es false con un jigd anterior, que ignora `diff` y contesta la ficha, sin contenido. path acota a un archivo; stat
// deja los archivos sin texto.
func (c *Client) HeldDiff(ctx context.Context, project, id, path string, stat bool) (d Diff, ok bool, err error) {
	args := map[string]any{"project": project, "id": id, "diff": true}
	if path != "" {
		args["path"] = path
	}
	if stat {
		args["stat"] = true
	}
	var raw json.RawMessage
	if err := c.Call(ctx, "approval", args, &raw); err != nil {
		return Diff{}, false, err
	}
	var kind struct {
		Label struct {
			Kind string `json:"kind"`
		} `json:"label"`
	}
	if err := json.Unmarshal(raw, &kind); err != nil || kind.Label.Kind != "approval" {
		return Diff{}, false, err
	}
	err = json.Unmarshal(raw, &d)
	return d, err == nil, err
}
