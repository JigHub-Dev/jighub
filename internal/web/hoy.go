package web

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/hoy"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/parte"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// El correo del resumen, diario o semanal, que está apagado hasta que la persona lo enciende en los ajustes de avisos
// (docs/diseno/RESUMEN-DEL-DIA.md). Las cifras las arman internal/hoy y, además, internal/parte (hoy_correo.go).

const (
	dayDigestBatch  = 500 // correos que se preparan por frecuencia y pasada; los demás, en la siguiente
	dayChoicesLimit = 200 // proyectos que ofrece el formulario
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /ajustes/avisos/resumen", s.needUser(s.todayEmail))
	})
}

// todayAccess es lo que u puede ver ahora. inMail: solo lo que un correo puede nombrar, lo de proyectos.
// Con error no hay acceso: un resumen armado sin los proyectos diría que no espera nada.
func (s *Server) todayAccess(ctx context.Context, u store.User, window time.Duration, inMail bool) (hoy.Access, error) {
	projects, _, err := s.readableProjects(ctx, &u)
	if err != nil {
		return hoy.Access{}, err
	}
	narrowed := false
	if inMail { // lo que la persona eligió y lo que su organización deja salir a esa dirección (notify/correo_de_dominio.go)
		keep, err := s.mailKeeps(ctx, u.ID)
		if err != nil {
			return hoy.Access{}, err
		}
		narrowed = keep.narrowed
		projects = slices.DeleteFunc(slices.Clone(projects), func(p store.Project) bool { return !keep.has(p) })
	}
	readers, me := notify.NewReader(s.q), actorOf(&u)
	return hoy.Access{
		Projects: projects,
		Window:   window,
		Queue: func(ctx context.Context) (porrevisar.Queue, error) {
			return porrevisar.Service{Q: s.q, Props: s.props, Authz: s.authz, JD: s.jd}.Queue(ctx, me, projects)
		},
		Member: func(p store.Project) bool { return s.isMember(ctx, p, &u) },
		Shows: func(kind string, project *uuid.UUID) bool {
			if inMail && (project == nil || narrowed && !slices.ContainsFunc(projects, func(p store.Project) bool { return p.ID == *project })) {
				return false
			}
			return readers.Shows(ctx, me, kind, project, nil)
		},
	}, nil
}

