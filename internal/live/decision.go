package live

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/approvals"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// DecidedBy es quien decidió la aprobación: la persona que autentica el token si la hay, si no quien lo declaró.
func DecidedBy(a jigd.Approval) string {
	if d := a.Decision; d != nil {
		if d.Human != "" {
			return d.Human
		}
		return d.By
	}
	return ""
}

// DecisionTitle es el título del aviso de una decisión ya cerrada: el resultado y de qué propuesta (proposal es su número, o "") o
// cambio es, en el idioma de ctx. trunk es el tronco si no es el principal. Es el mismo para todos sus destinatarios, miembros o
// no, así que no dice quién decidió, ni el número de la aprobación, ni el motivo (authz.MembersOnly): cada quien ve el detalle
// al abrirlo.
func DecisionTitle(ctx context.Context, a jigd.Approval, proposal, trunk string) string {
	of := func(change, prop idioma.Con1[string]) string {
		if proposal != "" {
			return prop.T(ctx, textos.ZonaDecisionPropuesta.T(ctx, proposal))
		}
		if task := clip(strings.Join(strings.Fields(a.Task), " "), 100); task != "" {
			return change.T(ctx, textos.ZonaDecisionCambioTarea.T(ctx, task))
		}
		return change.T(ctx, textos.ZonaDecisionCambio.T(ctx))
	}
	title := ""
	switch {
	case a.State == "landed" && a.Tx != nil:
		as := trunk + "@" + strconv.FormatUint(*a.Tx, 10)
		switch {
		case proposal != "":
			return textos.ZonaDecisionPropuestaEntroComo.T(ctx, textos.ZonaDecisionPropuesta.T(ctx, proposal), as)
		case strings.TrimSpace(a.Task) != "":
			return textos.ZonaDecisionCambioEntroComo.T(ctx, textos.ZonaDecisionCambioTarea.T(ctx, clip(strings.Join(strings.Fields(a.Task), " "), 100)), as)
		}
		return textos.ZonaDecisionCambioEntroComo.T(ctx, textos.ZonaDecisionCambio.T(ctx), as)
	case a.State == "landed":
		title = of(textos.ZonaDecisionCambioEntro, textos.ZonaDecisionPropuestaEntro)
	case a.State == "rejected" && approvals.Withdrawn(a):
		title = of(textos.ZonaDecisionCambioRetirado, textos.ZonaDecisionPropuestaRetirada)
	case a.State == "rejected":
		title = of(textos.ZonaDecisionCambioRechazado, textos.ZonaDecisionPropuestaRechazada)
	case a.State == "blocked":
		title = of(textos.ZonaDecisionCambioNoPudo, textos.ZonaDecisionPropuestaNoPudo)
	default:
		title = of(textos.ZonaDecisionCambioDecidido, textos.ZonaDecisionPropuestaDecidida)
	}
	if trunk != "" {
		title = textos.ZonaAvisoEnTronco.T(ctx, title, trunk)
	}
	return title
}

// decisionEvent avisa de que una aprobación que se vio pendiente ya tiene resultado. Va a quien responde por el agente autor y,
// si el cambio entró y su land declaró a una persona, a ella; nunca a quien decidió. Cierra el aviso de pendiente.
func (w *Watcher) decisionEvent(ctx context.Context, p store.Project, h approvals.Held) error {
	a, subject := h.Approval, approvals.Subject(h.Trunk, h.ID)
	human := ""
	var tx uint64
	if a.Tx != nil && h.Trunk == "" { // el índice y los enlaces de un @N son de principal
		tx = *a.Tx
		if rec, err := w.Q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)}); err == nil && rec.Human != nil {
			human = *rec.Human
		}
	}
	var href, proposal string
	if h.Trunk == "" {
		href, proposal = w.approvalHref(ctx, p, a.ID)
	} else {
		href = w.base(p) + "/aprobaciones/historial?destino=" + url.QueryEscape(h.Trunk)
	}
	say := inEachLanguage(ctx, func(c context.Context) string { return DecisionTitle(c, a, proposal, h.Trunk) })
	ev := notify.Event{
		Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindDecision, Tx: tx, Actor: a.Agent, Task: a.Task, Subject: subject,
		Title: say[idioma.ES].Title, Wordings: say, Body: clip(mensaje.Titulo(a.Motive), 300), Href: href,
		Data:     map[string]any{"human": human, "estado": a.State, "decidio": DecidedBy(a), "retirada": approvals.Withdrawn(a)},
		Key:      fmt.Sprintf("decision:%s:%s:%d", p.ID, subject, a.CreatedMs),
		Resolves: notify.KindApproval,
	}
	if by := DecidedBy(a); by != "" {
		if u, err := antes.User(ctx, w.Q, strings.ToLower(by)); err == nil {
			ev.Except = []uuid.UUID{u.ID}
		}
	}
	_, err := w.Hub.Publish(ctx, ev)
	return err
}

// approvalHref es dónde mirar una aprobación ya decidida. Si retenía la unión de una propuesta, en ella (y la devuelve): el
// historial es de los miembros y la propuesta enseña a cada quien lo que le toca. Si no, en el historial.
func (w *Watcher) approvalHref(ctx context.Context, p store.Project, approval string) (href, proposal string) {
	proposal, err := w.Q.ProposalHeldBy(ctx, store.ProposalHeldByParams{ProjectID: p.ID, Approval: approval})
	if err == nil {
		return w.base(p) + "/propuestas/" + proposal, proposal
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		slog.Debug("vivo: propuesta de la aprobación", "proyecto", p.Slug, "error", err)
	}
	return w.base(p) + "/aprobaciones/historial", ""
}

// pendingKey es la clave del aviso de «espera aprobación».
func pendingKey(p store.Project, h approvals.Held) string {
	return fmt.Sprintf("aprobacion:%s:%s:%d", p.ID, approvals.Subject(h.Trunk, h.ID), h.CreatedMs)
}

// decisionGap es cuánto atrás mira la primera lectura: lo que se decidió entre que el proceso anterior dejó de mirar y este
// empezó (una actualización o un reinicio).
const decisionGap = 15 * time.Minute

// recentDecisions avisa de lo decidido hace poco sobre aprobaciones que sí se anunciaron (la clave del aviso evita repetirlo) y
// deja en cur las aprobadas que todavía están entrando, para avisar de cómo acaban.
func (w *Watcher) recentDecisions(ctx context.Context, p store.Project, list []approvals.Held, cur map[string]bool) (failed error) {
	for _, a := range list {
		subject := approvals.Subject(a.Trunk, a.ID)
		if a.Pending() || a.Decision == nil || time.Since(time.UnixMilli(a.Decision.Time)) > decisionGap {
			continue
		}
		announced, err := w.Q.HubEventExists(ctx, pendingKey(p, a))
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("aviso de decisión: %w", err)) // idioma: no: registro
		}
		if !announced {
			continue
		}
		if a.State == "approved" {
			cur[subject] = false
			continue
		}
		if err := w.decisionEvent(ctx, p, a); err != nil {
			failed = errors.Join(failed, fmt.Errorf("aviso de decisión: %w", err)) // idioma: no: registro
			cur[subject] = false
		}
	}
	return failed
}

// clip recorta por caracteres, sin partir uno en dos.
func clip(s string, n int) string {
	s = strings.TrimSpace(tapado.Texto(s)) // recortada antes, media clave ya no se reconocería
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}
