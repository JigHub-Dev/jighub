package web

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

// Lo que la página de perfil calcula además de las cifras: el calendario del año, los proyectos y lo que le falta a una cuenta
// recién creada.

var mesesLargos = [...]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}

// Medidas del calendario, en unidades del SVG (una unidad es un píxel a tamaño natural).
const (
	calStep  = 13
	calCell  = 10
	calLeft  = 28
	calTop   = 18
	calWeeks = 53
)

// CalDayVM es un cuadro del calendario.
type CalDayVM struct {
	X, Y  string
	Level string // 0 a 4
	Title string
}

// CalTextVM es un rótulo (mes o día de la semana).
type CalTextVM struct {
	X, Y, Text string
}

// CalendarVM es el año de actividad, por día.
type CalendarVM struct {
	Days                     []CalDayVM
	Months, Weekdays         []CalTextVM
	Active                   []string // los días con algo, en texto: lo que no se saca de un dibujo
	Total                    int
	Lands, Issues, Proposals int
	Reviews, Reverted        int
	Width, Height, ViewBox   string
}

func fechaLarga(t time.Time) string {
	return strconv.Itoa(t.Day()) + " de " + mesesLargos[t.Month()-1] + " de " + strconv.Itoa(t.Year())
}

func desde(t time.Time) string { return mesesLargos[t.Month()-1] + " de " + strconv.Itoa(t.Year()) }

func activityText(a community.Activity) string {
	var parts []string
	if a.Lands > 0 {
		parts = append(parts, countLabel(a.Lands, "cambio", "cambios"))
	}
	if a.Issues > 0 {
		parts = append(parts, countLabel(a.Issues, "issue resuelto", "issues resueltos"))
	}
	if a.Proposals > 0 {
		parts = append(parts, countLabel(a.Proposals, "propuesta unida", "propuestas unidas"))
	}
	if a.Reviews > 0 {
		parts = append(parts, countLabel(a.Reviews, "revisión", "revisiones"))
	}
	if a.Reverted > 0 {
		parts = append(parts, countLabel(a.Reverted, "revertido", "revertidos"))
	}
	if len(parts) == 0 {
		return "Sin actividad"
	}
	return strings.Join(parts, ", ")
}

// calendar arma el año que termina hoy, en columnas de semanas de lunes a domingo.
func calendar(days map[string]community.Activity, now time.Time) *CalendarVM {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := today.AddDate(0, 0, -int((today.Weekday()+6)%7)-7*(calWeeks-1))
	peak := 0
	for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
		peak = max(peak, days[d.Format(time.DateOnly)].Total())
	}
	w, h := calLeft+calWeeks*calStep, calTop+7*calStep
	vm := &CalendarVM{Width: strconv.Itoa(w), Height: strconv.Itoa(h), ViewBox: "0 0 " + strconv.Itoa(w) + " " + strconv.Itoa(h)}
	for i, name := range []string{"lun", "mié", "vie"} {
		vm.Weekdays = append(vm.Weekdays, CalTextVM{X: "0", Y: strconv.Itoa(calTop + i*2*calStep + calCell - 1), Text: name})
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
			vm.Months = append(vm.Months, CalTextVM{X: strconv.Itoa(x), Y: "10", Text: mesesCortos[d.Month()-1]})
			lastLabel = week
		}
		a := days[d.Format(time.DateOnly)]
		n := a.Total()
		level := 0
		if n > 0 {
			level = min(4, (n*4+peak-1)/peak)
		}
		title := activityText(a) + " · " + fechaLarga(d)
		vm.Days = append(vm.Days, CalDayVM{X: strconv.Itoa(x), Y: strconv.Itoa(calTop + (i%7)*calStep), Level: strconv.Itoa(level), Title: title})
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

func (s *Server) profileCalendar(ctx context.Context, fam []store.User, handles []string, projects []uuid.UUID) *CalendarVM {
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
	return calendar(days, now)
}

// profileProjects son los proyectos de una cuenta que quien mira puede ver: los de su espacio personal y aquellos donde tiene
// cambios, lo último tocado primero.
func (s *Server) profileProjects(ctx context.Context, who store.User, handles []string, visible []store.Project, ids []uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	seen := map[uuid.UUID]bool{}
	use, err := s.com.Projects(ctx, handles, ids, 100)
	if err != nil {
		slog.ErrorContext(ctx, "no se pudieron leer los proyectos del perfil", "error", err)
	}
	for _, u := range use {
		out, seen[u.ProjectID] = append(out, u.ProjectID), true
	}
	if org, ok := s.ownOrg(ctx, who); ok {
		for _, p := range visible {
			if p.OrgID == org.ID && !seen[p.ID] {
				out = append(out, p.ID)
			}
		}
	}
	return out
}

// TodoVM es algo que le falta al perfil propio.
type TodoVM struct {
	Icon, Title, Detail, Label, Href string
}

// profileTodo propone lo siguiente a quien mira su propio perfil: solo lo que todavía no hizo.
func profileTodo(vm *PublicProfileVM) []TodoVM {
	var out []TodoVM
	add := func(done bool, icon, title, detail, label, href string) {
		if !done {
			out = append(out, TodoVM{icon, title, detail, label, href})
		}
	}
	add(vm.PhotoHash != "" || !vm.CanUploadPhoto, "smile-plus", "Pon tu foto", "Así se te reconoce en cambios, conversaciones y listas.", "Subir foto", "/ajustes/perfil#foto")
	add(vm.Who.Bio != "", "pencil", "Di quién eres", "Una o dos líneas sobre ti bastan.", "Escribir biografía", "/ajustes/perfil#datos")
	add(len(vm.ProjectCards) > 0, "plus", "Crea tu primer proyecto", "También puedes traer uno que ya tienes en git.", "Crear un proyecto", "/nuevo")
	add(vm.Intro.HTML != "", "book-open", "Escribe tu README", "Sale arriba de tu perfil: en qué trabajas y cómo encontrarte.", "Escribir README", "/ajustes/perfil#readme")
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

// palabra es la forma que acompaña a una cifra escrita aparte.
func palabra(n int, una, varias string) string {
	if n == 1 {
		return una
	}
	return varias
}

// cifra es el contador de una pestaña; sin nada no se escribe un cero.
func cifra(n int) string {
	if n == 0 {
		return ""
	}
	return itoaC(n)
}
