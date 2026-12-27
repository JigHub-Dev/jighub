package jigd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Troncos (P1) tal como los da jig: `trunks`, `trunk_create`, `trunk_close` y el parámetro `trunk` de toda lectura.
// Referencia: docs/PROTOCOLO.md de jig, secciones `trunks`, `trunk_create`, `trunk_close` y «Troncos (P1)».

// Principal es el tronco que todo proyecto tiene; sin `trunk` en una petición, jig habla de él.
const Principal = "principal"

// TrunkInfo es un tronco tal como lo da `trunks`.
type TrunkInfo struct {
	Name         string  `json:"name"`
	State        string  `json:"state"` // abierto | cerrado
	Purpose      string  `json:"purpose"`
	Origin       *Origin `json:"origin"`
	Tip          uint64  `json:"tip"`
	Green        *uint64 `json:"green"`
	GreenFull    *uint64 `json:"green_full"`
	Incident     *uint64 `json:"incident"` // id del incidente abierto; nil si no hay
	CreatedBy    string  `json:"created_by"`
	CreatedMs    int64   `json:"created_ms"`
	ClosedMs     int64   `json:"closed_ms"`
	ClosedReason string  `json:"closed_reason"`
	GraftedTo    string  `json:"grafted_to"`
	Keep         bool    `json:"keep"`
	BusyFolders  int     `json:"busy_folders"`
	LastLandMs   int64   `json:"last_land_ms"`
	// IdleCloseMs es el plazo de `idle_close` que le toca y ClosesAtMs la fecha desde la que jig lo cierra si no entra nada; los dos
	// son nil si nunca se cierra solo, y ClosesAtMs también mientras una carpeta trabaja en él.
	IdleCloseMs *int64 `json:"idle_close_ms"`
	ClosesAtMs  *int64 `json:"closes_at_ms"`
	// PendingGraft es lo que aún no ha injertado en su tronco de origen (nil en `principal` y con PendingUnknown).
	PendingGraft *PendingGraft `json:"pending_graft"`
	// PendingUnknown: jig no puede decirlo porque el tronco de origen falta o está roto (`pending_graft: null`).
	PendingUnknown bool `json:"-"`
	// GraftedChanges dice dónde se injertó cada cambio suyo.
	GraftedChanges []GraftedChange `json:"grafted_changes"`
}

// IsClosed dice si el tronco ya no admite cambios.
func (t TrunkInfo) IsClosed() bool { return t.State == "cerrado" || t.State == "closed" }

// HasIncident dice si el verificador tiene un incidente abierto en el tronco.
func (t TrunkInfo) HasIncident() bool { return t.Incident != nil }

// Find busca un tronco por nombre en la lista.
func (r TrunksResult) Find(name string) (TrunkInfo, bool) {
	for _, t := range r.Trunks {
		if t.Name == name {
			return t, true
		}
	}
	return TrunkInfo{}, false
}

// PendingCount es cuántos cambios faltan por injertar en su origen (0 en `principal` y si no se sabe).
func (t TrunkInfo) PendingCount() uint64 {
	if t.PendingGraft == nil {
		return 0
	}
	return t.PendingGraft.Count
}

// Origin es el nacimiento de un tronco: de qué tronco y desde qué @N.
type Origin struct {
	Trunk string `json:"trunk"`
	Tx    uint64 `json:"tx"`
}

// GraftRange es un tramo `from..to` de cambios de un tronco.
type GraftRange struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}

// PendingGraft es lo que un tronco aún no ha injertado en `To`.
type PendingGraft struct {
	To     string       `json:"to"`
	Ranges []GraftRange `json:"ranges"`
	Count  uint64       `json:"count"`
}

// GraftedChange es un injerto que salió de un tronco: el cambio `tx` de `Trunk` lleva los cambios `From..To` de aquel.
type GraftedChange struct {
	Trunk  string `json:"trunk"`
	Tx     uint64 `json:"tx"`
	From   uint64 `json:"from"`
	To     uint64 `json:"to"`
	Exact  bool   `json:"exact"`
	Squash bool   `json:"squash"`
}

