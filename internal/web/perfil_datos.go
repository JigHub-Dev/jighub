package web

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

// Lo que la página de perfil calcula además de las cifras: el calendario del año, los proyectos y lo que le falta a una cuenta
// recién creada.

var mesesLargos = [...]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"} // idioma: no

// Medidas del calendario, en unidades del SVG (una unidad es un píxel a tamaño natural).
const (
	calStep  = 13
	calCell  = 10
	calLeft  = 28
	calTop   = 18
	calWeeks = 53
)

func fechaLarga(t time.Time) string {
	return strconv.Itoa(t.Day()) + " de " + mesesLargos[t.Month()-1] + " de " + strconv.Itoa(t.Year()) // idioma: no
}

// fechaLargaEn y desdeEn son fechaLarga y desde en el idioma de quien mira.
func fechaLargaEn(ctx context.Context, t time.Time) string {
	if idioma.Actual(ctx) == idioma.ES {
		return fechaLarga(t)
	}
	return idioma.Dia(ctx, t)
}

func desdeEn(ctx context.Context, t time.Time) string {
	if idioma.Actual(ctx) == idioma.ES {
		return desde(t)
	}
	return t.Format("January 2006")
}

func desde(t time.Time) string {
	return mesesLargos[t.Month()-1] + " de " + strconv.Itoa(t.Year()) // idioma: no
}

func activityText(ctx context.Context, a community.Activity) string {
	var parts []string
	if a.Lands > 0 {
		parts = append(parts, textos.ComunidadGenteCambios.T(ctx, a.Lands))
	}
	if a.Issues > 0 {
		parts = append(parts, textos.ComunidadGenteIssuesResueltos.T(ctx, a.Issues))
	}
	if a.Proposals > 0 {
		parts = append(parts, textos.ComunidadGentePropuestasUnidas.T(ctx, a.Proposals))
	}
	if a.Reviews > 0 {
		parts = append(parts, textos.ComunidadGenteRevisiones.T(ctx, a.Reviews))
	}
	if a.Reverted > 0 {
		parts = append(parts, textos.ComunidadGenteRevertidos.T(ctx, a.Reverted))
	}
	if len(parts) == 0 {
		return textos.ComunidadGenteSinActividad.T(ctx)
	}
	return strings.Join(parts, ", ")
}

// calendar es calendarEn en español.
func calendar(days map[string]community.Activity, now time.Time) *vbase.CalendarVM {
	return calendarEn(idioma.ConPeticion(context.Background(), idioma.ES), days, now)
}

// calendarEn arma el año que termina hoy, en columnas de semanas de lunes a domingo.
func calendarEn(ctx context.Context, days map[string]community.Activity, now time.Time) *vbase.CalendarVM {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := today.AddDate(0, 0, -int((today.Weekday()+6)%7)-7*(calWeeks-1))
	peak := 0
	for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
		peak = max(peak, days[d.Format(time.DateOnly)].Total())
	}
	w, h := calLeft+calWeeks*calStep, calTop+7*calStep
	vm := &vbase.CalendarVM{Width: strconv.Itoa(w), Height: strconv.Itoa(h), ViewBox: "0 0 " + strconv.Itoa(w) + " " + strconv.Itoa(h)}
	for i, name := range []string{textos.ComunidadGenteCalLunes.T(ctx), textos.ComunidadGenteCalMiercoles.T(ctx), textos.ComunidadGenteCalViernes.T(ctx)} {
		vm.Weekdays = append(vm.Weekdays, vbase.CalTextVM{X: "0", Y: strconv.Itoa(calTop + i*2*calStep + calCell - 1), Text: name})
	}
	lastLabel := -3
	for week, i := 0, 0; ; i++ {
		d := start.AddDate(0, 0, i)
		if d.After(today) {
			break
		}
		week = i / 7
		x := calLeft + week*calStep
		// El mes se rotula en la primera semana que empieza en él; dos rótulos no pueden pisarse.
		if i%7 == 0 && d.Day() <= 7 && week-lastLabel >= 3 && week < calWeeks-1 {
			month := vadmin.MesesCortos[d.Month()-1]
			if idioma.Actual(ctx) != idioma.ES {
				month = d.Format("Jan")
			}
			vm.Months = append(vm.Months, vbase.CalTextVM{X: strconv.Itoa(x), Y: "10", Text: month})
			lastLabel = week
		}
		a := days[d.Format(time.DateOnly)]
		n := a.Total()
		level := 0
		if n > 0 {
			level = min(4, (n*4+peak-1)/peak)
		}
		title := activityText(ctx, a) + " · " + fechaLargaEn(ctx, d)
		vm.Days = append(vm.Days, vbase.CalDayVM{X: strconv.Itoa(x), Y: strconv.Itoa(calTop + (i%7)*calStep), Level: strconv.Itoa(level), Title: title})
		if n > 0 || a.Reverted > 0 {
			vm.Active = append([]string{title}, vm.Active...)
			vm.Total += n
			vm.Lands += a.Lands
			vm.Issues += a.Issues
			vm.Proposals += a.Proposals
			vm.Reviews += a.Reviews
			vm.Reverted += a.Reverted
		}
	}
	return vm
}

