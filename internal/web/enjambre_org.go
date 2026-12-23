package web

// /orgs/{org}/enjambre: cómo va cada proyecto de la organización, en una pantalla (internal/panorama). Solo salen los proyectos
// de los que quien mira es miembro. Lo arma lo mismo que GET /api/v1/orgs/{org}/swarm.

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/panorama"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/enjambre", s.needUser(s.orgSwarmPage))
	})
}

// OrgSwarmVM es la pantalla.
type OrgSwarmVM struct {
	Page
	Org store.Organization
	R   panorama.Report
}

func (s *Server) orgSwarmPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgShown(ctx, org, &u) {
		s.notFound(w, r)
		return
	}
	rep, err := panorama.Load(ctx, s.pool, s.authz, swarmReportActor(r, u), org, time.Now())
	if err != nil {
		slog.ErrorContext(ctx, "enjambre de la organización", "organizacion", org.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos armar el enjambre", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	vm := OrgSwarmVM{Org: org, R: rep,
		Page: s.pageFor(w, r, u, "Enjambre de "+org.Name, "", Crumb{Label: org.Name, Href: "/" + org.Slug}, Crumb{Label: "Enjambre"})}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, orgSwarmView(vm))
}

// recordNow anota lo que el vigilante acaba de leer de un proyecto, para la pantalla de su organización.
func (s *Server) recordNow(ctx context.Context, p store.Project, f jigd.Folders, in *jigd.Incident, approvals, held int) {
	if s.pool == nil {
		return
	}
	now := time.Now()
	scripts := s.scriptsHeld(ctx, p, f.Tip, now)
	if err := panorama.Save(ctx, s.pool, p.ID, f, in, approvals, held, scripts, now); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "vivo: no se pudo anotar cómo está el proyecto", "proyecto", p.Slug, "error", err)
	}
}

const (
	// scriptsEvery es cada cuánto se vuelven a mirar las tareas que esperan, con la punta quieta.
	scriptsEvery = time.Minute
	// scriptsSince es hasta cuándo atrás cuenta el aviso de que una tarea esperaba.
	scriptsSince = 90 * 24 * time.Hour
)

type scriptsRead struct {
	tip uint64
	at  time.Time
	n   int
}

// scriptsHeld son las tareas de un proyecto que no corren hasta que alguien las apruebe. Como en «Lo que espera de mí», solo se
// pregunta a jig si el proyecto avisó de alguna; si jig no contesta, vale lo último leído.
func (s *Server) scriptsHeld(ctx context.Context, p store.Project, tip uint64, now time.Time) int {
	runs := s.TaskRuns()
	if runs == nil || p.JigdUnlinkedName != nil || p.ArchivedAt.Valid {
		return 0
	}
	var last scriptsRead
	if v, ok := s.vivo.scripts.Load(p.ID); ok {
		last = v.(scriptsRead)
		if last.tip == tip && now.Sub(last.at) < scriptsEvery {
			return last.n
		}
	}
	noisy, err := s.q.ListProjectsWithEventsOfKind(ctx, store.ListProjectsWithEventsOfKindParams{ProjectIds: []uuid.UUID{p.ID},
		Kind: string(notify.KindTaskHold), Since: pgtype.Timestamptz{Time: now.Add(-scriptsSince), Valid: true}, MaxRows: 1})
	n := 0
	if err == nil && len(noisy) > 0 {
		n, err = runs.WaitingApproval(authz.AsSystem(ctx), p)
	}
	if err != nil {
		if ctx.Err() == nil {
			slog.WarnContext(ctx, "vivo: no se pudieron mirar las tareas que esperan", "proyecto", p.Slug, "error", err)
		}
		n = last.n
	}
	s.vivo.scripts.Store(p.ID, scriptsRead{tip: tip, at: now, n: n})
	return n
}

// orgSwarmCount dice «1 cosa» o «N cosas»; nada si es cero.
func orgSwarmCount(n int, one, many string) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func orgSwarmJoin(parts ...string) string {
	var out []string
	for _, x := range parts {
		if x != "" {
			out = append(out, x)
		}
	}
	return strings.Join(out, " · ")
}

