package approvals

import (
	"context"
	"log/slog"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// jig mete en el tronco lo retenido en el mismo momento en que se aprueba, así que lo que haya cambiado desde que se pidió (cambios
// pedidos, un permiso quitado, un hilo abierto) se mira antes de mandar la aprobación. Qué mirar lo sabe quien pidió entrar
// (Gate: internal/proposals/aprobar.go); aquí solo se aprueba o se rechaza según conteste.

// Gate vuelve a mirar lo retenido antes de aprobarlo.
type Gate func(ctx context.Context, p store.Project, a jigd.Approval) (Recheck, error)

// Recheck es lo que contesta un Gate.
type Recheck struct {
	// Why, si no está vacío, es por qué ya no puede entrar: en vez de aprobarlo se rechaza en jig.
	Why string
	// Refused, si no es nil, se llama cuando jig ya lo rechazó.
	Refused func(ctx context.Context)
	// Release, si no es nil, suelta lo que se tomó para mirar: se llama después de decidir, para que nada cambie entre medias.
	Release func()
}

// ErrBusy: lo retenido es de una propuesta que ahora mismo se está subiendo o uniendo; no se decidió nada.
var ErrBusy = idioma.NuevoError(textos.RevisionPropuestasOcupadaAlAprobar)

// ErrCrowded: jighub está ocupado y no se pudo ni mirar; no se decidió nada.
var ErrCrowded = idioma.NuevoError(textos.RevisionPropuestasSinSitio)

// StaleError: al aprobarlo ya no se cumplía lo que hacía falta para entrar, así que se rechazó en jig y no entró.
type StaleError struct{ Why string }

func (e *StaleError) Error() string { return e.Mensaje(idioma.Con(context.Background(), "es")) }

// Mensaje es Error en el idioma de ctx.
func (e *StaleError) Mensaje(ctx context.Context) string {
	return textos.RevisionPropuestasNoEntroAlTronco.T(ctx, strings.TrimSuffix(e.Why, "."))
}

// refusedPrefix encabeza el motivo con el que jig guarda lo rechazado al volver a mirarlo.
const refusedPrefix = "jighub no lo dejó entrar al aprobarlo: " // idioma: no (se guarda en jig y se reconoce al leerlo)

// maxReason es el largo del motivo de un rechazo (el mismo que se le pide a una persona).
const maxReason = 1000

// RefusedWhy dice si a no entró porque al aprobarlo ya no se cumplía lo que hacía falta, y por qué.
func RefusedWhy(a jigd.Approval) (string, bool) {
	if a.State != "rejected" || a.Decision == nil {
		return "", false
	}
	return strings.CutPrefix(a.Decision.Reason, refusedPrefix)
}

// refuse rechaza en jig lo que actor iba a aprobar y ya no puede entrar. Si jig no lo rechaza, sigue esperando.
func (s *Service) refuse(ctx context.Context, actor authz.Actor, p store.Project, a jigd.Approval, g Recheck, ip string) error {
	ctx, cancel := sinCorte(ctx)
	defer cancel()
	reason := []rune(refusedPrefix + g.Why)
	_, err := s.JD.Reject(ctx, p.JigdProject, a.ID, actor.Handle, string(reason[:min(len(reason), maxReason)]))
	result := audit.OK
	if err != nil {
		result = audit.Failed
	}
	audit.New(s.Q).Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "approval.reject", ResourceKind: "approval", ResourceID: p.Slug + "/" + Subject(jigd.TrunkOf(ctx), a.ID), Result: result, IP: ip,
		Detail: onTrunk(ctx, map[string]any{"proyecto": p.Slug, "agente": a.Agent, "zonas": a.Zones(), "al_aprobar": "ya no se cumplía lo que hacía falta para entrar"})}.By(actor)) // idioma: no (va al registro de auditoría)
	if err != nil {
		slog.ErrorContext(ctx, "no se pudo rechazar en jig lo que ya no puede entrar", "proyecto", p.ID, "aprobación", a.ID, "error", err)
		return err
	}
	if g.Refused != nil {
		g.Refused(ctx)
	}
	if s.OnDecided != nil {
		s.OnDecided(ctx, p, Subject(jigd.TrunkOf(ctx), a.ID))
	}
	return &StaleError{Why: g.Why}
}

// ProposalsNamed son las propuestas que nombra el motivo que jighub pone al unir.
func ProposalsNamed(motive string) []int32 { return proposalNumbers(motive) }