func (s *Server) profileCalendar(ctx context.Context, fam []store.User, handles []string, projects []uuid.UUID) *vbase.CalendarVM {
	ids := make([]uuid.UUID, len(fam))
	for i, u := range fam {
		ids[i] = u.ID
	}
	now := time.Now().UTC()
	days, err := s.com.Contributions(ctx, handles, ids, projects, now.AddDate(-1, 0, -7))
	if err != nil {
		slog.ErrorContext(ctx, "no se pudo leer la actividad del año", "error", err)
		return nil
	}
	return calendarEn(ctx, days, now)
}

// profileProjects son los proyectos de una cuenta que quien mira puede ver: los de su espacio personal y aquellos donde tiene
// cambios, lo último tocado primero.
func (s *Server) profileProjects(ctx context.Context, who store.User, handles []string, visible []store.Project, ids []uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	seen := map[uuid.UUID]bool{}
	var use []community.ProjectUse
	var org store.Organization
	var own bool
	_ = db.Juntas(ctx,
		func(ctx context.Context) error {
			var err error
			if use, err = s.com.Projects(ctx, handles, ids, len(ids)); err != nil { // todos: la pestaña los cuenta
				slog.ErrorContext(ctx, "no se pudieron leer los proyectos del perfil", "error", err)
			}
			return nil
		},
		func(ctx context.Context) error { org, own = s.ownOrg(ctx, who); return nil })
	for _, u := range use {
		out, seen[u.ProjectID] = append(out, u.ProjectID), true
	}
	if own {
		for _, p := range visible {
			if p.OrgID == org.ID && !seen[p.ID] {
				out = append(out, p.ID)
			}
		}
	}
	return out
}

// profileTodo propone lo siguiente a quien mira su propio perfil: solo lo que todavía no hizo.
func profileTodo(ctx context.Context, vm *vbase.PublicProfileVM) []vbase.TodoVM {
	var out []vbase.TodoVM
	add := func(done bool, icon, title, detail, label, href string) {
		if !done {
			out = append(out, vbase.TodoVM{Icon: icon, Title: title, Detail: detail, Label: label, Href: href})
		}
	}
	add(vm.PhotoHash != "" || !vm.CanUploadPhoto, "smile-plus", textos.ComunidadGenteTodoFoto.T(ctx), textos.ComunidadGenteTodoFotoDetalle.T(ctx), textos.ComunidadGenteTodoFotoBoton.T(ctx), "/ajustes/perfil#foto")
	add(vm.Who.Bio != "", "pencil", textos.ComunidadGenteTodoBio.T(ctx), textos.ComunidadGenteTodoBioDetalle.T(ctx), textos.ComunidadGenteTodoBioBoton.T(ctx), "/ajustes/perfil#datos")
	add(len(vm.ProjectCards) > 0, "plus", textos.ComunidadGenteTodoProyecto.T(ctx), textos.ComunidadGenteTodoProyectoDetalle.T(ctx), textos.ComunidadGenteCrearProyecto.T(ctx), "/nuevo")
	add(vm.Intro.HTML != "", "book-open", textos.ComunidadGenteTodoReadme.T(ctx), textos.ComunidadGenteTodoReadmeDetalle.T(ctx), textos.ComunidadGenteTodoReadmeBoton.T(ctx), "/ajustes/perfil#readme")
	return out
}

// agentHref es la página donde se edita un agente: la de su organización si responde por él una.
func (s *Server) agentHref(ctx context.Context, a store.User) string {
	if a.ResponsibleOrgID != nil {
		if o, err := s.q.GetOrg(ctx, *a.ResponsibleOrgID); err == nil {
			return "/orgs/" + o.Slug + "/agentes/" + a.Handle
		}
	}
	return "/ajustes/agentes/" + a.Handle
}