// TrunksResult es la respuesta de `trunks`: `principal` primero.
type TrunksResult struct {
	Project string      `json:"project"`
	Trunks  []TrunkInfo `json:"trunks"`
	Open    int         `json:"open"`
	Max     int         `json:"max"`
}

// Trunks lista los troncos del proyecto, cada uno con su cierre por inactividad, lo que le falta por injertar y adónde se injertó
// cada cambio suyo. Una fila sin `pending_graft` es de un jigd viejo: da el mensaje de versión. Con la clave en `null`, jig no
// sabe qué le falta a ese tronco (PendingUnknown) y la lista vale.
//
// La fila de `principal` no trae `grafted_changes`: jig solo los dice en el detalle del tronco que se pide con `name`, como
// `grafted_to` al nivel de la respuesta. Se pide siempre y se deja en su fila; sin ellos, lo llevado de `principal` a una versión
// parecería que le falta.
func (c *Client) Trunks(ctx context.Context, project string) (TrunksResult, error) {
	var out struct {
		TrunksResult
		PrincipalGrafts []GraftedChange `json:"grafted_to"`
	}
	// Las filas también sin tipo: una clave ausente y una en `null` se leen igual en la estructura.
	var rows struct {
		Trunks []map[string]json.RawMessage `json:"trunks"`
	}
	var raw json.RawMessage
	if err := c.Call(ctx, "trunks", map[string]any{"project": project, "name": Principal}, &raw); err != nil {
		return TrunksResult{}, err
	}
	if err := errors.Join(json.Unmarshal(raw, &out), json.Unmarshal(raw, &rows)); err != nil {
		return TrunksResult{}, fmt.Errorf("jigd trunks: respuesta ilegible: %w", err)
	}
	for i, t := range out.Trunks {
		if t.Name == Principal {
			out.Trunks[i].GraftedChanges = out.PrincipalGrafts
		} else if t.PendingGraft == nil {
			if _, said := rows.Trunks[i]["pending_graft"]; !said {
				return TrunksResult{}, outdatedErr("trunks", "`trunks` no dice lo que le falta por injertar a cada tronco") // idioma: no (interno; Plain dice otra cosa)
			}
			out.Trunks[i].PendingUnknown = true
		}
	}
	return out.TrunksResult, nil
}

// TrunkCreateInput es lo que pide `trunk_create`.
type TrunkCreateInput struct {
	Name    string
	Purpose string
	// Origin es `tronco@N`, `@N`, `tronco@tip` o `tronco@verde`; vacío es la punta de `principal`.
	Origin string
	Keep   bool
	// By es quien lo crea (`agent`); por el socket local es lo que jighub declara.
	By string
}

// TrunkCreate crea un tronco. Errores de jig: `Conflict` (existe), `TrunkLimit` (`[trunks] max`), `NotFound` (el origen no existe)
// y `InvalidArgument` (nombre, propósito u origen mal escritos).
func (c *Client) TrunkCreate(ctx context.Context, project string, in TrunkCreateInput) error {
	args := map[string]any{"project": project, "name": in.Name, "purpose": in.Purpose}
	if in.Origin != "" {
		args["origin"] = in.Origin
	}
	if in.Keep {
		args["keep"] = true
	}
	if in.By != "" {
		args["agent"] = in.By
	}
	return c.Call(ctx, "trunk_create", args, nil)
}

// TrunkCloseInput es lo que pide `trunk_close`.
type TrunkCloseInput struct {
	Name string
	// GraftedTo es el tronco donde terminó el trabajo, si lo hubo; sin él el motivo por defecto es «done».
	GraftedTo string
	Reason    string
	By        string
}

// TrunkClose cierra un tronco: no admite más cambios (`Closed`), las lecturas siguen y no se reabre.
func (c *Client) TrunkClose(ctx context.Context, project string, in TrunkCloseInput) error {
	args := map[string]any{"project": project, "name": in.Name}
	if in.GraftedTo != "" {
		args["grafted_to"] = in.GraftedTo
	}
	if in.Reason != "" {
		args["reason"] = in.Reason
	}
	if in.By != "" {
		args["agent"] = in.By
	}
	return c.Call(ctx, "trunk_close", args, nil)
}

