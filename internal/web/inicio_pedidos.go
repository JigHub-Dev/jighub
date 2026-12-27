package web

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/deployments"
	"jighub/internal/esperapormi"
	"jighub/internal/horario"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/parte"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// Inicio: la primera página de quien tiene sesión. No hay reglas nuevas: lo que espera es internal/esperapormi, lo que salió
// mal es el parte del enjambre desde lo último que se marcó visto y los pedidos son los automáticos de internal/issues.

const (
	inicioCosas       = 5
	inicioCosasTodas  = 200 // con ?todas=1
	inicioLineas      = 20  // pedidos a la vista; el resto, plegados
	inicioMaxPedidos  = 100 // lo más que se pinta
	inicioMal         = 6
	inicioReversiones = 3 // por proyecto
	inicioProyectos   = 10
	inicioMaxAbiertas = 5
	inicioBotones     = 3
)

// inicioRefs son los proyectos que u puede leer, con su organización.
func (s *Server) inicioRefs(ctx context.Context, u *store.User) ([]store.Project, map[uuid.UUID]vbase.ProjectRef) {
	visible, _ := s.visibleProjects(ctx, u)
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		slog.WarnContext(ctx, "inicio: organizaciones", "error", err)
		return nil, nil
	}
	refs := map[uuid.UUID]vbase.ProjectRef{}
	shown := make([]store.Project, 0, len(visible))
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = vbase.ProjectRef{Org: org, Project: p}
			shown = append(shown, p)
		}
	}
	return shown, refs
}

func (s *Server) inicioPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	var shown, mine []store.Project
	var refs map[uuid.UUID]vbase.ProjectRef
	var seen time.Time
	var seenErr error
	roles := s.authz
	// Hasta dónde llegó lo visto no depende de los proyectos: va en las mismas idas. Sus errores los apunta cada uno.
	_ = db.Juntas(ctx,
		func(ctx context.Context) error {
			shown, refs = s.inicioRefs(ctx, &u)
			// Los papeles de todos, una vez: sirven para saber de cuáles es y para lo que espera.
			if len(shown) > 0 {
				if batch, err := s.authz.Tanda(ctx, u.ID, shown); err != nil {
					slog.WarnContext(ctx, "inicio: papeles", "error", err)
				} else {
					roles = batch
				}
			}
			mine = s.inicioMios(ctx, u, shown, roles)
			return nil
		},
		func(ctx context.Context) error {
			seen, seenErr = parte.Seen(ctx, s.q, u.ID, nil)
			return nil
		})
	above := s.inicioArriba(r, u, roles, shown, mine, refs, seen, seenErr)
	if r.URL.Query().Get("trozo") == "arriba" {
		s.fragment(w, r, http.StatusOK, vrevision.InicioArribaView(above))
		return
	}
	vm := vrevision.InicioVM{Page: s.pageFor(w, r, u, textos.InicioTitulo.T(ctx), "inicio", vbase.Crumb{Label: textos.InicioTitulo.T(ctx)}),
		Arriba: above, DosPasos: s.strongAuthPending(ctx, u), Welcome: s.welcomeNotice(r, u)}
	var err error
	if vm.Uniones, err = s.inboxWaiting(ctx, u, ""); err != nil {
		slog.WarnContext(ctx, "inicio: uniones pedidas", "error", err)
	}

	vm.Abiertas = s.inicioAbiertas(ctx, u, shown, refs)

	var lines []vrevision.InicioPedido
	tested := false
	for _, p := range mine[:min(len(mine), inicioProyectos)] {
		ref := refs[p.ID]
		got, err := s.issues.AutoRequests(ctx, convProject(ref), u.ID)
		if err != nil {
			slog.WarnContext(ctx, "inicio: pedidos", "proyecto", p.Slug, "error", err)
			continue
		}
		if len(got.Requests) == 0 {
			continue
		}
		if st, err := s.loadStatus(ctx, p); err != nil || st.Green > 0 {
			tested = true // sin saberlo, no se dice que esté sin probar
		}
		for _, q := range got.Requests {
			lines = append(lines, inicioLinea(ctx, ref, q))
		}
	}
	slices.SortStableFunc(lines, func(a, b vrevision.InicioPedido) int { return b.Hasta.Compare(a.Hasta) })
	lines = lines[:min(len(lines), inicioMaxPedidos)]
	cut := min(len(lines), inicioLineas)
	vm.Pedidos, vm.Antiguos = lines[:cut], lines[cut:]
	vm.SinProbar = !tested && len(lines) > 0
	s.render(w, r, http.StatusOK, vrevision.InicioView(vm))
}

