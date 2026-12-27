package accounts

// Cuánto lleva una cuenta de los topes de este paquete («jh topes»). Los nombres salen por la API y jh: van en español.
// Cada línea sale de la misma consulta y de la misma función
// de tope que decide en el alta o en la escritura, y ninguna gasta nada. Quién puede preguntar por quién lo decide quien llama.

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/tope"
)

func stampTimes(in []pgtype.Timestamptz) []time.Time {
	out := make([]time.Time, len(in))
	for i, t := range in {
		out[i] = t.Time
	}
	return out
}

// Usage son los topes que son solo de una persona: agentes, altas de agentes e invitaciones. A un agente no le salen: no puede
// gastar ninguno, y son de la cuenta de su responsable.
func (s *Service) Usage(ctx context.Context, c Caller) ([]tope.Consumo, error) {
	if !c.Actor.IsHuman() {
		return nil, nil
	}
	now := s.now()
	since := now.Add(-dailyWindow)
	active, daily, invites := 0, 0, 0
	if !c.Actor.Admin { // la administración está exenta de los tres
		daily, invites = s.AgentsPerDay, MaxInvitesPerDay
		if s.AgentsPerPerson > 0 {
			var err error
			if active, err = s.agentCap(ctx, s.q, c.Actor.ID); err != nil {
				return nil, err
			}
		}
	}
	n, err := s.q.CountActiveAgentsOfPerson(ctx, store.CountActiveAgentsOfPersonParams{UserID: c.Actor.ID})
	if err != nil {
		return nil, err
	}
	created, err := s.q.ListAgentCreationTimes(ctx, store.ListAgentCreationTimesParams{Person: c.Actor.ID, Since: ts(since)})
	if err != nil {
		return nil, err
	}
	sent, err := s.q.ListInviteSentTimes(ctx, store.ListInviteSentTimesParams{UserID: c.Actor.ID, Since: ts(since)})
	if err != nil {
		return nil, err
	}
	return []tope.Consumo{
		tope.Counted("agents_active", "Agentes propios activos", int64(active), int64(n), "No se libera solo: desactiva uno que no uses."), // idioma: no
		tope.Windowed("agent_creations", "Altas de agentes en 24 horas", daily, stampTimes(created), dailyWindow, now),                     // idioma: no
		tope.Windowed("invitations_sent", "Invitaciones mandadas en 24 horas", invites, stampTimes(sent), dailyWindow, now),                // idioma: no
	}, nil
}

// PendingInvitesUsage son las invitaciones sin contestar de una organización frente a su tope.
func (s *Service) PendingInvitesUsage(ctx context.Context, org uuid.UUID) (tope.Consumo, error) {
	n, err := s.q.CountPendingMemberInvites(ctx, org)
	if err != nil {
		return tope.Consumo{}, err
	}
	return tope.Counted("invitations_pending", "Invitaciones sin contestar", MaxPendingInvites, int64(n), // idioma: no
		"Se libera al aceptarse, rechazarse, retirarse o vencer."), nil // idioma: no
}

// Usage son los proyectos que by ha creado, importado o derivado en 24 horas. false: no tiene ese tope.
func (l *DailyLimit) Usage(ctx context.Context, by uuid.UUID) (tope.Consumo, bool, error) {
	subject, limited, err := l.subject(ctx, by)
	if err != nil || !limited {
		return tope.Consumo{}, false, err
	}
	c, err := l.of(ctx, subject)
	return c, err == nil, err
}

// OrgUsage es Usage de lo que cuenta contra la organización (lo de sus agentes). false: la instalación no tiene ese tope.
func (l *DailyLimit) OrgUsage(ctx context.Context, org uuid.UUID) (tope.Consumo, bool, error) {
	if l == nil || l.PerDay <= 0 {
		return tope.Consumo{}, false, nil
	}
	c, err := l.of(ctx, org)
	return c, err == nil, err
}

func (l *DailyLimit) of(ctx context.Context, subject uuid.UUID) (tope.Consumo, error) {
	now := l.now()
	times, err := store.New(l.Pool).ListCreationTimes(ctx, store.ListCreationTimesParams{Subject: subject,
		Since: pgtype.Timestamptz{Time: now.Add(-dailyWindow), Valid: true}})
	if err != nil {
		return tope.Consumo{}, err
	}
	return tope.Windowed("projects_created", "Proyectos creados, importados o derivados en 24 horas", l.PerDay, stampTimes(times), dailyWindow, now), nil // idioma: no
}

// textKinds son los tipos de escritura con tope propio, con el nombre que llevan fuera.
var textKinds = []struct{ kind, key string }{
	{conv.WriteComment, "comments"}, {conv.WriteIssue, "issues"}, {conv.WriteDiscussion, "discussions"},
	{conv.WriteLabel, "labels"}, {conv.WriteNote, "incident_notes"},
}