// todayChoices son los proyectos de los que u es miembro, con los ya elegidos marcados.
// Con error no hay lista: una incompleta, al guardarla, quitaría proyectos elegidos.
func (s *Server) todayChoices(ctx context.Context, u store.User, chosen []uuid.UUID) ([]vcuentas.ResumenChoice, error) {
	projects, _, err := s.readableProjects(ctx, &u)
	if err != nil {
		return nil, err
	}
	projects = s.mayBeMember(ctx, u, projects)
	orgs := map[uuid.UUID]string{}
	var out []vcuentas.ResumenChoice
	for _, p := range projects {
		on := slices.Contains(chosen, p.ID)
		if len(out) >= dayChoicesLimit && !on {
			continue
		}
		member, err := s.authz.Membership(ctx, actorOf(&u), authz.ProjectRes(p))
		if err != nil {
			return nil, err
		}
		if !member {
			continue
		}
		slug, ok := orgs[p.OrgID]
		if !ok {
			org, err := s.q.GetOrg(ctx, p.OrgID)
			if err != nil {
				return nil, err
			}
			slug, orgs[p.OrgID] = org.Slug, org.Slug
		}
		out = append(out, vcuentas.ResumenChoice{ID: p.ID.String(), Name: slug + "/" + p.Slug, On: on})
	}
	slices.SortFunc(out, func(a, b vcuentas.ResumenChoice) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// mayBeMember deja, con una sola consulta, los proyectos en los que u puede ser miembro (su organización, o un rol directo o de
// equipo), para no preguntar isMember por cada proyecto público. Quien administra la instalación lo es de todos.
func (s *Server) mayBeMember(ctx context.Context, u store.User, projects []store.Project) []store.Project {
	if u.IsInstanceAdmin || len(projects) == 0 {
		return projects
	}
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	tied, err := s.q.ListProjectsTiedTo(ctx, store.ListProjectsTiedToParams{Ids: ids, Member: u.ID})
	if err != nil { // sin la consulta se pregunta uno a uno, como si no existiera
		slog.WarnContext(ctx, "resumen del día: proyectos propios", "error", err)
		return projects
	}
	return slices.DeleteFunc(slices.Clone(projects), func(p store.Project) bool { return !slices.Contains(tied, p.ID) })
}

func (s *Server) todayEmail(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	every := r.PostFormValue("frecuencia")
	if every != notify.EveryNever && !s.vivo.Mail {
		s.finish(w, r, "/ajustes/avisos", errString(textos.ResumenCorreoSinCorreo.T(ctx)), "")
		return
	}
	if every != notify.EveryNever && every != notify.EveryDay && every != notify.EveryWeek {
		s.finish(w, r, "/ajustes/avisos", errString(textos.ResumenCorreoElige.T(ctx)), "")
		return
	}
	_, sched, err := notify.DaySettings(ctx, s.q, u.ID)
	if err != nil {
		s.finish(w, r, "/ajustes/avisos", err, "")
		return
	}
	if r.PostForm.Has("hora") {
		if sched.Hour, err = strconv.Atoi(r.PostForm.Get("hora")); err != nil {
			sched.Hour = -1
		}
	}
	if r.PostForm.Has("zona") {
		sched.Zone = cmp.Or(strings.TrimSpace(r.PostForm.Get("zona")), "UTC")
	}
	if r.PostForm.Has("con_proyectos") { // sin la marca, el formulario no traía la lista: se queda la que había
		choices, err := s.todayChoices(ctx, u, sched.Projects)
		if err != nil {
			s.finish(w, r, "/ajustes/avisos", err, "")
			return
		}
		sched.Projects = nil
		for _, c := range choices {
			if id, err := uuid.Parse(c.ID); err == nil && slices.Contains(r.PostForm["proyecto"], c.ID) {
				sched.Projects = append(sched.Projects, id)
			}
		}
		// Marcó alguno que ya no vale: sin ninguno serían todos, que es justo lo que no pidió.
		if len(r.PostForm["proyecto"]) > 0 && len(sched.Projects) == 0 || len(sched.Projects) > notify.DayMaxProjects {
			s.finish(w, r, "/ajustes/avisos", errString(textos.ResumenCorreoDemasiados.T(ctx, notify.DayMaxProjects)), "")
			return
		}
	}
	// Check va aparte para decirle qué está mal: finish daría su error por un fallo nuestro.
	if err := sched.Check(); err != nil {
		s.finish(w, r, "/ajustes/avisos", errString(vbase.Capitalize(idioma.Mensaje(ctx, err))+"."), "")
		return
	}
	if err := notify.SetDaySchedule(ctx, s.q, u.ID, sched); err != nil {
		s.finish(w, r, "/ajustes/avisos", err, "")
		return
	}
	_, err = notify.SetDayFrequency(ctx, s.q, u.ID, every)
	msg := textos.ResumenCorreoApagado.T(ctx)
	switch every {
	case notify.EveryDay:
		msg = textos.ResumenCorreoCadaDia.T(ctx)
	case notify.EveryWeek:
		msg = textos.ResumenCorreoCadaSemana.T(ctx)
	}
	s.finish(w, r, "/ajustes/avisos", err, msg)
}

// dailyDigests prepara el correo de quienes lo encendieron y a quienes ya les llegó su hora: el del día y el de la semana (desde
// el lunes). Corre con el mantenimiento y es idempotente: cada día o semana de cada persona se prepara una vez.
func (s *Server) dailyDigests(ctx context.Context, now time.Time) (int, error) {
	now = now.UTC()
	sent, err := s.summaryDigests(ctx, now, false)
	if err != nil {
		return sent, err
	}
	n, err := s.summaryDigests(ctx, now, true)
	return sent + n, err
}

// summaryDigests prepara los de una frecuencia.
func (s *Server) summaryDigests(ctx context.Context, now time.Time, weekly bool) (int, error) {
	hub := s.vivo.hub
	if hub == nil {
		hub = notify.New(s.q, nil, nil)
	}
	sent, done, after := 0, 0, uuid.Nil
	for {
		rows, err := s.q.ListDailySummaryUsers(ctx, store.ListDailySummaryUsersParams{Weekly: weekly, After: after, Tope: dayDigestBatch})
		if err != nil {
			return sent, err
		}
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return sent, err
			}
			after = row.ID
			period, due := notify.DaySchedule{Hour: int(row.SummaryHour), Zone: row.SummaryTimezone}.Due(now, weekly)
			if !due || row.SummaryPeriod == period {
				continue
			}
			if done == dayDigestBatch {
				return sent, nil
			}
			done++
			told, err := s.prepareSummary(ctx, hub, row.ID, now, weekly, period)
			if err != nil {
				// El fallo de una persona no deja sin resumen a las demás: su periodo no se anota y se reintenta.
				slog.Warn("resumen del día: no se pudo dejar el aviso", "usuario", row.ID, "error", err)
				continue
			}
			if told {
				sent++
			}
		}
		if len(rows) < dayDigestBatch {
			return sent, nil
		}
	}
}