// inicioAbiertas son las propuestas sin cerrar de u y de sus agentes, las últimas que se movieron.
func (s *Server) inicioAbiertas(ctx context.Context, u store.User, shown []store.Project, refs map[uuid.UUID]vbase.ProjectRef) []vrevision.InicioAbierta {
	ids := make([]uuid.UUID, len(shown))
	for i, p := range shown {
		ids[i] = p.ID
	}
	rows, err := s.q.TodayProposals(ctx, store.TodayProposalsParams{UserID: u.ID, Projects: ids, MaxRows: inicioMaxAbiertas})
	if err != nil {
		slog.WarnContext(ctx, "inicio: propuestas abiertas", "error", err)
		return nil
	}
	var out []vrevision.InicioAbierta
	for _, x := range rows {
		if ref, ok := refs[x.ProjectID]; ok {
			out = append(out, vrevision.InicioAbierta{Titulo: x.Title, Href: ref.Base() + "/propuestas/" + strconv.Itoa(int(x.Number)),
				Donde: ref.Org.Slug + "/" + ref.Project.Slug, Autor: x.AuthorName, Desde: x.UpdatedAt.Time})
		}
	}
	return out
}

// inicioMios son los proyectos de los que u es miembro, hasta los que mira el parte.
func (s *Server) inicioMios(ctx context.Context, u store.User, shown []store.Project, roles *authz.Authorizer) []store.Project {
	var mine []store.Project
	for _, p := range s.mayBeMember(ctx, u, shown) {
		if len(mine) < parte.MaxProjects && p.JigdUnlinkedName == nil && !p.ArchivedAt.Valid && roles.Member(ctx, actorOf(&u), authz.ProjectRes(p)) {
			mine = append(mine, p)
		}
	}
	return mine
}

// inicioSeen mueve la marca de lo visto: lo que salió mal antes deja de salir.
func (s *Server) inicioSeen(w http.ResponseWriter, r *http.Request, u store.User) {
	s.swarmReportMark(w, r, u, nil, "/")
}

func inicioLinea(ctx context.Context, ref vbase.ProjectRef, q issues.AutoRequest) vrevision.InicioPedido {
	p := vrevision.InicioPedido{Titulo: cmp.Or(q.Title, textos.PedidoSinTitulo.T(ctx)), Href: ref.Base() + "/pedido-auto/" + strconv.FormatUint(q.ID, 10),
		Proyecto: ref.Org.Slug + "/" + ref.Project.Slug, Cambios: len(q.Changes), SinVer: q.Unseen(), Hasta: q.Last}
	for _, c := range q.Changes {
		if c.RevertedBy != 0 {
			p.Revertidos++
		}
		if len(p.Agentes) < 4 && !slices.Contains(p.Agentes, c.Agent) {
			p.Agentes = append(p.Agentes, c.Agent)
		}
	}
	return p
}

