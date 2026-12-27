package web

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/conv"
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
	"jighub/internal/web/vistas/vcomunidad"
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
func (s *Server) inicioRefs(ctx context.Context, u *store.User) ([]store.Project, map[uuid.UUID]vbase.ProjectRef, error) {
	visible, _, err := s.readableProjects(ctx, u)
	if err != nil {
		slog.WarnContext(ctx, "inicio: proyectos", "error", err)
		return nil, nil, err
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		slog.WarnContext(ctx, "inicio: organizaciones", "error", err)
		return nil, nil, err
	}
	refs := map[uuid.UUID]vbase.ProjectRef{}
	shown := make([]store.Project, 0, len(visible))
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = vbase.ProjectRef{Org: org, Project: p}
			shown = append(shown, p)
		}
	}
	return shown, refs, nil
}

func (s *Server) inicioPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	full := r.URL.Query().Get("trozo") != "arriba" // el trozo solo lleva lo de arriba
	var shown, maybe, mine []store.Project
	var refs map[uuid.UUID]vbase.ProjectRef
	var above vrevision.InicioArriba
	var uniones []vrevision.InboxWaiting
	var abiertas []vrevision.InicioAbierta
	var got []issues.AutoRequests // los pedidos de los primeros de mine
	var gotErr error
	var refsErr, unionesErr, abiertasErr error // lo que no se pudo leer no sale como «no hay»
	var cortados bool
	// Lo de arriba y lo que sale de los proyectos, por pasos: cada uno junta lo que ya se puede pedir.
	proyectos := func(ctx context.Context) error {
		var seen time.Time
		var seenErr error
		roles := s.authz
		// En una ida: los proyectos que puede leer, lo que las políticas de la organización de la instalación preguntan de quien
		// mira y hasta dónde llegó lo visto. Sus errores los apunta cada uno.
		_ = db.Juntas(ctx,
			// Va la primera: así VisibleProjects ya lo encuentra recordado. Las reglas son las de siempre.
			func(ctx context.Context) error {
				if s.cfg.Mode != config.ModeCloud {
					s.authz.Adelantar(ctx, actorOf(&u), s.org.ID)
				}
				return nil
			},
			func(ctx context.Context) error {
				shown, refs, refsErr = s.inicioRefs(ctx, &u)
				return nil
			},
			func(ctx context.Context) error {
				seen, seenErr = parte.Seen(ctx, s.q, u.ID, nil)
				return nil
			})
		// En otra: los papeles de todos, una vez (sirven para saber de cuáles es y para lo que espera), en cuáles puede serlo, en
		// cuáles ha entrado algo hace poco y las propuestas de la página.
		var moved []uuid.UUID
		var candErr error
		reads := []func(context.Context) error{
			func(ctx context.Context) error {
				if len(shown) > 0 {
					if batch, err := s.authz.Tanda(ctx, u.ID, shown); err != nil {
						slog.WarnContext(ctx, "inicio: papeles", "error", err)
					} else {
						roles = batch
					}
				}
				return nil
			},
			func(ctx context.Context) error {
				maybe, moved, candErr = s.inicioCandidatos(ctx, u, shown)
				return nil
			}}
		if full {
			reads = append(reads,
				func(ctx context.Context) error {
					if uniones, unionesErr = s.inboxWaiting(ctx, u, ""); unionesErr != nil {
						slog.WarnContext(ctx, "inicio: uniones pedidas", "error", unionesErr)
					}
					return nil
				},
				func(ctx context.Context) error {
					if abiertas, abiertasErr = s.inicioAbiertas(ctx, u, shown, refs); abiertasErr != nil {
						slog.WarnContext(ctx, "inicio: propuestas abiertas", "error", abiertasErr)
					}
					return nil
				})
		}
		_ = db.Juntas(ctx, reads...)
		mine = s.inicioMios(ctx, u, inicioDelante(maybe, moved), roles)
		// Sin saber cuáles se movieron, con más de los que se miran puede faltar justo el que tiene algo.
		cortados = candErr != nil && len(mine) > inicioProyectos
		// Y en las últimas: lo de arriba y los pedidos de sus proyectos, todos a la vez.
		reads = []func(context.Context) error{func(ctx context.Context) error {
			above = s.inicioArriba(r.WithContext(ctx), u, roles, shown, mine, refs, seen, errors.Join(seenErr, refsErr))
			return nil
		}}
		if full {
			var ps []conv.Project
			for _, p := range mine[:min(len(mine), inicioProyectos)] {
				ps = append(ps, convProject(refs[p.ID]))
			}
			reads = append(reads, func(ctx context.Context) error {
				got, gotErr = s.issues.AutoRequestsOf(ctx, ps, u.ID)
				return nil
			})
		}
		_ = db.Juntas(ctx, reads...)
		return nil
	}
	if !full {
		_ = proyectos(ctx)
		s.fragment(w, r, http.StatusOK, vrevision.InicioArribaView(above))
		return
	}
	var dosPasos []string
	var welcome *vcomunidad.WelcomeNotice
	// Lo de la cuenta y lo de la cabecera no dependen de los proyectos: viajan en las mismas idas.
	reads := []func(context.Context) error{proyectos,
		func(ctx context.Context) error {
			dosPasos = s.strongAuthPending(ctx, u)
			return nil
		},
		func(ctx context.Context) error {
			welcome = s.welcomeNotice(r.WithContext(ctx), u)
			return nil
		}}
	if db.Remembering(ctx) { // render las vuelve a pedir y ya están leídas
		reads = append(reads, s.lecturasDeCabecera(r, u)...)
	}
	_ = db.Juntas(ctx, reads...)
	vm := vrevision.InicioVM{Page: s.pageFor(w, r, u, textos.InicioTitulo.T(ctx), "inicio", vbase.Crumb{Label: textos.InicioTitulo.T(ctx)}),
		Arriba: above, DosPasos: dosPasos, Welcome: welcome, Uniones: uniones, Abiertas: abiertas, SinProyectos: len(mine) == 0}
	vm.SinLeer = refsErr != nil || unionesErr != nil || abiertasErr != nil || cortados
	// Lo contestado en una fila vuelve aquí (inicio_vuelta.go) con el aviso que dejan las páginas de proyecto.
	if kind, text := s.takeIssueFlash(w, r); text != "" {
		vm.Page.Flash, vm.Page.FlashKind = text, kind
	}

	if gotErr != nil {
		slog.WarnContext(ctx, "inicio: pedidos", "error", gotErr)
		got, vm.SinLeer = nil, true
	}
	var lines []vrevision.InicioPedido
	var conPedidos []store.Project // los que tienen pedidos que enseñar
	own := false
	for i, g := range got {
		p, reqs := mine[i], g.Requests
		if p.OriginTx != nil { // lo que un derivado copió del original no lo hizo quien lo derivó
			reqs = slices.DeleteFunc(slices.Clone(reqs), func(q issues.AutoRequest) bool {
				return !slices.ContainsFunc(q.Changes, func(c issues.PedidoChange) bool { return int64(c.Tx) > *p.OriginTx })
			})
		}
		if len(reqs) == 0 {
			continue
		}
		own = own || p.OriginTx == nil
		conPedidos = append(conPedidos, p)
		for _, q := range reqs {
			lines = append(lines, inicioLinea(ctx, refs[p.ID], q))
		}
	}
	tested := s.inicioProbado(ctx, conPedidos)
	slices.SortStableFunc(lines, func(a, b vrevision.InicioPedido) int { return b.Hasta.Compare(a.Hasta) })
	lines = lines[:min(len(lines), inicioMaxPedidos)]
	cut := min(len(lines), inicioLineas)
	vm.Pedidos, vm.Antiguos = lines[:cut], lines[cut:]
	vm.SinProbar = !tested && len(lines) > 0
	if !own { // quien contribuye desde fuera no tiene cambios fuera de sus derivados: se le enseña lo que le unieron
		var err error
		if vm.Unidas, err = s.inicioUnidas(ctx, u, shown, refs); err != nil {
			slog.WarnContext(ctx, "inicio: propuestas unidas", "error", err)
			vm.SinLeer = true
		}
	}
	s.render(w, r, http.StatusOK, vrevision.InicioView(vm))
}