// IsClosedTrunk dice si jig rechazó la operación porque el tronco está cerrado.
func IsClosedTrunk(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "Closed"
}

// IsTrunkLimit dice si el proyecto ya tiene el máximo de troncos abiertos (`[trunks] max`).
func IsTrunkLimit(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "TrunkLimit"
}

// ---------- el parámetro `trunk` ----------

type trunkKey struct{}

// WithTrunk devuelve un contexto cuyas lecturas (`log`, `tree`, `cat`, `diff`, `blame`, `markers`, `folders`…) se hacen sobre ese
// tronco: el cliente añade `trunk` a la petición. `principal` y el vacío quitan el parámetro (jig habla de `principal` sin él).
func WithTrunk(ctx context.Context, name string) context.Context {
	if name == Principal {
		name = ""
	}
	return context.WithValue(ctx, trunkKey{}, name)
}

// TrunkOf es el tronco que fija WithTrunk ("" es `principal`).
func TrunkOf(ctx context.Context) string {
	s, _ := ctx.Value(trunkKey{}).(string)
	return s
}

// notRouted son las operaciones que hablan del proyecto entero o de los troncos mismos: `trunk` no les sirve (jig las atiende
// sin apuntarlas a un tronco).
var notRouted = map[string]bool{
	"ping": true, "projects": true, "gc": true,
	"project_create": true, "project_delete": true, "project_copy": true, "derivatives": true, "project_info": true, "project_access": true,
	"trunks": true, "trunk_create": true, "trunk_close": true,
}

// withTrunkArg copia los argumentos y les añade `trunk` cuando el contexto lo fija y la operación lo admite. Un `trunk` que el
// llamador ya puso explícito manda.
func withTrunkArg(ctx context.Context, op string, args map[string]any) map[string]any {
	name := TrunkOf(ctx)
	if name == "" || notRouted[op] {
		return args
	}
	if _, ok := args["trunk"]; ok {
		return args
	}
	out := make(map[string]any, len(args)+1)
	for k, v := range args {
		out[k] = v
	}
	out["trunk"] = name
	return out
}

// Ref escribe la referencia `tronco@N` que jig entiende en toda operación (`principal@12` es lo mismo que `@12`).
func Ref(trunk string, tx uint64) string {
	if trunk == "" || trunk == Principal {
		return fmt.Sprintf("@%d", tx)
	}
	return fmt.Sprintf("%s@%d", trunk, tx)
}

// ParseRef separa `tronco@N` en tronco y @N; `@N` pelado es de `principal`. ok es false si no tiene esa forma.
func ParseRef(s string) (trunk string, tx uint64, ok bool) {
	s = strings.TrimSpace(s)
	i := strings.LastIndex(s, "@")
	if i < 0 {
		return "", 0, false
	}
	var n uint64
	if _, err := fmt.Sscanf(s[i+1:], "%d", &n); err != nil || n == 0 || fmt.Sprint(n) != s[i+1:] {
		return "", 0, false
	}
	trunk = s[:i]
	if trunk == "" {
		trunk = Principal
	}
	return trunk, n, true
}

// MarkEvent es una entrada de la historia de un marcador (`markers` con `name`): crearlo, moverlo o borrarlo.
type MarkEvent struct {
	Op     string `json:"op"` // create | move | delete
	Tx     uint64 `json:"tx"`
	From   uint64 `json:"from"`
	By     string `json:"by"`
	Reason string `json:"reason"`
	TimeMs int64  `json:"time_ms"`
}

// MarkHistory da la historia de un marcador, de la más vieja a la más nueva. `markers` sin `name` solo trae quién lo creó y por qué;
// el último movimiento está aquí.
func (c *Client) MarkHistory(ctx context.Context, project, name string) ([]MarkEvent, error) {
	var out struct {
		Marker struct {
			History []MarkEvent `json:"history"`
		} `json:"marker"`
	}
	err := c.Call(ctx, "markers", map[string]any{"project": project, "name": name}, &out)
	return out.Marker.History, err
}