// inicioArriba es la frase, lo que salió mal y lo que espera.
func (s *Server) inicioArriba(r *http.Request, u store.User, roles *authz.Authorizer, shown, mine []store.Project, refs map[uuid.UUID]vbase.ProjectRef, seen time.Time, err error) vrevision.InicioArriba {
	ctx := r.Context()
	var out vrevision.InicioArriba

	svc := s.waitingDesk()
	svc.Authz = roles
	limit := inicioCosas
	if out.Todas = r.URL.Query().Get("todas") != ""; out.Todas {
		limit = inicioCosasTodas
	}
	list, waitErr := svc.Waiting(ctx, actorOf(&u), shown, esperapormi.Request{Limit: limit, WithSnoozed: inicioCosas})
	if waitErr != nil {
		slog.WarnContext(ctx, "inicio: lo que espera", "error", waitErr)
		out.Incompleto = true
	}
	out.Esperan, out.Paradas = list.Total, list.Stopped
	out.Incompleto = out.Incompleto || list.Incomplete
	for _, t := range list.Items {
		out.Roto = out.Roto || t.Kind == porrevisar.KindIncident
		out.Cosas = append(out.Cosas, inicioCosa(ctx, t))
	}
	out.NDejadas = list.Snoozed
	for _, t := range list.SnoozedItems {
		out.Dejadas = append(out.Dejadas, inicioCosa(ctx, t))
	}

	var rep parte.Report
	if err == nil {
		var per parte.Period
		if per, err = parte.Parse("", "", seen, time.Now()); err == nil {
			out.Visto = per.Until
			orgs := map[uuid.UUID]string{}
			for _, p := range mine {
				orgs[p.ID] = refs[p.ID].Org.Slug
			}
			rep, err = s.swarmReportSources().Wrongs(ctx, swarmReportActor(r, u), mine, orgs, per)
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "inicio: lo que salió mal", "error", err)
		out.Incompleto = true
		return out
	}
	all, broken, undone := inicioMalDe(ctx, rep)
	out.Roto = out.Roto || broken
	out.Deshechos = undone
	cut := min(len(all), inicioMal)
	out.Mal, out.MasMal = all[:cut], all[cut:]
	return out
}

// inicioMalDe saca del parte lo que salió mal, lo que sigue roto delante; broken dice si algún tronco sigue en rojo y undone,
// cuántos cambios se deshicieron cuando no salió mal nada más (con cualquier otra cosa, 0).
func inicioMalDe(ctx context.Context, rep parte.Report) (out []vrevision.InicioMal, broken bool, undone int) {
	var red []vrevision.InicioMal
	other := false
	for _, p := range rep.Projects {
		add := func(what, path string) {
			out = append(out, vrevision.InicioMal{Donde: p.Name, Que: what, Href: p.Path + path})
		}
		for _, x := range p.Red {
			path := "/incidentes/" + strconv.FormatInt(x.ID, 10)
			if x.Open {
				broken = true
				red = append(red, vrevision.InicioMal{Donde: p.Name, Que: textos.InicioRojoAhora.T(ctx, x.Summary), Href: p.Path + path})
			} else {
				other = other || x.RevertedByTx == 0
				add(textos.InicioRojoEstuvo.T(ctx, x.Summary), path)
			}
		}
		for _, d := range p.Deploys {
			if d.State == deployments.StateFailed {
				other = true
				add(textos.InicioDespliegueMal.T(ctx, d.Sentence(ctx)), "/entornos/"+d.Environment)
			}
		}
		for _, x := range p.Reverted[:min(len(p.Reverted), inicioReversiones)] {
			add(textos.InicioRevertido.T(ctx, "@"+strconv.FormatUint(x.OfTx, 10), x.Motive), "/cambio/"+strconv.FormatUint(x.Tx, 10))
		}
		if more := p.Reverts - min(len(p.Reverted), inicioReversiones); more > 0 {
			add(textos.InicioMasReversiones.T(ctx, more), "/tronco")
		}
		undone += p.Reverts
		other = other || len(p.Failed)+len(p.Clashes) > 0
		for _, x := range p.Failed {
			add(textos.InicioIntentoMal.T(ctx, x.Title), "/issues/"+strconv.Itoa(x.Number))
		}
		switch n := len(p.Clashes); {
		case n == 1:
			add(textos.InicioNoEntraronUno.T(ctx), "/cola")
		case n > 1:
			add(textos.InicioNoEntraron.T(ctx, n), "/cola")
		}
	}
	if other {
		undone = 0
	}
	return append(red, out...), broken, undone
}