// inicioALaVez es a cuántos proyectos se le pregunta a jig por su estado a la vez.
const inicioALaVez = 3

// inicioProbado dice si en alguno de ps hay algo probado, o no se puede saber: entonces no se dice que esté sin probar. El
// primero suele bastar; si no, los demás se preguntan a la vez.
func (s *Server) inicioProbado(ctx context.Context, ps []store.Project) bool {
	probado := func(p store.Project) bool {
		st, err := s.loadStatus(ctx, p)
		return err != nil || st.Green > 0
	}
	if len(ps) == 0 {
		return false
	}
	if probado(ps[0]) {
		return true
	}
	var found atomic.Bool
	var g errgroup.Group
	g.SetLimit(inicioALaVez)
	for _, p := range ps[1:] {
		g.Go(func() error {
			defer func() { // fuera de la goroutine de la petición, un pánico tumbaría el servidor
				if v := recover(); v != nil {
					slog.ErrorContext(ctx, "inicio: estado", "proyecto", p.Slug, "panic", v)
					found.Store(true)
				}
			}()
			if !found.Load() && probado(p) {
				found.Store(true)
			}
			return nil
		})
	}
	_ = g.Wait()
	return found.Load()
}

// inicioAbiertas son las propuestas sin cerrar de u y de sus agentes, las últimas que se movieron.
func (s *Server) inicioAbiertas(ctx context.Context, u store.User, shown []store.Project, refs map[uuid.UUID]vbase.ProjectRef) ([]vrevision.InicioAbierta, error) {
	ids := make([]uuid.UUID, len(shown))
	for i, p := range shown {
		ids[i] = p.ID
	}
	rows, err := s.q.TodayProposals(ctx, store.TodayProposalsParams{UserID: u.ID, Projects: ids, MaxRows: inicioMaxAbiertas})
	if err != nil {
		return nil, err
	}
	var out []vrevision.InicioAbierta
	for _, x := range rows {
		if ref, ok := refs[x.ProjectID]; ok {
			out = append(out, vrevision.InicioAbierta{Titulo: x.Title, Href: ref.Base() + "/propuestas/" + strconv.Itoa(int(x.Number)),
				Donde: ref.Org.Slug + "/" + ref.Project.Slug, Autor: x.AuthorName, Desde: x.UpdatedAt.Time})
		}
	}
	return out, nil
}