// Usage es lo que by (una persona o un agente) lleva escrito, con los topes que le tocan en un proyecto donde tiene rol (member)
// o donde no. A quien está exento no le sale nada, salvo los issues si es un agente: ese tope le alcanza igual.
func (l *TextLimit) Usage(ctx context.Context, q store.Querier, by uuid.UUID, member bool) ([]tope.Consumo, error) {
	u, err := q.GetUser(ctx, by)
	if err != nil {
		return nil, err
	}
	account, limited, err := quotaSubject(ctx, q, by)
	if err != nil || !limited && u.Kind != "agent" {
		return nil, err
	}
	return l.usage(ctx, q, account, u, member, !limited)
}

// OrgUsage es lo que llevan escrito los agentes de la organización, que cuentan contra ella, en sus proyectos (donde tienen
// rol). El tope de issues es el de un agente.
func (l *TextLimit) OrgUsage(ctx context.Context, q store.Querier, org uuid.UUID) ([]tope.Consumo, error) {
	return l.usage(ctx, q, org, store.User{Kind: "agent"}, true, false)
}

func (l *TextLimit) usage(ctx context.Context, q store.Querier, account uuid.UUID, u store.User, member, onlyIssues bool) ([]tope.Consumo, error) {
	now := l.now()
	rows, err := q.ListTextWrites(ctx, store.ListTextWritesParams{Account: account,
		Since: pgtype.Timestamptz{Time: now.Add(-dailyWindow), Valid: true}})
	if err != nil {
		return nil, err
	}
	var out []tope.Consumo
	bytesCap := 0
	for _, k := range textKinds {
		if onlyIssues && k.kind != conv.WriteIssue {
			continue
		}
		perHour, perDay, perBytes, what, err := l.caps(ctx, u, k.kind, member)
		if err != nil {
			return nil, err
		}
		if k.kind == conv.WriteComment {
			bytesCap = perBytes
		}
		var times []time.Time
		for _, r := range rows {
			if l.class(r.Kind) == l.class(k.kind) {
				times = append(times, r.CreatedAt.Time)
			}
		}
		if perHour > 0 {
			out = append(out, tope.Windowed(k.key+"_hour", firstUpper(what)+" por hora", perHour, times, time.Hour, now)) // idioma: no
		}
		if perDay > 0 {
			out = append(out, tope.Windowed(k.key+"_day", firstUpper(what)+" en 24 horas", perDay, times, dailyWindow, now)) // idioma: no
		}
	}
	if bytesCap > 0 {
		c := tope.Consumo{Key: "text_bytes_day", Label: "Texto escrito en 24 horas", Limit: int64(bytesCap), Unit: "bytes", Window: dailyWindow} // idioma: no
		for _, r := range rows {                                                                                                                 // del más viejo al más nuevo
			c.Used += int64(r.Bytes)
		}
		if len(rows) > 0 {
			c.FreesAt = rows[0].CreatedAt.Time.Add(dailyWindow)
		}
		if over := c.Used - c.Limit; over >= 0 { // lleno: hay sitio cuando salga lo que sobra
			for _, r := range rows {
				c.FreesAt = r.CreatedAt.Time.Add(dailyWindow)
				if over -= int64(r.Bytes); over < 0 {
					break
				}
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func firstUpper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// OpenUsage es cuántos issues y discusiones tiene abiertos quien responde por by donde un proyecto o su organización le ponen
// tope; vacío si no se lo ponen (o by tiene rol en él).
func (l *TextLimit) OpenUsage(ctx context.Context, q store.Querier, project, by uuid.UUID) ([]tope.Consumo, error) {
	var out []tope.Consumo
	for _, k := range []struct{ kind, key, label string }{
		{conv.WriteIssue, "open_issues", "Issues abiertos a la vez"},                // idioma: no
		{conv.WriteDiscussion, "open_discussions", "Discusiones abiertas a la vez"}, // idioma: no
	} {
		most, err := l.openCaps(ctx, q, project, by, k.kind)
		if err != nil {
			return nil, err
		}
		if most.project > 0 {
			n, err := openCount(ctx, q, project, most.account, k.kind)
			if err != nil {
				return nil, err
			}
			out = append(out, tope.Counted(k.key, k.label+" en este proyecto", int64(most.project), n, "Se libera al cerrarse alguno.")) // idioma: no
		}
		if most.org > 0 {
			n, err := orgOpenCount(ctx, q, most.orgID, most.account, k.kind)
			if err != nil {
				return nil, err
			}
			out = append(out, tope.Counted(k.key+"_org", k.label+" en toda la organización", int64(most.org), n, "Se libera al cerrarse alguno.")) // idioma: no
		}
	}
	return out, nil
}