// inicioEtiqueta es el botón de una respuesta, en el idioma de quien mira.
func inicioEtiqueta(ctx context.Context, a esperapormi.Answer) string {
	label := map[string]idioma.Texto{"visto": textos.InicioEstaBien, "responder": textos.InicioContestar, "aprobar": textos.InicioAprobar,
		"rechazar": textos.InicioRechazar, "ok": textos.InicioEstaBien, "pedir_cambios": textos.InicioPedirCambios,
		"reparo": textos.InicioReparo, "no_me_toca": textos.InicioNoMeToca, "aceptar": textos.InicioAceptar, "contestar": textos.InicioSinDecidir,
		"reanudar": textos.InicioReanudar, "habilitar": textos.InicioHabilitar, "devolver": textos.InicioDevolver, "cambiar_tope": textos.InicioCambiarTope,
		"quitar_tope": textos.InicioQuitarTope, "sacar": textos.InicioSacar, "recado": textos.InicioRecado, "tomar": textos.InicioTomar, "abrir": textos.InicioAbrir}
	if t, ok := label[a.ID]; ok {
		return t.T(ctx)
	}
	// Una opción de una pregunta: el texto es del agente.
	if _, option, ok := strings.Cut(a.Label, ": "); ok {
		return option
	}
	return a.Label
}

var inicioSello = regexp.MustCompile(`(\b(?:el|on) )?(\d{4}-\d\d-\d\d \d\d:\d\d) UTC`)

// inicioFechas dice en palabras las horas que lo que espera trae escritas: «hoy», «el martes», «el 3 ene 2027».
func inicioFechas(ctx context.Context, text string, now time.Time) string {
	return inicioSello.ReplaceAllStringFunc(text, func(found string) string {
		part := inicioSello.FindStringSubmatch(found)
		at, err := time.Parse("2006-01-02 15:04", part[2])
		if err != nil {
			return found
		}
		days := int(at.Truncate(24*time.Hour).Sub(now.UTC().Truncate(24*time.Hour)) / (24 * time.Hour))
		switch {
		case days == 0:
			return textos.InicioHoy.T(ctx)
		case days == 1:
			return textos.InicioManana.T(ctx)
		case days > 1 && days < 7:
			return part[1] + horario.DayName(ctx, at.Weekday())
		}
		return part[1] + idioma.Dia(ctx, at)
	})
}

// inicioCosa pasa una cosa que espera a la pantalla: se contesta en su fila lo que pide como mucho un texto.
func inicioCosa(ctx context.Context, t esperapormi.Thing) vrevision.InicioCosa {
	c := vrevision.InicioCosa{Ref: t.Ref, Que: t.Ask, Href: t.Path, Donde: strings.Trim(t.Org+"/"+t.Project, "/"), Desde: t.Since, SiNo: inicioFechas(ctx, t.Otherwise, time.Now())}
	buttons, written := 0, false
	options := slices.ContainsFunc(t.Answers, func(a esperapormi.Answer) bool { return strings.HasPrefix(a.ID, "opcion ") })
	for _, a := range t.Answers {
		f := a.Form
		if f == nil || len(f.Needs) > 1 {
			continue
		}
		x := vrevision.InicioRespuesta{Label: inicioEtiqueta(ctx, a), Action: f.Action}
		if len(f.Needs) == 1 {
			// Un solo campo por fila: el de contestar o el recado a un agente atascado, no el de rechazar.
			if written || a.ID != "responder" && a.ID != "recado" {
				continue
			}
			written, x.Escribir, x.Caja = true, f.Needs[0], textos.InicioTuRespuesta.T(ctx)
			x.Plegada, x.Abrir = options, textos.InicioOtraRespuesta.T(ctx)
			if a.ID == "recado" {
				x.Plegada, x.Abrir, x.Label, x.Caja = true, x.Label, textos.InicioEnviar.T(ctx), textos.InicioTuRecado.T(ctx)
			}
		} else {
			if buttons == inicioBotones && !options {
				continue
			}
			buttons++
		}
		for k, v := range f.Fields {
			x.Campos = append(x.Campos, [2]string{k, v})
		}
		slices.SortFunc(x.Campos, func(a, b [2]string) int { return cmp.Compare(a[0], b[0]) })
		c.Respuestas = append(c.Respuestas, x)
	}
	if len(c.Respuestas) == 0 {
		c.Respuestas = []vrevision.InicioRespuesta{{Label: textos.InicioVerYContestar.T(ctx), Href: t.Path}}
	}
	return c
}
