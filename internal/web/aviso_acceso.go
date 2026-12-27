package web

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/config"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Topes de avisos de acceso en 24 horas. El de quien añade vale siempre; en la nube, donde cualquiera crea organizaciones, también
// hay tope por organización y por persona avisada.
var (
	accessByActor  = newLimiter(20, 24*time.Hour)
	accessByOrg    = newLimiter(50, 24*time.Hour)
	accessToPerson = newLimiter(10, 24*time.Hour)
	// Propuestas de ser dueña, por organización y persona: retirar y volver a proponer abre otra.
	accessOwnerOffer = newLimiter(3, 24*time.Hour)
)

type accessQuota struct {
	l   *limiter
	Key string `json:"-"`
}

// evAccess avisa a una persona de que `by` le dio acceso a `dest` (un proyecto o una organización de `org`). Los agentes no leen
// avisos, darse acceso a uno mismo no avisa y a quien bloqueó a `by` no le llega. Quien da acceso elige a quién y cuántas veces, así
// que hay un solo aviso por persona y destino, aunque se quite y se vuelva a poner, además de los topes (`extra` suma los de quien
// llama). El texto es fijo y solo lleva identificadores, nunca nombres libres. Va sin proyecto para que no salga por el flujo en vivo
// del proyecto ni por sus webhooks.
func (s *Server) evAccess(ctx context.Context, by store.User, handle string, org uuid.UUID, dest string, ev notify.Event, extra ...accessQuota) {
	if s.vivo.hub == nil {
		return
	}
	to, err := s.q.GetUserByHandle(ctx, strings.ToLower(strings.TrimSpace(handle)))
	if err != nil || to.Kind != "person" || to.ID == by.ID {
		return
	}
	if blocked, err := s.com.Blocked(ctx, by, to); err != nil || blocked {
		return
	}
	// El cupo se reserva antes de publicar y se devuelve si no salió un aviso nuevo (quitar y volver a añadir no lo gasta).
	limits := []accessQuota{{accessByActor, by.ID.String()}}
	if s.cfg.Mode == config.ModeCloud {
		limits = append(limits, accessQuota{accessByOrg, org.String()}, accessQuota{accessToPerson, to.ID.String()})
	}
	limits = append(limits, extra...)
	for i, q := range limits {
		if !q.l.allow(q.Key) {
			for _, taken := range limits[:i] {
				taken.l.refund(taken.Key)
			}
			return
		}
	}
	ev.Kind, ev.Actor, ev.Targets = notify.KindAccess, by.Handle, []uuid.UUID{to.ID}
	ev.Data = map[string]any{"por": by.Handle} // para denunciar o bloquear desde el aviso
	ev.Subject = "acceso " + dest
	ev.Key = "acceso:" + dest + ":" + to.ID.String()
	sent, err := s.vivo.hub.Publish(ctx, ev)
	if err != nil {
		slog.Warn("cuentas: no se pudo avisar el acceso", "destino", ev.Href, "error", err)
	}
	if !sent {
		for _, q := range limits {
			q.l.refund(q.Key)
		}
	}
}

// evOwnerOffer avisa a `handle` de la propuesta de ser dueña de `org` que `by` le acaba de hacer, si quedó por contestar; el enlace
// lleva a donde se acepta. La clave lleva quién propone y desde cuándo está pendiente: insistir no repite, y tras rechazarla o
// retirarla la siguiente vuelve a avisar, hasta el tope.
func (s *Server) evOwnerOffer(ctx context.Context, by store.User, org store.Organization, handle, title string) {
	to, err := s.q.GetUserByHandle(ctx, strings.ToLower(strings.TrimSpace(handle)))
	if err != nil {
		return
	}
	offer, err := s.q.GetOwnerOffer(ctx, store.GetOwnerOfferParams{OrgID: org.ID, UserID: to.ID})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("cuentas: no se pudo leer la propuesta de ser dueña", "organización", org.Slug, "error", err)
		}
		return
	}
	dest := "duenos:" + org.ID.String() + ":" + by.ID.String() + ":" + strconv.FormatInt(offer.OwnerOfferedAt.Time.UnixMicro(), 10)
	s.evAccess(ctx, by, to.Handle, org.ID, dest, notify.Event{Title: title, Href: "/orgs",
		Body: textos.EnjambreAgentesDuenoPropone.T(idioma.Con(ctx, to.Language), by.Handle)},
		accessQuota{accessOwnerOffer, org.ID.String() + ":" + to.ID.String()})
}
