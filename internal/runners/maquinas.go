package runners

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/scope"
	"jighub/internal/store"
)

// El estado de las máquinas de un proyecto, para quien es miembro: sin claves ni direcciones. Junta el registro (de quién es,
// si aún puede correrlo, si puede recibir secretos, la última vez que pidió un token) con lo que jig dice de las conectadas
// ahora (etiquetas y ocupación).

// seenRecently: sin jig, una máquina se da por encendida si pidió un token hace poco (duran 5 minutos).
const seenRecently = 10 * time.Minute

// Machine es una máquina asignada al proyecto.
type Machine struct {
	ID       string
	Name     string
	OS       string
	Owner    string
	LastSeen time.Time // cero: nunca dio señales
	Online   bool
	Busy     bool
	CanRun   bool     // quien la registró aún administra el proyecto
	Secrets  bool     // autorizada a recibir secretos de tareas
	Labels   []string // las que anunció a jig; nil si no está conectada o jig no lo dijo
	// Cooldown: hasta entonces jig no le da trabajo.
	Cooldown time.Time
}

// Fleet es lo que se sabe de las máquinas que podrían correr algo del proyecto.
type Fleet struct {
	Machines []Machine
	// Live dice que jig contestó: Online, Busy y Labels son los suyos. Sin eso, Online es solo «dio señales hace poco».
	Live bool
	// Others son las conectadas a jig que no están registradas en jighub (las que van con un token propio del servidor).
	Others []Machine
}

// Fleet lee las máquinas del proyecto. live es lo que contestó `runner_list`; answered, si contestó.
func (t Testers) Fleet(ctx context.Context, p store.Project, live []jigd.LiveRunner, answered bool, now time.Time) (Fleet, error) {
	out := Fleet{Machines: []Machine{}, Live: answered}
	rows, err := t.q.ListTaskRunners(ctx, p.ID)
	if err != nil {
		return out, err
	}
	connected := map[string]jigd.LiveRunner{}
	for _, x := range live {
		connected[x.ID] = x
	}
	// Como al emitir el token de la máquina: decide el permiso de su dueña, no la sesión de quien pregunta.
	system := authz.WithoutSession(ctx)
	want := scope.Project(p.JigdProject, scope.Run)
	for _, row := range rows {
		r, err := t.q.GetRunner(ctx, row.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return out, err
		}
		owner, err := t.q.GetUser(ctx, r.OwnerUserID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, err
		}
		m := Machine{ID: r.ID.String(), Name: r.Name, OS: r.MachineOs, Owner: owner.Handle, Secrets: row.Allowed}
		scopes, err := tokenScopes(system, t.q, t.az, r, uuid.Nil)
		if err != nil {
			return out, err
		}
		m.CanRun = !owner.DisabledAt.Valid && slices.Contains(scopes, want)
		if r.LastSeenAt.Valid {
			m.LastSeen = r.LastSeenAt.Time.UTC()
		}
		sub := "runner:" + m.ID
		if x, found := connected[sub]; found {
			delete(connected, sub)
			m.see(x, now)
		} else if !answered {
			m.Online = !m.LastSeen.IsZero() && now.Sub(m.LastSeen) < seenRecently
		}
		out.Machines = append(out.Machines, m)
	}
	for _, x := range connected {
		m := Machine{ID: x.ID, Name: x.ID, CanRun: true}
		m.see(x, now)
		out.Others = append(out.Others, m)
	}
	slices.SortFunc(out.Others, func(a, b Machine) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (m *Machine) see(x jigd.LiveRunner, now time.Time) {
	m.Online, m.Busy = true, x.Job != nil
	m.Labels = append([]string{}, x.Labels...)
	slices.Sort(m.Labels)
	if seen := time.UnixMilli(x.LastSeenMs).UTC(); x.LastSeenMs > 0 && seen.After(m.LastSeen) {
		m.LastSeen = seen
	}
	if until := time.UnixMilli(x.CooldownUntilMs).UTC(); x.CooldownUntilMs > 0 && until.After(now) {
		m.Cooldown = until
	}
}