// prepareSummary deja el aviso de una persona, si pasó algo. Si no se pudo armar no se anota y se reintenta.
func (s *Server) prepareSummary(ctx context.Context, hub *notify.Hub, id uuid.UUID, now time.Time, weekly bool, period string) (bool, error) {
	u, err := s.q.GetUser(ctx, id)
	if err != nil {
		slog.Warn("resumen del día: no se pudo leer la cuenta", "error", err)
		return false, nil
	}
	prefs, err := s.q.GetPrefs(ctx, id)
	if err != nil {
		slog.Warn("resumen del día: no se pudo armar", "usuario", u.Handle, "error", err)
		return false, nil
	}
	ask := summaryAsk{Weekly: weekly, Until: now, After: prefs.SummarySentAt.Time}
	title, body, named, tell, err := s.composeSummary(ctx, u, ask, false)
	if err != nil {
		slog.Warn("resumen del día: no se pudo armar", "usuario", u.Handle, "error", err)
		return false, nil
	}
	fresh := false
	if tell {
		fresh, err = hub.Publish(ctx, notify.Event{Kind: notify.KindDayDigest, Key: notify.DayDigestKey(id, period), Title: title, Body: body,
			Targets: []uuid.UUID{id}, Href: "/", Mail: notify.CatToday,
			Data: map[string]any{"proyectos": named, "semanal": ask.Weekly, "hasta": ask.Until, "desde": ask.After}})
		if err != nil {
			return false, err
		}
		if fresh {
			if err := s.q.MarkSummarySent(ctx, store.MarkSummarySentParams{UserID: id, At: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
				return false, err
			}
		}
	}
	return fresh, s.q.MarkSummaryPeriod(ctx, store.MarkSummaryPeriodParams{UserID: id, Period: period})
}

// summaryAsk es lo que hace falta para armar un resumen, y para rehacerlo al enviarlo: va en el detalle del aviso.
type summaryAsk struct {
	Weekly bool      `json:"semanal"`
	Until  time.Time `json:"hasta"`
	After  time.Time `json:"desde"` // el envío anterior; cero si no hubo
}

// composeSummary arma el resumen de u con lo que puede ver ahora. full: el del correo, con el detalle de «Mientras no mirabas»;
// sin él, lo que se guarda en la web, que lleva solo cifras y nombres. tell falso: no pasó nada que mandar.
func (s *Server) composeSummary(ctx context.Context, u store.User, ask summaryAsk, full bool) (title, body string, named []uuid.UUID, tell bool, err error) {
	window := hoy.Window
	if ask.Weekly {
		window = 7 * hoy.Window
	}
	ctx = idioma.Con(ctx, u.Language) // el correo y el aviso van en el idioma de la persona
	access, err := s.todayAccess(ctx, u, window, true)
	if err != nil {
		return "", "", nil, false, err
	}
	sum, err := hoy.Load(ctx, s.q, u.ID, access, ask.Until)
	if err != nil {
		return "", "", nil, false, err
	}
	wk, err := hoy.LoadWeek(ctx, s.q, u.ID, access, sum, ask.After)
	if err != nil {
		return "", "", nil, false, err
	}
	since := ask.Until.Add(-window)
	if !ask.After.IsZero() {
		since = ask.After // desde el correo anterior
	}
	rep, err := s.mailReport(ctx, u, since, ask.Until)
	if err != nil {
		return "", "", nil, false, err
	}
	rep.Needs = decidable(rep.Needs, sum) // «Te espera», como en Inicio
	lines := make([]notify.DayLine, len(sum.Agents))
	for i, a := range sum.Agents {
		lines[i] = notify.DayLine{Agent: parte.Line(a.Name), Changes: a.Changes, Reverted: a.Reverted, Projects: a.Projects}
	}
	counts := notify.DayCounts{Changes: sum.Changes, Reverted: len(sum.Reverts), Questions: len(sum.Questions),
		Proposals: len(sum.Proposals), Pending: sum.PendingTotal(), ToReview: sum.ToReviewTotal, Week: ask.Weekly, Proceeded: len(sum.Proceeded),
		Partial: sum.MoreAnnouncements || sum.MoreProceeded || sum.Truncated || wk.Truncated || rep.Omitted > 0}
	if full { // texto de un agente: en una línea y solo en el correo, no en el aviso de la web
		for _, q := range sum.Proceeded {
			counts.Unanswered = append(counts.Unanswered, parte.Join(q.Project, parte.Line(q.Agent)+": "+parte.Line(q.Text), "siguió con: "+parte.Line(q.IfNoAnswer)))
		}
	}
	for _, a := range sum.Announcements {
		counts.Announcements = append(counts.Announcements, a.Project+" #"+strconv.Itoa(a.Number))
	}
	for _, p := range wk.Landed {
		counts.Landed = append(counts.Landed, notify.DayProject{Name: p.Project, Changes: p.Changes})
	}
	for _, r := range wk.Reviews {
		mark := " #"
		if r.Land {
			mark = " @"
		}
		counts.Reviews = append(counts.Reviews, r.Project+mark+strconv.FormatInt(r.Number, 10))
	}
	ids, happened := mailReportLines(ctx, rep, since, &counts, full)
	named = slices.Concat(wk.ProjectIDs, ids)
	slices.SortFunc(named, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
	named = slices.Compact(named)
	// Sin un proyecto que nombrar no habría con qué comprobar el permiso al enseñarlo: no se deja.
	if !wk.News && !happened || len(named) == 0 {
		return "", "", nil, false, nil
	}
	if ask.Weekly { // después de decidir si sale: esto solo no hace salir un correo
		waiting, more := s.weeklyAwaiting(ctx, u, access)
		counts.Awaiting = waiting
		named = append(named, more...)
		slices.SortFunc(named, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
		named = slices.Compact(named)
	}
	title, body = notify.DayText(ctx, counts, lines)
	return title, body, named, true, nil
}

// RebuildSummary es el notify.Resummarize del correo: el resumen con su detalle y con lo que la persona lee al enviarlo.
func (s *Server) RebuildSummary(ctx context.Context, user uuid.UUID, detail []byte) (string, string, bool, error) {
	var ask summaryAsk
	if json.Unmarshal(detail, &ask) != nil || ask.Until.IsZero() {
		return "", "", false, nil
	}
	u, err := s.q.GetUser(ctx, user)
	if err != nil {
		return "", "", false, err
	}
	if u.DisabledAt.Valid {
		return "", "", false, nil
	}
	title, body, _, tell, err := s.composeSummary(ctx, u, ask, true)
	return title, body, tell, err
}
