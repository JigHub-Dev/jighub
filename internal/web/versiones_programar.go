package web

// Publicar un borrador de versión a una hora (releases/programar.go): quien puede publicarlo la pone o la quita, y al llegar se
// vuelve a mirar, con la misma cuenta y el mismo alcance, que todavía pueda. Si ya no puede, no se publica y queda dicho.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/notify"
	"jighub/internal/releases"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	flashTexts["version-programada"] = [2]string{"ok", "Quedó programada: se publica sola a esa hora si para entonces todavía puedes publicarla."}
	flashTexts["version-desprogramada"] = [2]string{"ok", "Se canceló la publicación programada."}
	vbase.AuditLabels["release.schedule"] = "Programó la publicación de una versión"
	vbase.AuditLabels["release.unschedule"] = "Canceló la publicación programada de una versión"
}

// relSchedule pone o quita la hora de un borrador (`POST /{org}/{proj}/versiones/{tag}/programar`).
func (s *Server) relSchedule(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	tag := r.PathValue("tag")
	cancel := r.FormValue("cancelar") == "1"
	var err error
	if cancel {
		_, err = s.rels.Unschedule(ctx, ref.Project, trunkActor(u), tag)
	} else {
		at, bad := time.Parse(vbase.AnnounceInput, r.FormValue("hora"))
		if bad != nil {
			s.relRender(w, r, ref, &u, "Pon la fecha y la hora en que se publica (UTC).", http.StatusUnprocessableEntity)
			return
		}
		with := releases.ScheduledWith{By: u.ID, CloseMilestone: r.FormValue("cerrar_hito") == "1"}
		if who, ok := authz.ActorFrom(ctx); ok && who.ID == u.ID && who.Token != nil {
			id := who.Token.ID
			with.Token = &id
		} else if tok := sessionToken(r); tok != "" {
			id, serr := s.q.GetSessionID(ctx, auth.SessionHash(tok))
			switch {
			case serr == nil:
				with.Session = &id
			case !errors.Is(serr, pgx.ErrNoRows):
				s.logErr(r, serr)
				s.relRender(w, r, ref, &u, "No pudimos leer tu sesión. No quedó programada: prueba otra vez.", http.StatusInternalServerError)
				return
			}
		}
		_, err = s.rels.Schedule(ctx, ref.Project, trunkActor(u), tag, at, time.Now(), with)
	}
	switch {
	case releases.IsUserError(err) || releases.IsForbidden(err):
		status := http.StatusUnprocessableEntity
		if releases.IsForbidden(err) {
			status = http.StatusForbidden
		}
		s.relRender(w, r, ref, &u, err.Error(), status)
		return
	case errors.Is(err, releases.ErrNotFound):
		s.notFound(w, r)
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se guardó", "No pudimos guardar la publicación programada.")
		return
	}
	action, flash := "release.schedule", "version-programada"
	if cancel {
		action, flash = "release.unschedule", "version-desprogramada"
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		Detail: map[string]any{"tag": tag, "proyecto": ref.Project.Slug}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	s.setFlash(w, flash)
	http.Redirect(w, r, ref.Base()+"/versiones/"+tag, http.StatusSeeOther)
}

// RunScheduledReleases publica los borradores cuya hora llegó (jobs.ReleasePublisher). Lo pasajero queda para la vuelta
// siguiente; lo que no va a salir se desprograma y se dice por qué.
func (s *Server) RunScheduledReleases(ctx context.Context) error {
	if s.rels == nil {
		return nil
	}
	due, err := s.rels.DueReleases(rls.Maintenance(ctx, "versiones programadas: las que ya tocan"), time.Now())
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range due {
		if err := s.publishDue(ctx, d); err != nil {
			errs = append(errs, fmt.Errorf("versión %s: %w", d.Tag, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Server) publishDue(ctx context.Context, d releases.Due) error {
	p, err := s.q.GetProjectByID(rls.Maintenance(ctx, "versiones programadas: el proyecto del borrador"), d.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return nil // su nombre en jig está en duda: se vuelve a mirar cuando se resuelva
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return err
	}
	if s.auth.EnterpriseAdminOnly {
		ctx = authz.OnlyAdminEnterprise(ctx)
	}
	ref := vbase.ProjectRef{Org: org, Project: p}
	ctx, u, why, err := s.scheduledAs(ctx, ref, d.With)
	if err != nil {
		return err
	}
	if why != "" {
		return s.dropScheduled(ctx, ref, d, u, why)
	}
	if lr, err := s.loadStatus(ctx, p); err == nil {
		s.refreshInline(ctx, p, lr.Tip)
	}
	rel, done, err := s.rels.PublishDue(ctx, p, convProject(ref), trunkActor(u), d)
	if releases.IsUserError(err) || releases.IsForbidden(err) {
		return s.dropScheduled(ctx, ref, d, u, err.Error())
	}
	if err != nil || !done {
		return err
	}
	if err := s.rels.StartBuild(p, rel, s.relMtime(ctx, p, rel.Tx)); err != nil {
		s.tellScheduler(ctx, ref, u, rel.Tag, "Publicada "+rel.Tag+", pero sin sus archivos", "No se pudieron preparar los archivos. Pídelos desde la página de la versión.",
			"version-programada-archivos:"+rel.ID.String())
	}
	detail := map[string]any{"tag": rel.Tag, "proyecto": p.Slug, "programada": true}
	if rel.CloseMilestone {
		title, err := s.closeReleaseMilestone(ctx, ref, u, rel.Tag)
		if err != nil { // la versión ya salió: el hito se queda abierto y se dice a quien la programó
			slog.WarnContext(ctx, "versiones programadas: no se cerró el hito", "proyecto", p.Slug, "versión", rel.Tag, "error", err)
			s.tellScheduler(ctx, ref, u, rel.Tag, "Publicada "+rel.Tag+", pero su hito sigue abierto", "No se pudo cerrar el hito al publicar. Ciérralo desde Hitos.",
				"version-programada-hito:"+rel.ID.String())
		} else if title != "" {
			detail["hito_cerrado"] = title
		}
	}
	s.audit.Log(ctx, audit.Event{OrgID: &org.ID, Action: "release.publish", ResourceKind: "project", ResourceID: p.ID.String(),
		Detail: detail}.By(authz.ActorOf(u)))
	return nil
}

// scheduledAs es quien programó tal como puede actuar ahora: con su token o su sesión si lo pidió con uno. why dice por qué ya
// no puede publicar.
func (s *Server) scheduledAs(ctx context.Context, ref vbase.ProjectRef, with releases.ScheduledWith) (context.Context, store.User, string, error) {
	u, err := s.q.GetUser(ctx, with.By)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ctx, store.User{}, "la cuenta que lo programó ya no existe", nil
	case err != nil:
		return ctx, u, "", err
	case u.DisabledAt.Valid:
		return ctx, u, "la cuenta que lo programó está desactivada", nil
	}
	if with.Session != nil {
		in, seen, alive, err := s.autoMergeSession(ctx, u, *with.Session)
		if err != nil {
			return ctx, u, "", err
		}
		if alive {
			ctx, u = in, seen
		} else if ref.Org.RequireSso {
			return ctx, u, "la sesión con la que se programó se cerró y la organización exige SSO", nil
		} else if ref.Org.SessionMaxHours > 0 {
			return ctx, u, "la sesión con la que se programó se cerró y la organización limita cuánto vale una sesión", nil
		}
	}
	actor := authz.ActorOf(u)
	if with.Token != nil {
		tok, err := s.q.GetToken(ctx, *with.Token)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ctx, u, "la credencial con la que se programó ya no existe", nil
		case err != nil:
			return ctx, u, "", err
		case tok.UserID != u.ID || tok.RevokedAt.Valid:
			return ctx, u, "el token con el que se programó está revocado", nil
		case tok.ExpiresAt.Valid && !tok.ExpiresAt.Time.After(time.Now()):
			return ctx, u, "el token con el que se programó venció", nil
		}
		actor = actor.WithToken(tokens.ScopeOf(tok))
	}
	ctx = authz.WithActor(ctx, func() authz.Actor { return actor })
	p := ref.Project
	if p.ArchivedAt.Valid {
		return ctx, u, "el proyecto está archivado", nil
	}
	if s.com != nil {
		blocked, err := s.com.BlockedInProject(ctx, p.ID, u)
		if err != nil {
			return ctx, u, "", err
		}
		if blocked {
			return ctx, u, "la cuenta está bloqueada en el proyecto", nil
		}
		if err := s.com.CheckOrgBlock(ctx, p, u); community.IsUser(err) {
			return ctx, u, err.Error(), nil
		} else if err != nil {
			return ctx, u, "", err
		}
	}
	d, err := s.authz.Decide(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
	if err != nil {
		return ctx, u, "", err
	}
	if !d.Allowed {
		why := "@" + u.Handle + " ya no puede publicar versiones en este proyecto"
		if d.Reason != "" {
			why += " (" + d.Reason + ")"
		}
		return ctx, u, why, nil
	}
	return ctx, u, "", nil
}

// dropScheduled quita la hora, guarda el motivo en el borrador y avisa a quien lo programó (o a quien responde por el agente).
func (s *Server) dropScheduled(ctx context.Context, ref vbase.ProjectRef, d releases.Due, u store.User, why string) error {
	if err := s.rels.GiveUp(ctx, d, why); err != nil {
		return err
	}
	s.tellScheduler(ctx, ref, u, d.Tag, "No se publicó la versión "+d.Tag, vbase.Capitalize(why)+".", fmt.Sprintf("version-programada:%s:%d", d.ID, d.At.Unix()))
	return nil
}

// tellScheduler avisa de lo que pasó a la hora a quien lo programó (o a quien responde por el agente).
func (s *Server) tellScheduler(ctx context.Context, ref vbase.ProjectRef, u store.User, tag, title, body, key string) {
	if u.ID == uuid.Nil || s.vivo.hub == nil {
		return
	}
	to := u.ID
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		to = *u.ResponsibleUserID
	}
	if _, err := s.vivo.hub.Publish(ctx, notify.Event{
		Project: ref.Project, OrgSlug: ref.Org.Slug, Kind: notify.KindDecision, Targets: []uuid.UUID{to}, Subject: "version-" + tag,
		Title: title, Body: body, Href: ref.Base() + "/versiones/" + tag, Key: key,
	}); err != nil {
		slog.WarnContext(ctx, "versiones programadas: no se pudo avisar", "proyecto", ref.Project.Slug, "versión", tag, "error", err)
	}
}
