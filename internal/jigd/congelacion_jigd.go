package jigd

// Las ventanas de congelación que aplica jig (petición VC2): `freeze_set`, `freeze_remove`, `freezes` y el `Forbidden` con el
// que rechaza lo frenado. Un jigd que las tiene anuncia `freeze_windows` en `ping`; con uno anterior no se le envía nada.
// Referencia: docs/PROTOCOLO.md de jig, secciones `freeze_set`, `freeze_remove` y `freezes`.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"jighub/internal/textos"
)

// CapFreezeWindows es la capacidad de `ping` que dice que jigd guarda las ventanas y las hace cumplir.
const CapFreezeWindows = "freeze_windows"

// CapFreezeExcept dice que `freeze_set` entiende `except`. Un jigd sin ella no rechaza el argumento: lo ignora y congela todo.
const CapFreezeExcept = "freeze_except"

// reasonFrozen es el `details.reason` del `Forbidden` de una escritura en un tronco congelado.
const reasonFrozen = "frozen"

const (
	freezeCapTTL     = 30 * time.Second // cuánto vale lo que dijo `ping`
	freezeCapTimeout = 3 * time.Second  // lo pregunta también una página: no puede colgarse de un jig que no contesta
)

func init() {
	readOnlyOps["freezes"] = true
	writeOps["freeze_set"] = true
	writeOps["freeze_remove"] = true
	// Su `trunk` es lo que se congela, no adónde va la petición.
	for _, op := range []string{"freezes", "freeze_set", "freeze_remove"} {
		notRouted[op] = true
	}
}

// JigFreeze es una ventana como la guarda jig. Trunk vacío es todo el proyecto, menos los troncos de los patrones de Except.
type JigFreeze struct {
	ID      uint64   `json:"id"`
	Trunk   string   `json:"trunk"`
	Except  []string `json:"except"`
	FromMs  int64    `json:"from_ms"`
	UntilMs int64    `json:"until_ms"`
	Exempt  []string `json:"exempt"`
	Reason  string   `json:"reason"`
}

type freezeCap struct {
	mu                sync.Mutex
	known, on, except bool
	push              bool // `history_push` (solo_recibe.go)
	askAgain          time.Time
}

// FreezeWindows dice si este jigd aplica las ventanas. Lo último que dijo vale un rato, y también mientras no contesta; solo
// devuelve error si nunca se supo. Un jigd que contesta con un error a `ping` no las tiene.
func (c *Client) FreezeWindows(ctx context.Context) (bool, error) {
	on, _, err := c.freezeCaps(ctx)
	return on, err
}

// FreezeExcept dice si además deja fuera de una ventana de todo el proyecto los troncos de `except`.
func (c *Client) FreezeExcept(ctx context.Context) (bool, error) {
	_, except, err := c.freezeCaps(ctx)
	return except, err
}

func (c *Client) freezeCaps(ctx context.Context) (on, except bool, err error) {
	s := &c.freezeCap
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.known && time.Now().Before(s.askAgain) {
		return s.on, s.except, nil
	}
	ctx, cancel := context.WithTimeout(ctx, freezeCapTimeout)
	defer cancel()
	caps, err := c.capabilities(ctx)
	var refused *Error
	if err != nil && (errors.Is(err, ErrUnavailable) || !errors.As(err, &refused)) {
		if s.known {
			s.askAgain = time.Now().Add(freezeCapTimeout)
			return s.on, s.except, nil
		}
		return false, false, err
	}
	s.known, s.on, s.askAgain = true, slices.Contains(caps, CapFreezeWindows), time.Now().Add(freezeCapTTL)
	s.except = s.on && slices.Contains(caps, CapFreezeExcept)
	s.push = slices.Contains(caps, CapHistoryPush)
	return s.on, s.except, nil
}