func orgSwarmSummary(r panorama.Report) string {
	out := "No hay proyectos tuyos en esta organización."
	if n := len(r.Projects); n > 0 {
		need := r.Attention()
		switch {
		case need == 0:
			out = "Nada pide atención en " + orgSwarmCount(n, "proyecto", "proyectos") + "."
		case need == 1:
			out = "1 de " + strconv.Itoa(n) + " proyectos pide atención; va arriba."
		default:
			out = strconv.Itoa(need) + " de " + strconv.Itoa(n) + " proyectos piden atención; van arriba."
		}
	}
	if r.Others > 0 {
		out += " De " + orgSwarmCount(r.Others, "proyecto que ves y no es tuyo", "proyectos que ves y no son tuyos") + " no sale nada: el enjambre es de sus miembros."
	}
	return out
}

// orgSwarmTrunk es la marca del tronco: color y texto.
func orgSwarmTrunkKind(p panorama.Project) string {
	switch p.Trunk {
	case panorama.Red:
		return "peligro"
	case panorama.Green:
		return "ok"
	}
	return "neutro"
}

func orgSwarmTrunkText(p panorama.Project) string {
	switch p.Trunk {
	case panorama.Red:
		return "Tronco en rojo"
	case panorama.Green:
		return "Verde"
	case panorama.Unverified:
		return "Sin verificar"
	}
	return "Sin datos recientes"
}

// orgSwarmOwner dice quién tiene el incidente abierto.
func orgSwarmOwner(p panorama.Project) string {
	switch {
	case p.Owner == "":
		return "Incidente sin nadie que lo lleve"
	case p.OwnerQuiet:
		return "Incidente de " + p.Owner + ", sin señales: se puede relevar"
	}
	return "Incidente en manos de " + p.Owner
}

// orgSwarmWaiting es lo que espera a una persona; vacío si nada.
func orgSwarmWaiting(p panorama.Project) string {
	questions := orgSwarmCount(p.Questions, "pregunta", "preguntas")
	if p.Blocked > 0 {
		questions += " (" + orgSwarmCount(p.Blocked, "con el agente parado", "con agentes parados") + ")"
	}
	out := orgSwarmJoin(questions,
		orgSwarmCount(p.Approvals, "aprobación", "aprobaciones"),
		orgSwarmCount(p.Held, "cambio en rojo sin revertir", "cambios en rojo sin revertir"),
		orgSwarmCount(p.Deployments, "despliegue por aprobar", "despliegues por aprobar"),
		orgSwarmCount(p.Budgets, "presupuesto agotado", "presupuestos agotados"),
		orgSwarmCount(p.Scripts, "tarea por aprobar", "tareas por aprobar"),
		orgSwarmCount(p.Posts, "aportación retenida", "aportaciones retenidas"),
		orgSwarmCount(p.Exhausted, "tarea de la cola sin intentos", "tareas de la cola sin intentos"),
		orgSwarmCount(p.Changed, "tarea de la cola por volver a poner", "tareas de la cola por volver a poner"))
	if out == "" {
		return ""
	}
	return "Espera a una persona: " + out
}

// orgSwarmWorking es lo que está en marcha: agentes, atascos, cola y gasto declarado.
func orgSwarmWorking(p panorama.Project) string {
	var said, halted, queue, paused, spend string
	if p.SaysStuck > 0 {
		said = "dicen estar atascados: " + strings.Join(p.StuckAgents, ", ")
		if p.SaysStuck > len(p.StuckAgents) {
			said += " y " + strconv.Itoa(p.SaysStuck-len(p.StuckAgents)) + " más"
		}
	}
	if p.Halted {
		halted = "enjambre parado"
	}
	if p.Taken+p.Free > 0 {
		queue = "cola: " + strconv.Itoa(p.Taken) + " tomadas, " + strconv.Itoa(p.Free) + " esperando"
	}
	if p.Paused {
		paused = "reparto pausado"
	}
	if p.TokensWeek > 0 {
		spend = "gasto declarado: " + presupuesto.Count(p.TokensToday) + " tokens hoy, " + presupuesto.Count(p.TokensWeek) + " en 7 días"
	}
	out := orgSwarmJoin(halted,
		orgSwarmCount(p.Agents, "agente trabajando", "agentes trabajando"),
		orgSwarmCount(p.Idle, "parado o sin latido", "parados o sin latido"),
		said, queue, paused, spend)
	if out == "" {
		return "Sin actividad"
	}
	return out
}
