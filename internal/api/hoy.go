package api

// GET /api/v1/user/today/email es la suscripción al correo del resumen (un agente lee la de quien responde por él); PUT la
// cambia, pide `user.notifications` y es solo de la persona (docs/diseno/RESUMEN-DEL-DIA.md).

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

func (a *API) registerToday() {
	a.handle("GET /api/v1/user/red-projects", a.need(a.redProjects)) // proyectos_en_rojo.go
	a.handle("GET /api/v1/user/today/email", a.need(a.todayEmailGet))
	a.handle("PUT /api/v1/user/today/email", a.need(a.todayEmail))
}

// SetMail dice si esta instalación envía correo: sin él el resumen por correo no se enciende.
func (a *API) SetMail(on bool) { a.mailOn = on }

// todayEmailIn cambia la suscripción: lo que no va se queda como está.
type todayEmailIn struct {
	Frequency string    `json:"frequency,omitempty"` // nunca, dia o semana
	Hour      *int      `json:"hour,omitempty"`      // 0 a 23, en su zona
	Timezone  *string   `json:"timezone,omitempty"`  // IANA, como «America/Bogota»
	Projects  *[]string `json:"projects,omitempty"`  // «org/proyecto»; vacío: todos los suyos
}

type todayEmailJSON struct {
	Frequency string `json:"frequency"`
	Hour      int    `json:"hour"`
	Timezone  string `json:"timezone"`
	// AllProjects dice si eligió proyectos: con false, Projects son los elegidos que este token puede leer.
	AllProjects bool     `json:"all_projects"`
	Projects    []string `json:"projects"`
	Mail        bool     `json:"mail"` // la instalación envía correo
}

// todayEmailState es la suscripción de owner tal como la puede leer c.
func (a *API) todayEmailState(ctx context.Context, c caller, owner uuid.UUID) (todayEmailJSON, error) {
	every, sched, err := notify.DaySettings(ctx, a.d.Q, owner)
	out := todayEmailJSON{Frequency: every, Hour: sched.Hour, Timezone: sched.Zone, AllProjects: len(sched.Projects) == 0, Projects: []string{}, Mail: a.mailOn}
	if err != nil {
		return out, err
	}
	for _, id := range sched.Projects {
		p, err := a.d.Q.GetProjectByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return out, err
		}
		if !a.can(ctx, c, authz.ProjectRead, p) {
			continue
		}
		org, err := a.d.Q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return out, err
		}
		out.Projects = append(out.Projects, org.Slug+"/"+p.Slug)
	}
	slices.Sort(out.Projects)
	return out, nil
}

// todayEmailProjects pasa los «org/proyecto» a sus ids; missing es el primero del que no es miembro, exista o no.
func (a *API) todayEmailProjects(ctx context.Context, c caller, names []string) (ids []uuid.UUID, missing string, err error) {
	for _, name := range names {
		orgSlug, slug, _ := strings.Cut(strings.TrimSpace(name), "/")
		org, err := a.d.Q.GetOrgBySlug(ctx, orgSlug)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, name, nil
		} else if err != nil {
			return nil, "", err
		}
		p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, name, nil
		} else if err != nil {
			return nil, "", err
		}
		if !a.member(ctx, c, p) {
			return nil, name, nil
		}
		if !slices.Contains(ids, p.ID) {
			ids = append(ids, p.ID)
		}
	}
	return ids, "", nil
}

func (a *API) todayEmailGet(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	broken := func(err error) {
		slog.ErrorContext(ctx, "api: correo del resumen", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer.")
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		broken(err)
		return
	}
	owner := u.ID
	if u.Kind == "agent" {
		if u.ResponsibleUserID == nil {
			fail(w, http.StatusNotFound, "not_found", "Este agente no tiene una persona que responda por él.")
			return
		}
		owner = *u.ResponsibleUserID
	}
	out, err := a.todayEmailState(ctx, c, owner)
	if err != nil {
		broken(err)
		return
	}
	ok(w, out)
}

func (a *API) todayEmail(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserNotifications, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserNotifications, "user", c.actor.Handle)
		return
	}
	if c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", "La suscripción al resumen la cambia solo la persona.")
		return
	}
	var in todayEmailIn
	if !readJSON(w, r, &in) {
		return
	}
	invalid := func(msg string) { fail(w, http.StatusUnprocessableEntity, "invalid", msg) }
	broken := func(err error) {
		slog.ErrorContext(ctx, "api: correo del resumen", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar.")
	}
	reschedule := in.Hour != nil || in.Timezone != nil || in.Projects != nil
	switch in.Frequency {
	case "":
		if !reschedule {
			invalid("Manda `frequency`, `hour`, `timezone` o `projects`.")
			return
		}
	case notify.EveryNever:
	case notify.EveryDay, notify.EveryWeek:
		if !a.mailOn {
			fail(w, http.StatusConflict, "conflict", "Esta instalación no envía correo: lo configura quien la administra, con JIGHUB_SMTP_ADDR y JIGHUB_SMTP_FROM.")
			return
		}
	default:
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "frequency", []string{notify.EveryNever, notify.EveryDay, notify.EveryWeek})
		return
	}
	_, sched, err := notify.DaySettings(ctx, a.d.Q, c.actor.ID)
	if err != nil {
		broken(err)
		return
	}
	if in.Hour != nil {
		sched.Hour = *in.Hour
	}
	if in.Timezone != nil {
		sched.Zone = strings.TrimSpace(*in.Timezone)
	}
	if in.Projects != nil {
		if len(*in.Projects) > notify.DayMaxProjects {
			invalid("Se pueden elegir hasta " + strconv.Itoa(notify.DayMaxProjects) + " proyectos.")
			return
		}
		ids, missing, err := a.todayEmailProjects(ctx, c, *in.Projects)
		if err != nil {
			broken(err)
			return
		}
		if missing != "" {
			invalid("No eres miembro de ningún proyecto «" + missing + "».")
			return
		}
		sched.Projects = ids
	}
	if reschedule {
		if err := sched.Check(); err != nil {
			invalid("`hour` y `timezone`: " + err.Error() + ".")
			return
		}
	}
	if err := a.allOrNothing(ctx, func(q store.Querier) error {
		if reschedule {
			if err := notify.SetDaySchedule(ctx, q, c.actor.ID, sched); err != nil {
				return err
			}
		}
		if in.Frequency == "" {
			return nil
		}
		_, err := notify.SetDayFrequency(ctx, q, c.actor.ID, in.Frequency)
		return err
	}); err != nil {
		broken(err)
		return
	}
	out, err := a.todayEmailState(ctx, c, c.actor.ID)
	if err != nil {
		broken(err)
		return
	}
	ok(w, out)
}