// freezeContext deja la petición como de jighub: sin tronco (el argumento `trunk` es otra cosa), sin la persona que pueda venir en
// el contexto y con un `id` propio, para que jig no conteste con lo que recordó de otra escritura de la misma petición.
func freezeContext(ctx context.Context) context.Context {
	return WithRequestID(WithIdentity(WithTrunk(ctx, ""), Identity{}), "")
}

// Freezes son las ventanas sin acabar que jig tiene de un proyecto.
func (c *Client) Freezes(ctx context.Context, project string) ([]JigFreeze, error) {
	var out struct {
		Freezes []JigFreeze `json:"freezes"`
	}
	err := c.Call(freezeContext(ctx), "freezes", map[string]any{"project": project}, &out)
	return out.Freezes, err
}

// SetFreeze pone una ventana en jig y la devuelve con su identificador.
func (c *Client) SetFreeze(ctx context.Context, project string, f JigFreeze) (JigFreeze, error) {
	exempt := f.Exempt
	if exempt == nil {
		exempt = []string{}
	}
	args := map[string]any{"project": project, "from_ms": f.FromMs, "until_ms": f.UntilMs, "exempt": exempt, "reason": f.Reason}
	if f.Trunk != "" { // jig no admite `except` junto a `trunk`
		args["trunk"] = f.Trunk
	} else if len(f.Except) > 0 {
		args["except"] = f.Except
	}
	var out struct {
		Freeze JigFreeze `json:"freeze"`
	}
	err := c.Call(freezeContext(ctx), "freeze_set", args, &out)
	return out.Freeze, err
}

// RemoveFreeze quita una ventana de jig. NotFound si ya no la tiene.
func (c *Client) RemoveFreeze(ctx context.Context, project string, id uint64) error {
	return c.Call(freezeContext(ctx), "freeze_remove", map[string]any{"project": project, "id": id}, nil)
}

// frozenRefusal es el único sitio donde el `Forbidden` de jig por congelación se vuelve la frase que lee la persona, para
// cualquier escritura y venga de la web, de la API o de MCP: sale como ClosedGate, que todos esos caminos ya enseñan tal cual
// (403 `cannot_land_now`). Lo demás vuelve como está.
func frozenRefusal(err error) error {
	var e *Error
	if !errors.As(err, &e) || e.Code != "Forbidden" {
		return err
	}
	var d struct {
		Reason  string `json:"reason"`
		Trunk   string `json:"trunk"`
		UntilMs int64  `json:"until_ms"`
	}
	if json.Unmarshal(e.Details, &d) != nil || d.Reason != reasonFrozen {
		return err
	}
	// El mensaje de jig acaba en «(ventana N): motivo» cuando la ventana lo tiene.
	_, why, hasWhy := strings.Cut(e.Message, "): ")
	op := e.Op
	dice := func(ctx context.Context) string {
		msg := textos.EntregaAJigCongelado.T(ctx, d.Trunk)
		if d.UntilMs > 0 {
			msg += textos.EntregaAJigHasta.T(ctx, textos.EntregaACuando(ctx, time.UnixMilli(d.UntilMs)))
		}
		msg += "."
		if hasWhy {
			msg += textos.EntregaAJigMotivo.T(ctx, strings.TrimRight(why, ". "))
		}
		// jig también niega lo que retira un tronco sin meterle nada.
		switch op {
		case "trunk_close":
			msg += textos.EntregaAJigSigueAbierto.T(ctx)
		case "project_delete":
			msg += textos.EntregaAJigNoSeBorro.T(ctx)
		default:
			msg += textos.EntregaAJigNoEntro.T(ctx)
		}
		if strings.HasPrefix(d.Trunk, "propuesta/") { // solo puede venir de una ventana de todo el proyecto
			msg += textos.EntregaAJigTodoProyecto.T(ctx)
		}
		return msg + textos.EntregaAJigQuienAdmin.T(ctx)
	}
	// Motivo va en español: lo leen también la API y el MCP.
	return textos.EntregaAConFrase(&ClosedGate{Motivo: textos.EntregaAFrase(dice).ES()}, dice)
}