// inicioUnidas son las últimas propuestas de u y de sus agentes que se unieron.
func (s *Server) inicioUnidas(ctx context.Context, u store.User, shown []store.Project, refs map[uuid.UUID]vbase.ProjectRef) ([]vrevision.InicioAbierta, error) {
	ids := make([]uuid.UUID, len(shown))
	for i, p := range shown {
		ids[i] = p.ID
	}
	rows, err := s.q.MergedProposalsOf(ctx, store.MergedProposalsOfParams{UserID: u.ID, Projects: ids, MaxRows: inicioMaxAbiertas})
	if err != nil {
		return nil, err
	}
	var out []vrevision.InicioAbierta
	for _, x := range rows {
		if ref, ok := refs[x.ProjectID]; ok {
			out = append(out, vrevision.InicioAbierta{Titulo: x.Title, Href: ref.Base() + "/propuestas/" + strconv.Itoa(int(x.Number)),
				Donde: ref.Org.Slug + "/" + ref.Project.Slug, Autor: x.AuthorName, Desde: x.MergedAt.Time})
		}
	}
	return out, nil
}

// inicioMios son, de maybe (mayBeMember), los proyectos de los que u es miembro, hasta los que mira el parte.
func (s *Server) inicioMios(ctx context.Context, u store.User, maybe []store.Project, roles *authz.Authorizer) []store.Project {
	var mine []store.Project
	for _, p := range maybe {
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
	var per parte.Period
	if err == nil {
		per, err = parte.Parse("", "", seen, time.Now())
	}
	var rep parte.Report
	orgs := map[uuid.UUID]string{}
	if err == nil {
		out.Visto = per.Until
		for _, p := range mine {
			orgs[p.ID] = refs[p.ID].Org.Slug
		}
	}
	// Lo que espera y lo que salió mal no dependen entre sí: van en las mismas idas.
	var list esperapormi.List
	var waitErr error
	_ = db.Juntas(ctx,
		func(ctx context.Context) error {
			list, waitErr = svc.Waiting(ctx, actorOf(&u), shown, esperapormi.Request{Limit: limit, WithSnoozed: inicioCosas})
			return nil
		},
		func(ctx context.Context) error {
			if err == nil {
				rep, err = s.swarmReportSources().Wrongs(ctx, swarmReportActor(r, u), mine, orgs, per)
			}
			return nil
		})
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
	s.inicioRecados(ctx, u, roles, shown, refs, list.Items, out.Cosas)
	out.NDejadas = list.Snoozed
	for _, t := range list.SnoozedItems {
		out.Dejadas = append(out.Dejadas, inicioCosa(ctx, t))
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
		if p.SinVerde { // sin incidente que contarlo
			broken = true
			red = append(red, vrevision.InicioMal{Donde: p.Name, Que: textos.SinVerdeTodavia.T(ctx), Href: p.Path + "/verificacion"})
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
			add(textos.InicioRevertido.T(ctx, "@"+strconv.FormatUint(x.OfTx, 10), textos.MotivoGuardado(ctx, x.Motive)), "/cambio/"+strconv.FormatUint(x.Tx, 10))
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
	return inicioSinRepetir(ctx, append(red, out...)), broken, undone
}

// inicioSinRepetir deja una vez la línea que sale igual varias veces (los intentos de una misma tarea) y dice cuántas fueron.
func inicioSinRepetir(ctx context.Context, list []vrevision.InicioMal) []vrevision.InicioMal {
	times := map[vrevision.InicioMal]int{}
	for _, m := range list {
		times[m]++
	}
	out := make([]vrevision.InicioMal, 0, len(times))
	for _, m := range list {
		n := times[m]
		if n == 0 { // ya salió
			continue
		}
		times[m] = 0
		if n > 1 {
			m.Que = textos.InicioVeces.T(ctx, m.Que, n)
		}
		out = append(out, m)
	}
	return out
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
	href := t.Path + inicioAncla(t.Answers) // donde se ve y se rechaza esa cosa, no el principio de su página
	options := slices.ContainsFunc(t.Answers, func(a esperapormi.Answer) bool { return strings.HasPrefix(a.ID, "opcion ") })
	for _, a := range t.Answers {
		f := a.Form
		if f == nil {
			continue
		}
		// Aprobar lo que retira una versión más nueva se hace donde se ve qué se retira: la fila solo lleva allí.
		if a.ID == "aprobar" && slices.Contains(f.Needs, "retira") {
			return inicioSoloEnlace(c, textos.InicioVerLoQueRetira.T(ctx), href)
		}
		// Rechazar pide el porqué y cambiar un tope, dos números: en la fila van como enlace a donde se escriben.
		if a.ID == "cambiar_tope" || a.ID == "rechazar" && len(f.Needs) > 0 {
			link := vrevision.InicioRespuesta{Label: inicioEtiqueta(ctx, a) + "…", Href: href}
			if a.ID == "cambiar_tope" {
				link.Href = t.Path + "#tope" // el formulario del tope, en la página de su issue
			}
			c.Respuestas = append(c.Respuestas, link)
			continue
		}
		if len(f.Needs) > 1 {
			continue
		}
		x := vrevision.InicioRespuesta{Label: inicioEtiqueta(ctx, a), Action: f.Action, Vuelve: true}
		if len(f.Needs) == 1 {
			// Un solo campo por fila: el de contestar o el recado a un agente atascado.
			if written || a.ID != "responder" && a.ID != "recado" {
				continue
			}
			written, x.Escribir, x.Caja = true, f.Needs[0], textos.InicioTuRespuesta.T(ctx)
			x.Plegada, x.Abrir = options, textos.InicioOtraRespuesta.T(ctx)
			if a.ID == "recado" {
				x.Plegada, x.Abrir, x.Label, x.Caja = true, x.Label, textos.InicioEnviar.T(ctx), textos.InicioTuRecado.T(ctx)
				x.Max = issues.ErrandMaxText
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
	// Sin nada que se conteste aquí, basta un solo enlace.
	if !slices.ContainsFunc(c.Respuestas, func(x vrevision.InicioRespuesta) bool { return x.Action != "" }) {
		label := textos.InicioVerYContestar
		if t.Kind == porrevisar.KindIncident { // sin botón en la fila es que ya es de quien mira: no hay nada que contestar
			label = textos.InicioAbrir
		}
		return inicioSoloEnlace(c, label.T(ctx), href)
	}
	return c
}

// inicioSoloEnlace deja la fila con un único enlace a donde se contesta.
func inicioSoloEnlace(c vrevision.InicioCosa, label, href string) vrevision.InicioCosa {
	c.Respuestas = []vrevision.InicioRespuesta{{Label: label, Href: href}}
	return c
}

// inicioAncla es el `#…` de donde se contesta en su página: la fila de una aprobación (de cambios o de un despliegue), sacada del
// formulario que la rechaza; vacío con lo demás.
func inicioAncla(answers []esperapormi.Answer) string {
	for _, a := range answers {
		if a.ID != "rechazar" || a.Form == nil {
			continue
		}
		parts := strings.Split(a.Form.Action, "/")
		if n := len(parts); n >= 3 {
			switch parts[n-3] {
			case "aprobaciones":
				return "#" + approvals.Subject(a.Form.Fields["destino"], parts[n-2])
			case "despliegues":
				return "#desp-" + parts[n-2]
			}
		}
	}
	return ""
}
