package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"jighub/internal/analysis"
	"jighub/internal/api"
	"jighub/internal/approvals"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/escritura"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/live"
	"jighub/internal/llevar"
	"jighub/internal/md"
	"jighub/internal/obs"
	"jighub/internal/proposals"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/tope"
	"jighub/internal/trunks"
)

func init() {
	for k, v := range map[string][2]string{
		"prop-creada":          {"ok", "Propuesta creada. Un miembro del proyecto la revisará y, si le sirve, la unirá."},
		"prop-actualizada":     {"ok", "Subiste una versión nueva de la propuesta."},
		"prop-sin-descripcion": {"aviso", "Subiste la versión, pero la descripción no se guardó: alguien la cambió mientras tanto."},
		"prop-titulo":          {"ok", "Título guardado."},
		"prop-unida":           {"ok", "Propuesta unida: entró al tronco."},
		"prop-pendiente":       {"aviso", "Una zona protegida retuvo el cambio: entrará al tronco cuando se apruebe."},
		"prop-unir-pedida":     {"ok", "Quedó pedido: se unirá sola cuando la verificación previa de esta versión quede en verde."},
		"prop-unir-cancelada":  {"ok", "Cancelado: ya no se unirá sola."},
		"prop-cerrada":         {"ok", "Propuesta cerrada."},
		"prop-spam":            {"ok", "Propuesta cerrada como spam. Si no lo era, reábrela."},
		"prop-repartida":       {"ok", "Propuesta repartida: las nuevas quedan enlazadas en la conversación."},
		"prop-retirada":        {"ok", "Versión retirada: no entró al tronco. La propuesta sigue abierta y se puede subir otra versión."},
		"prop-tarde":           {"aviso", "No se retiró: la decisión de otra persona se registró antes."},
		"prop-tarde-cerrar":    {"aviso", "No se cerró: la decisión de otra persona sobre la versión que esperaba se registró antes."},
		"prop-borrador":        {"ok", "Borrador guardado. Nadie puede unirlo ni recibe aviso hasta que lo marques «Lista para revisión»."},
		"prop-lista":           {"ok", "Marcada como lista para revisión: ya se avisó a quienes aprueban."},
		"prop-a-borrador":      {"ok", "Devuelta a borrador: no se puede unir hasta que la marques lista."},
		"prop-reabierta":       {"ok", "Propuesta reabierta."},
		"prop-depende":         {"ok", "Guardado: no se unirá antes que la otra."},
		"prop-no-depende":      {"ok", "Dependencia quitada."},
		"prop-pruebas":         {"ok", "Pruebas aprobadas: la propuesta ya puede subirse a su tronco y probarse."},
		"prop-ajustes":         {"ok", "Ajustes de propuestas guardados."},

		"prop-visto-bueno":          {"ok", "Visto bueno dado."},
		"prop-cambios-pedidos":      {"ok", "Cambios pedidos."},
		"prop-comentada":            {"ok", "Comentario publicado."},
		"prop-veredicto-retirado":   {"ok", "Retiraste tu veredicto."},
		"prop-veredicto-descartado": {"ok", "Veredicto descartado."},
	} {
		flashTexts[k] = v
	}
}

// wirePropuestas crea los servicios de Propuestas y Troncos y registra su tipo de conversación. Se llama al armar el servidor.
func (s *Server) wirePropuestas() {
	s.trunks = trunks.New(s.q, s.jd)
	s.rels = releases.New(s.q, s.jd, s.trunks, s.labels, s.cfg.DataDir)
	s.rels.Storage = s.space
	s.rels.Pool = s.pool
	s.rels.SetMaxBuilds(s.cfg.MaxReleaseBuilds)
	s.props = proposals.New(s.pool, s.q, s.jd, s.conv, s.trunks)
	s.props.Space = s.space
	s.props.Explain = func(ctx context.Context, org, viewer uuid.UUID) string { return s.space.Explain(ctx, org, viewer, 0) }
	s.props.SetCommunity(s.com)
	s.props.SetLabels(s.labels)
	s.props.SetAccess(s.authz)
	s.props.SetOnChange(func(p store.Project, n int) { // el tronco corto de una propuesta cambió: refresca su página en vivo
		if s.vivo.bus != nil {
			s.vivo.bus.Send(live.Signal{Project: p.ID, Kind: "conversacion:proposal", Tx: uint64(n)})
		}
	})
	s.conv.Register(s.props.Kind())
	s.wireAutoMerge()
	s.wireRestacks()
	s.wireBackports()
	s.api.SetProposals(api.ProposalTools{Props: s.props})
	uploads := s.issueFileTools() // los mismos puestos y el mismo ritmo que las demás subidas grandes
	s.api.SetReleases(api.ReleaseTools{
		Rels: s.rels, Trunks: s.trunks, Slot: uploads.Slot, Body: uploads.Body,
		Principal: func(ctx context.Context, p store.Project) (trunks.PrincipalState, error) {
			st, err := s.loadStatus(ctx, p)
			if err != nil {
				return trunks.PrincipalState{}, err
			}
			return s.principalState(ctx, ProjectRef{Project: p}, st), nil
		},
		Refresh: s.refreshInline,
		Mtime:   s.relMtime,
	})
	s.wireForks() // derivados_api.go
}

// registerPropuestas añade las rutas de Propuestas, Troncos, Marcadores y Versiones al mux de proyectos.
func (s *Server) registerPropuestas(p *http.ServeMux) {
	const pp = "/{org}/{proj}/propuestas"
	p.HandleFunc("GET "+pp, s.project(s.propList))
	p.HandleFunc("GET "+pp+"/nueva", s.project(s.propNew))
	p.HandleFunc("GET /{org}/{proj}/contribuir", s.project(s.contribute))
	p.HandleFunc("GET /{org}/{proj}/citar", s.project(s.citePage))
	p.HandleFunc("POST "+pp+"/ajustes", s.project(s.writer(authz.ProjectSettings, s.propSettings)))
	p.HandleFunc("POST "+pp, s.project(s.writerMax(authz.ProjectPropose, 4<<20, s.propCreate)))
	p.HandleFunc("GET "+pp+"/{n}", s.project(s.propSummaryOrPatch)) // con .patch o .diff, la descarga
	p.HandleFunc("GET "+pp+"/{n}/archivos", s.project(s.propFiles))
	p.HandleFunc("GET /{org}/{proj}/vivo/proposal/{n}", s.project(s.propLive))
	p.HandleFunc("GET "+pp+"/{n}/versiones", s.project(s.propVersions))
	p.HandleFunc("GET "+pp+"/{n}/diff.json", s.project(s.propDiffJSON))
	p.HandleFunc("GET "+pp+"/{n}/resumen.json", s.project(s.propReviewSummaryJSON)) // resumen_revision.go
	p.HandleFunc("GET "+pp+"/{n}/motivo.json", s.project(s.propLineMotive))
	p.HandleFunc("POST "+pp+"/{n}/visto", s.project(s.propSeen))
	p.HandleFunc("GET "+pp+"/{n}/vistos.json", s.project(s.propViewed))
	p.HandleFunc("GET "+pp+"/{n}/mios.json", s.project(s.propMineJSON))
	p.HandleFunc("POST "+pp+"/{n}/archivo/visto", s.project(s.writer(authz.ProjectComment, s.propPostViewed)))
	p.HandleFunc("POST "+pp+"/{n}/asignados", s.project(s.writer(authz.ProjectLand, s.propAssign)))
	p.HandleFunc("POST "+pp+"/{n}/hito", s.project(s.writer(authz.ProjectLand, s.propMilestone)))          // hito_propuesta.go
	p.HandleFunc("POST "+pp+"/{n}/depende", s.project(s.writer(authz.ProjectPropose, s.propDepend(true)))) // propuesta_depende.go
	p.HandleFunc("POST "+pp+"/{n}/depende/quitar", s.project(s.writer(authz.ProjectPropose, s.propDepend(false))))
	p.HandleFunc("POST "+pp+"/{n}/revisores", s.project(s.writer(authz.ProjectComment, s.propAskReview)))
	p.HandleFunc("POST "+pp+"/{n}/revisores/quitar", s.project(s.writer(authz.ProjectComment, s.propDropReview)))
	p.HandleFunc("POST "+pp+"/{n}/suscripcion", s.project(s.writer(authz.ProjectRead, s.propSubscription)))
	p.HandleFunc("GET "+pp+"/{n}/cambio/{tx}/comentarios.json", s.project(s.propCommentsJSON))
	p.HandleFunc("POST "+pp+"/{n}/cambio/{tx}/comentarios", s.project(s.writer(authz.ProjectComment, s.propComment)))
	p.HandleFunc("POST "+pp+"/{n}/comentarios", s.project(s.writer(authz.ProjectComment, s.propComment)))
	p.HandleFunc("POST "+pp+"/{n}/cambio/{tx}/revision/lote/enviar", s.project(s.writer(authz.ProjectComment, s.propSubmitBatch)))
	p.HandleFunc("POST "+pp+"/{n}/cambio/{tx}/revision/lote/descartar", s.project(s.writer(authz.ProjectComment, s.propDiscardBatch)))
	// La isla del diff cuelga las acciones de cada comentario de la base de la propuesta.
	p.HandleFunc("POST "+pp+"/{n}/comentarios/{id}/editar", s.project(s.writer(authz.ProjectComment, s.editComment)))
	p.HandleFunc("POST "+pp+"/{n}/comentarios/{id}/borrar", s.project(s.writer(authz.ProjectComment, s.deleteComment)))
	p.HandleFunc("POST "+pp+"/{n}/comentarios/{id}/reaccion", s.project(s.writer(authz.ProjectComment, s.reactComment)))
	p.HandleFunc("POST "+pp+"/{n}/comentarios/{id}/resolver", s.project(s.writer(authz.ProjectComment, s.resolveThread)))
	p.HandleFunc("GET "+pp+"/{n}/comentarios/{id}/historial", s.project(s.commentHistory))
	p.HandleFunc("POST "+pp+"/{n}/descripcion", s.project(s.writer(authz.ProjectComment, s.propDescription)))
	p.HandleFunc("POST "+pp+"/{n}/titulo", s.project(s.writer(authz.ProjectComment, s.propTitle)))
	p.HandleFunc("POST "+pp+"/{n}/reaccion", s.project(s.writer(authz.ProjectComment, s.propReact)))
	p.HandleFunc("POST "+pp+"/{n}/etiquetas", s.project(s.writer(authz.ProjectLand, s.propLabel)))
	p.HandleFunc("POST "+pp+"/{n}/enlaces", s.project(s.writer(authz.ProjectLand, s.propLink)))
	p.HandleFunc("POST "+pp+"/{n}/veredicto", s.project(s.writer(authz.ProjectComment, s.propVerdict)))
	p.HandleFunc("POST "+pp+"/{n}/veredicto/retirar", s.project(s.writer(authz.ProjectComment, s.propVerdictWithdraw)))
	p.HandleFunc("POST "+pp+"/{n}/veredicto/descartar", s.project(s.writer(authz.ProjectSettings, s.propVerdictDismiss)))
	p.HandleFunc("POST "+pp+"/{n}/unir", s.project(s.writer(authz.ProjectLand, s.propMerge)))
	p.HandleFunc("POST "+pp+"/{n}/unir-cuando-pase", s.project(s.writer(authz.ProjectLand, s.propAutoMerge)))
	p.HandleFunc("POST "+pp+"/{n}/cancelar-union", s.project(s.writer(authz.ProjectPropose, s.propAutoMergeCancel)))
	s.registerPropBackports(p, pp) // propuestas_llevar.go
	p.HandleFunc("POST "+pp+"/{n}/cerrar", s.project(s.writer(authz.ProjectPropose, s.propClose)))
	p.HandleFunc("POST "+pp+"/{n}/spam", s.project(s.writer(authz.ProjectSettings, s.propSpam)))
	p.HandleFunc("POST "+pp+"/{n}/lista", s.project(s.writer(authz.ProjectPropose, s.propReady(true))))
	p.HandleFunc("POST "+pp+"/{n}/borrador", s.project(s.writer(authz.ProjectPropose, s.propReady(false))))
	p.HandleFunc("POST "+pp+"/{n}/reabrir", s.project(s.writer(authz.ProjectPropose, s.propReopen)))
	p.HandleFunc("POST "+pp+"/{n}/deshacer", s.project(s.writer(authz.ProjectPropose, s.propUndo))) // propuestas_deshacer.go
	p.HandleFunc("POST "+pp+"/{n}/poner-al-dia", s.project(s.writer(authz.ProjectPropose, s.propRebase)))
	p.HandleFunc("POST "+pp+"/{n}/desencadenar", s.project(s.writer(authz.ProjectPropose, s.propUnstack)))
	p.HandleFunc("GET "+pp+"/{n}/debajo", s.project(s.propUnder)) // debajo.go
	p.HandleFunc("GET "+pp+"/{n}/repartir", s.project(s.propSplitForm))
	p.HandleFunc("POST "+pp+"/{n}/repartir", s.project(s.writerMax(authz.ProjectPropose, 4<<20, s.propSplit)))
	p.HandleFunc("POST "+pp+"/{n}/sugerencia/{id}", s.project(s.writer(authz.ProjectPropose, s.propSuggestion)))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/sugerencia/{id}", s.project(s.writer(authz.ProjectLand, s.changeSuggestion)))
	p.HandleFunc("GET "+pp+"/{n}/sugerencias", s.project(s.propSuggestions))
	p.HandleFunc("POST "+pp+"/{n}/sugerencias", s.project(s.writer(authz.ProjectPropose, s.propSuggestionsApply)))
	p.HandleFunc("GET /{org}/{proj}/cambio/{tx}/sugerencias", s.project(s.changeSuggestions))
	p.HandleFunc("POST /{org}/{proj}/cambio/{tx}/sugerencias", s.project(s.writer(authz.ProjectLand, s.changeSuggestionsApply)))
	p.HandleFunc("POST "+pp+"/{n}/aprobar-pruebas", s.project(s.writer(authz.ProjectLand, s.propApproveChecks)))
	p.HandleFunc("GET "+pp+"/{n}/actualizar", s.project(s.propEditForm))
	p.HandleFunc("POST "+pp+"/{n}/actualizar", s.project(s.writerMax(authz.ProjectPropose, 4<<20, s.propUpdate)))
	s.registerTroncos(p)
	s.registerVersiones(p)
	s.registerHojaDeRuta(p)
	s.registerVersionesFeed(p)
}

// writerMax es writer con otro tope de cuerpo (las propuestas llevan parches y archivos). El cuerpo se recibe solo cuando ya
// se sabe que quien envía puede escribir, y la memoria de la petición se pide con él ya recibido.
func (s *Server) writerMax(act authz.Action, max int64, h writeFn) func(http.ResponseWriter, *http.Request, ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, up *store.User) {
		body := r.Body
		r.Body = http.NoBody // un rechazo (y su «volver») no lee el formulario
		r, ok := s.mayWrite(w, r, ref, up, act)
		if !ok {
			return
		}
		refuse := func(status int, title, msg string) {
			if wantsJSON(r) {
				s.writeJSON(w, status, map[string]string{"error": msg})
				return
			}
			s.fail(w, r, status, title, msg)
		}
		// Solo el formulario de la página, y se sabe antes de leerlo: quien envía no elige cómo se lee.
		if !subidas.OnlyType(r, "application/x-www-form-urlencoded") {
			w.Header().Set("Connection", "close")
			refuse(http.StatusUnsupportedMediaType, "Formulario no admitido", "Las propuestas solo aceptan el formulario de la página.")
			return
		}
		// Primero se recibe entero, con ritmo y plazo y sin memoria apartada; después se aparta lo que cueste.
		got, err := tope.Receive(r.Context(), w, r.ContentLength, http.MaxBytesReader(w, body, max))
		if err != nil {
			w.Header().Set("Connection", "close")
			r = r.WithContext(context.WithoutCancel(r.Context())) // un plazo de lectura vencido cancela la petición
			var tooLarge *http.MaxBytesError
			var busy *tope.MemoryError
			if errors.As(err, &busy) {
				busy.SetHeader(w.Header())
				refuse(busy.Status(), "No se hizo", busy.UserMessage())
				return
			}
			if errors.As(err, &tooLarge) {
				obs.CountBodyTooLarge()
				refuse(http.StatusRequestEntityTooLarge, "La propuesta es demasiado grande", "El formulario pasa de 4 MiB. Sube menos archivos a la vez o usa la API.")
				return
			}
			refuse(http.StatusRequestTimeout, "El envío tardó demasiado", "El formulario llegaba demasiado despacio. Vuelve a enviarlo cuando tengas mejor conexión.")
			return
		}
		defer got.Close()
		ctx, release, err := proposals.ReserveBody(r.Context(), got.Size, max)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		defer release()
		r = r.WithContext(ctx)
		r.Body = io.NopCloser(got)
		_ = r.ParseForm()
		// Recibir y esperar memoria pudo tardar minutos: se vuelve a mirar quién es y qué puede, como en la subida de código.
		ref, u, _, gone := s.uploadRecheck(r.Context(), r, ref, false)
		if gone != nil {
			refuse(gone.Status, "No se hizo", gone.Msg)
			return
		}
		h(w, r, ref, u)
		s.pulseWrite(r, ref)
	}
}

// ---------- datos ----------

// PropRow es una fila de la lista.
type PropRow struct {
	P        proposals.Proposal
	Labels   []labels.Label
	Comments int
	Href     string
	Origin   *PropOrigin        // nil: no es entre proyectos
	Auto     bool               // tiene «Unir cuando pase» pedido; quién, solo en su página
	Cambio   int                // abierta y cambiada desde la versión en la que quien mira comentó (0: no)
	Mark     proposals.ListMark // cómo van sus comprobaciones (marcas_lista.go); "": nada que decir
	Review   string             // proposals.VerdictApprove o VerdictChanges, de quien puede unir ("": ninguno)
	Refs     templ.Component    // referencias automáticas del título, fuera de su enlace
}

// PropListVM es la lista de propuestas.
type PropListVM struct {
	Page
	Base            string
	Q               proposals.Query
	QText           string
	Res             proposals.Result
	Rows            []PropRow
	Labels          []labels.Label // las del proyecto, para los atajos
	AnyProposal     bool           // el proyecto tiene propuestas (aunque este filtro no devuelva ninguna)
	CanPropose      bool
	ProposeOff      bool // el proyecto cerró las propuestas de fuera para esta cuenta (interruptor o límite)
	CanLand         bool
	LoggedIn        bool
	OriginHref      string // «Proponer al original», si este proyecto es un derivado
	OriginName      string
	ContribHref     string                  // «Cómo contribuir»
	HasGuide        bool                    // el proyecto tiene CONTRIBUTING.md
	CanSet          bool                    // puede cambiar los ajustes del proyecto
	Stale           proposals.StaleSettings // plazo de las propuestas sin movimiento
	RequireResolved bool                    // «Exigir conversaciones resueltas» antes de unir
	Review          proposals.ReviewSettings
	// OrgReview es lo que rige cuando la organización pide más que el proyecto.
	OrgReview    *proposals.ReviewSettings
	OrgResolved  bool   // la organización exige conversaciones resueltas y el proyecto no
	LabelRules   string // etiquetas automáticas por ruta, una regla por línea
	ReminderDays int    // recordar la revisión pendiente tras estos días quieta (0: apagado)
}

// propQuery lee la búsqueda de la lista: `?q=` con la sintaxis de proposals.ParseQuery; sin ella, las abiertas. `?autor=` es el atajo
// de «Mis propuestas» (`?autor=yo`) y de los enlaces a las de una persona.
func propQuery(r *http.Request) proposals.Query {
	v := r.URL.Query()
	qs := "is:abierta"
	if v.Has("q") {
		qs = v.Get("q")
	}
	if a := strings.TrimSpace(v.Get("autor")); a != "" {
		qs += " autor:" + strconv.Quote(strings.TrimPrefix(a, "@"))
	}
	q := proposals.ParseQuery(qs)
	q.Page, _ = strconv.Atoi(v.Get("pagina"))
	return q
}

func (s *Server) propList(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "propuestas", "Propuestas", Crumb{Label: "Propuestas"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	q := propQuery(r)
	if u != nil {
		q.Me = u.Handle
	}
	vm := PropListVM{Page: pg, Base: ref.Base() + "/propuestas", Q: q, QText: q.String(), LoggedIn: u != nil}
	vm.CanPropose = s.can(ctx, u, authz.ProjectPropose, ref)
	vm.CanLand = s.can(ctx, u, authz.ProjectLand, ref)
	s.props.SweepStale(ctx, ref.Project) // avisa y cierra las que llevan tiempo quietas, antes de listar
	if vm.CanSet = s.can(ctx, u, authz.ProjectSettings, ref); vm.CanSet {
		vm.Stale, _ = s.props.StaleSettings(ctx, ref.Project)
		vm.Review, _ = s.props.ProjectReviewSettings(ctx, ref.Project)
		if eff, err := s.props.ReviewSettings(ctx, ref.Project); err == nil && eff != vm.Review {
			vm.OrgReview = &eff
		}
		vm.LabelRules, _ = s.props.LabelRules(ctx, ref.Project)
		vm.ReminderDays, _ = s.props.ReviewReminderDays(ctx, ref.Project)
		vm.RequireResolved, _ = s.props.ProjectRequiresResolved(ctx, ref.Project)
		if eff, err := s.props.RequiresResolved(ctx, ref.Project); err == nil {
			vm.OrgResolved = eff && !vm.RequireResolved
		}
	}
	if vm.CanPropose && u != nil && s.com.Gate(ctx, ref.Project, *u, community.ActPropose) != nil { // interruptor y límites (moderacion_avanzada.go)
		vm.CanPropose = false
		vm.ProposeOff = true
	}
	if vm.Res, err = s.props.Search(ctx, ref.Project, q); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las propuestas", err.Error())
		return
	}
	keys := make([]string, len(vm.Res.Items))
	for i, it := range vm.Res.Items {
		keys[i] = strconv.Itoa(it.Number)
	}
	cp := convProject(ref)
	lbl, _ := s.labels.ForSubjects(ctx, cp, "proposal", keys)
	member := s.isMember(ctx, ref.Project, u)
	seen := s.propSources(ctx, r, u, vm.Res.Items...)
	auto, err := s.props.AutoMergesOf(ctx, ref.Project, vm.Res.Items)
	if err != nil {
		s.logErr(r, err) // la lista sale igual, sin la marca
	}
	verdicts, err := s.props.ReviewMarks(ctx, ref.Project, vm.Res.Items)
	if err != nil {
		s.logErr(r, err) // igual: sin la marca
	}
	marks, err := s.props.ListMarks(ctx, ref.Project, vm.Res.Items)
	if err != nil {
		s.logErr(r, err) // igual: sin la marca
	}
	var reviewed map[int]proposals.Reviewed
	if u != nil {
		numbers := make([]int, len(vm.Res.Items))
		for i, it := range vm.Res.Items {
			numbers[i] = it.Number
		}
		if reviewed, err = s.props.LastReviewed(ctx, ref.Project, *u, numbers...); err != nil {
			s.logErr(r, err) // igual: sin la marca
		}
	}
	rules := s.conv.Autolinks(ctx, ref.Project.ID)
	for i, it := range vm.Res.Items {
		it.PendingApproval = authz.MembersOnly(member, it.PendingApproval)
		changed := 0
		if it.State == proposals.StateOpen {
			changed, _ = reviewed[it.Number].Since(0) // la galleta de lo visto no llega a la lista: comentarios y veredictos
		}
		vm.Rows = append(vm.Rows, PropRow{P: it, Labels: lbl[keys[i]], Comments: it.Comments, Href: vm.Base + "/" + keys[i], Origin: propOriginOf(it, seen), Auto: auto[it.ID], Mark: marks[it.ID], Review: verdicts[it.ID], Cambio: changed, Refs: refsBeside(it.Title, rules)})
	}
	vm.Labels, _ = s.labels.Effective(ctx, cp)
	o, m, c, _ := s.props.Counts(ctx, ref.Project)
	vm.AnyProposal = o+m+c > 0
	vm.ContribHref = ref.Base() + "/contribuir"
	vm.HasGuide = pg.Status != nil && s.contribInfo(ctx, ref, pg.Status.Tip, u).Guide != nil
	if op, org := s.visibleOrigin(ctx, ref.Project, u); op != nil {
		pref := ProjectRef{Org: *org, Project: *op}
		vm.OriginHref = pref.Base() + "/propuestas/nueva?derivado=" + ref.Org.Slug + "/" + ref.Project.Slug
		vm.OriginName = org.Slug + "/" + op.Slug
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	s.render(w, r, http.StatusOK, propListView(vm))
}

func (s *Server) propSettings(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	atoi := func(k string) int { n, _ := strconv.Atoi(strings.TrimSpace(r.FormValue(k))); return n }
	st := proposals.StaleSettings{Enabled: r.FormValue("activo") != "0", Days: atoi("dias"), CloseDays: atoi("cierre")}
	save := func() error {
		return s.props.ChangeStaleSettings(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, st)
	}
	if r.FormValue("seccion") == "unir" { // cada formulario de la página guarda solo lo suyo
		save = func() error { // frena o deja pasar uniones: queda en la auditoría, como las demás reglas del proyecto
			if err := s.props.ChangeRequireResolved(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, r.FormValue("resueltas") == "si"); err != nil {
				return err
			}
			return s.saveReviewSettings(r, ref, u)
		}
	}
	if r.FormValue("seccion") == "etiquetas" {
		save = func() error {
			return s.props.SetLabelRules(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, r.FormValue("reglas"))
		}
	}
	if r.FormValue("seccion") == "recordar" {
		save = func() error {
			return s.props.SetReviewReminderDays(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, atoi("recordar"))
		}
	}
	if err := save(); err != nil {
		status := http.StatusInternalServerError // el detalle de un 500 lo guarda fail
		if proposals.IsUserError(err) {
			status = http.StatusUnprocessableEntity
		}
		s.fail(w, r, status, "No se guardaron los ajustes", err.Error())
		return
	}
	s.setFlash(w, "prop-ajustes")
	http.Redirect(w, r, ref.Base()+"/propuestas", http.StatusSeeOther)
}

// ---------- nueva propuesta ----------

// PropFormVM es el formulario de una propuesta nueva o de una versión nueva.
type PropFormVM struct {
	Page
	Base   string
	Update *proposals.Proposal // no nil: es una versión nueva de esta propuesta
	Title  string
	Body   string
	Mode   string // parche | archivo | derivado
	Patch  string
	Files  [proposals.EditorSlots]PropFileSlot
	Tip    uint64
	BaseTx string
	Forks  []PropFork
	Fork   string // id del derivado elegido
	On     string // número de la propuesta sobre la que se abre (encadenadas)
	From   string
	To     string
	Alert  string
	Note   string
	Quota  string
	Draft  bool // subir como borrador
	// TitleSeen es, al subir una versión, el título que traía el formulario: si no se tocó, no pisa el de ahora.
	TitleSeen string
	// BodySeen es lo mismo con la descripción: su huella (textHash).
	BodySeen string

	Guide        *GuideVM // la guía de contribución del proyecto, si la tiene
	Conduct      string   // enlace al código de conducta, si lo tiene
	Welcome      *Welcome // el saludo del proyecto, si es la primera vez
	ContribHref  string   // «Cómo contribuir»
	TemplatePath string   // la descripción vino precargada de esta plantilla del proyecto
	TemplateFrom string   // «organización/perfil» si esa plantilla es heredada
	// SecretPaths son las rutas que parecen traer una clave: subir pide marcar que no la llevan.
	SecretPaths []string

	Templates       []community.ProposalTemplate // las del proyecto, solo en una propuesta nueva
	TemplateSlug    string                       // la elegida
	TemplateNotice  string                       // por qué no se puso la que se pidió
	TemplateOffered string                       // su texto, cuando la descripción ya tenía otro

	NoSpace bool   // la cuenta puede tener espacio personal y no lo tiene (lacksSpace)
	Terms   string // versión de las condiciones que acepta quien lo crea; vacía si no hay
}

// PropFileSlot es un archivo del editor.
type PropFileSlot struct {
	Path    string
	Content string
	Delete  bool
	EOL     string // saltos que tenía el archivo (lf | crlf): el navegador manda siempre CRLF
}

// PropFork es un derivado desde el que se puede proponer.
type PropFork struct {
	ID       string
	Name     string
	OriginTx uint64
	Tip      uint64
	Trunks   []PropForkTrunk // los abiertos, aparte de `principal`
}

func (s *Server) propForm(ctx context.Context, ref ProjectRef, u *store.User, vm *PropFormVM) {
	vm.Base = ref.Base() + "/propuestas"
	if vm.Mode == "" {
		vm.Mode = "archivo"
	}
	if lr, err := s.jd.Log(ctx, ref.Project.JigdProject, 0, 0, 1); err == nil {
		vm.Tip = lr.Tip
	}
	// El formulario dice de qué @N parte: sin esto, lo que entre antes de enviar se desharía. La punta se lee antes que cualquier
	// archivo que se precargue. Al recibirlo, inputFromForm pone el que traía.
	if vm.Tip > 0 {
		vm.BaseTx = strconv.FormatUint(vm.Tip, 10)
	}
	if u == nil {
		return
	}
	vm.NoSpace, vm.Terms = s.lacksSpace(ctx, *u), s.terms()
	// Se propone desde un derivado propio: uno donde la persona puede entrar cambios, esté en la organización que esté.
	forks, _ := s.com.ForksAcross(ctx, ref.Project.ID, u.ID)
	for _, f := range forks {
		fp := store.Project{ID: f.ID, OrgID: f.OrgID, Slug: f.Slug, Name: f.Name, JigdProject: f.JigdProject, Visibility: f.Visibility, JigdDoubtMs: f.JigdDoubtMs}
		if f.JigdDoubtMs != nil || f.JigdUnlinkedName != nil || !s.canWriteThere(ctx, fp, u) {
			continue
		}
		pf := PropFork{ID: f.ID.String(), Name: f.OrgSlug + "/" + f.Slug}
		if f.OriginTx != nil {
			pf.OriginTx = uint64(*f.OriginTx)
		}
		if lr, err := s.jd.Log(ctx, f.JigdProject, 0, 0, 1); err == nil {
			pf.Tip = lr.Tip
		}
		pf.Trunks = s.forkTrunks(ctx, f.JigdProject)
		vm.Forks = append(vm.Forks, pf)
	}
}

func (s *Server) propNew(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.can(ctx, u, authz.ProjectPropose, ref) {
		s.deny(w, r, ref)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "propuestas", "Nueva propuesta", Crumb{Label: "Propuestas", Href: ref.Base() + "/propuestas"}, Crumb{Label: "Nueva"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := PropFormVM{Page: pg}
	s.propForm(ctx, ref, u, &vm)
	s.propFormGuide(ctx, ref, u, &vm)
	vm.preloadTemplate(r.URL.Query().Get("plantilla"))
	vm.On = r.URL.Query().Get("sobre")
	if f := r.URL.Query().Get("archivo"); f != "" {
		if b, _, err := s.jd.ReadFile(ctx, ref.Project.JigdProject, vm.Tip, f, 256<<10); err == nil && !strings.ContainsRune(string(b), 0) {
			eol, _ := eolOf(b)
			vm.Files[0] = PropFileSlot{Path: f, Content: string(b), EOL: eol}
		} else {
			vm.Files[0] = PropFileSlot{Path: f}
		}
		vm.Mode = "archivo"
	}
	if d := r.URL.Query().Get("derivado"); d != "" {
		for _, f := range vm.Forks {
			if f.Name == d {
				vm.Mode, vm.Fork = "derivado", f.ID // el rango lo pone derivedSource: depende del tronco que se elija
			}
		}
	}
	s.render(w, r, http.StatusOK, propFormView(vm))
}

// inputFromForm lee lo que subió la persona. Devuelve el título, la descripción y la entrada para el servicio.
func (s *Server) inputFromForm(ctx context.Context, r *http.Request, ref ProjectRef, u *store.User, vm *PropFormVM) (proposals.Input, error) {
	_ = r.ParseForm()
	vm.Title = strings.TrimSpace(r.FormValue("titulo"))
	vm.Body = r.FormValue("descripcion")
	vm.Mode = r.FormValue("modo")
	vm.Patch = r.FormValue("parche")
	vm.Note = strings.TrimSpace(r.FormValue("nota"))
	vm.Fork, vm.From, vm.To = r.FormValue("derivado"), strings.TrimSpace(r.FormValue("desde")), strings.TrimSpace(r.FormValue("hasta"))
	vm.BaseTx = strings.TrimSpace(r.FormValue("base"))
	// Los archivos del editor se leen en cualquier modo: al volver a pintar el formulario no se pierde lo de otra pestaña.
	paths, contents, dels, eols := r.Form["ruta"], r.Form["contenido"], r.Form["borrar"], r.Form["eol"]
	for i := 0; i < len(vm.Files) && i < len(paths); i++ {
		vm.Files[i].Path = strings.TrimSpace(paths[i])
		if i < len(contents) {
			vm.Files[i].Content = contents[i]
		}
		if i < len(eols) {
			vm.Files[i].EOL = eols[i]
		}
		vm.Files[i].Delete = slices.Contains(dels, strconv.Itoa(i))
	}
	in := proposals.Input{Title: vm.Title, Body: vm.Body, Note: vm.Note, Draft: r.FormValue("borrador") != "", RequireBase: true}
	vm.Draft = in.Draft
	if vm.On = strings.TrimSpace(r.FormValue("sobre")); vm.On != "" && vm.Update == nil {
		n, err := strconv.Atoi(strings.TrimPrefix(vm.On, "#"))
		if err != nil || n <= 0 {
			return in, errors.New("«Encima de» es el número de una propuesta.")
		}
		in.On = n
	}
	norm := func(t string) string { return strings.ReplaceAll(t, "\r\n", "\n") }
	switch vm.Mode {
	case "parche":
		in.Patch = norm(vm.Patch)
	case "derivado":
		src, err := s.derivedSource(ctx, ref, u, vm)
		if err != nil {
			return in, err
		}
		in.Source = src
	default:
		vm.Mode = "archivo"
		// Solo los archivos enteros parten de lo que se precargó; un parche o un derivado van contra la punta.
		if n, err := strconv.ParseUint(vm.BaseTx, 10, 64); err == nil {
			in.BaseTx = n
		}
		for _, f := range vm.Files {
			if f.Path == "" {
				continue
			}
			content := withEOL(toLF(f.Content), f.EOL)
			in.Files = append(in.Files, proposals.FileInput{Path: f.Path, Content: []byte(content), Delete: f.Delete})
		}
	}
	if r.PostFormValue("usar_plantilla") != "" { // no propone nada
		return in, nil
	}
	// Lo propuesto lo lee quien ve la propuesta: una clave se detiene aquí como en el editor y en la API.
	written := make([]escritura.Change, len(in.Files))
	for i, f := range in.Files {
		written[i] = escritura.Change{Path: f.Path, Content: f.Content, Delete: f.Delete}
	}
	in.AllowSecrets = r.Form["secreto"]
	if no := escritura.ProposalSecrets(written, in.Patch, in.AllowSecrets); no != nil {
		return in, errors.New(vm.askSecrets(no.Paths, in.AllowSecrets))
	}
	return in, nil
}

// askSecrets pone las casillas de lo que falta confirmar y devuelve el porqué. Las ya marcadas siguen: un parche se mira dos
// veces y perderlas haría pedirlas en bucle.
func (vm *PropFormVM) askSecrets(paths, confirmed []string) string {
	vm.SecretPaths = append(slices.Clone(confirmed), paths...)
	slices.Sort(vm.SecretPaths)
	vm.SecretPaths = slices.Compact(vm.SecretPaths)
	return "Todavía no se subió nada: parece que hay claves en " + strings.Join(paths, ", ") +
		". Si son de verdad, quítalas y cámbialas en su proveedor. Si no lo son, marca las casillas de abajo y vuelve a enviar."
}

func (s *Server) formFail(w http.ResponseWriter, r *http.Request, vm PropFormVM, err error) {
	var no *escritura.Refusal
	if errors.As(err, &no) && no.Code == "possible_secret" { // lo que solo se ve con el parche aplicado
		err = &proposals.Error{Msg: vm.askSecrets(no.Paths, r.Form["secreto"])}
	}
	if proposals.IsUserError(err) || errors.Is(err, errForm) {
		vm.Alert = err.Error()
		s.render(w, r, limitStatus(w, r, err, http.StatusUnprocessableEntity), propFormView(vm))
		return
	}
	if errors.Is(err, md.ErrUnavailable) { // el formulario vuelve con lo escrito
		vm.Alert = err.Error()
		s.render(w, r, http.StatusServiceUnavailable, propFormView(vm))
		return
	}
	var busy *tope.MemoryError
	if errors.As(err, &busy) { // sin sitio en memoria: también vuelve con lo escrito
		busy.SetHeader(w.Header())
		vm.Alert = busy.UserMessage()
		s.render(w, r, busy.Status(), propFormView(vm))
		return
	}
	var need *proposals.ErrNeedsUpdate
	if errors.As(err, &need) {
		vm.Alert = err.Error()
		s.render(w, r, http.StatusUnprocessableEntity, propFormView(vm))
		return
	}
	if jigd.IsNotFound(err) {
		vm.Alert = "Una de las rutas no existe en el tronco."
		s.render(w, r, http.StatusUnprocessableEntity, propFormView(vm))
		return
	}
	s.logErr(r, err)
	s.jigdFail(w, r, err)
}

var errForm = errors.New("formulario")

func (s *Server) propCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, &u, "propuestas", "Nueva propuesta", Crumb{Label: "Propuestas", Href: ref.Base() + "/propuestas"}, Crumb{Label: "Nueva"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := PropFormVM{Page: pg}
	s.propForm(ctx, ref, &u, &vm)
	s.propFormGuide(ctx, ref, &u, &vm)
	in, err := s.inputFromForm(ctx, r, ref, &u, &vm)
	if r.PostFormValue("usar_plantilla") != "" {
		// Solo vuelve a pintar el formulario con lo escrito: no propone nada, así que un campo a medias no importa.
		if !s.can(ctx, &u, authz.ProjectPropose, ref) {
			s.deny(w, r, ref)
			return
		}
		vm.useTemplate(r.PostFormValue("plantilla"))
		s.render(w, r, http.StatusOK, propFormView(vm))
		return
	}
	vm.TemplateSlug = r.PostFormValue("plantilla")
	if err != nil {
		s.formFail(w, r, vm, &proposals.Error{Msg: err.Error()})
		return
	}
	pr, err := s.props.Create(ctx, ref.Project, u, in)
	if err != nil {
		s.formFail(w, r, vm, err)
		return
	}
	if pr.Draft {
		s.setFlash(w, "prop-borrador")
	} else {
		s.setFlash(w, "prop-creada")
	}
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// ---------- página de una propuesta ----------

// PropVM es la página de una propuesta. CV lleva lo que comparten los paneles de conversación con la página de un cambio.
type PropVM struct {
	Welcome  *Welcome            // a quien la abrió, si es lo primero que hace en el proyecto
	Analysis string              // marcas de análisis de «Archivos» (analisis_propuesta.go); vacía si no hay o no se pueden ver
	Mine     string              // qué archivos de «Archivos» son de quien mira (mios.go)
	Follow   proposals.Following // lo que quien mira tiene con la propuesta (panel «Avisos»)
	Cierres  []issues.Cierre     // los `fixes` del texto, para quien puede unir
	CV       ChangeVM
	P        proposals.Proposal
	Tab      string
	Changes  []proposals.Change
	Revs     []proposals.Revision
	Checks   []proposals.Check
	Falta    proposals.ToMerge // lo que falta para unir (solo abiertas, en «resumen»)
	Alert    string
	Tip      uint64
	Origin   *PropOrigin // nil: no es entre proyectos
	Proyecto string      // dirección del proyecto, para enlazar sus cambios
	// Choques son los archivos por los que no se hizo lo que se acaba de pedir (unir o poner al día).
	Choques  []proposals.Clash
	SignedIn bool

	IsAuthor, CanMerge, CanClose, CanReopen, CanUpdate, CanApprove bool
	CanReady, CanDraft                                             bool         // marcarla lista para revisión / devolverla a borrador
	CanSpam                                                        bool         // cerrarla como spam: quien mantiene, y no es suya
	ReopenWhy                                                      string       // por qué quien la propuso no puede reabrirla
	SinProbar                                                      string       // por qué quien mira no puede aprobar las pruebas en una máquina ajena
	MergeWhy                                                       string       // por qué no se puede unir ahora
	Seen                                                           int          // la última versión cuyo diff se pintó en este navegador (0: ninguna)
	Desde                                                          *PropDesde   // cambió desde su revisión (desde.go)
	Compara                                                        *PropCompara // Archivos con solo lo que cambió desde ?desde=
	CanRebase                                                      bool         // el tronco avanzó desde su base
	Cadena                                                         proposals.Chain
	Moved                                                          *PropMoved // el original avanzó y choca: traerlo (nil: no se ofrece)
	// «Unir cuando pase»: Auto, está pedido (AutoBy, por quién; "" a quien no es miembro); AutoOffer, se puede pedir.
	Auto, AutoOffer, AutoCancel bool
	AutoBy                      string
	// Sus troncos de versión (propuestas_llevar.go); nil: no hay nada que enseñar.
	Backports   *llevar.BackportView
	CanBackport bool
	// Los veredictos (propuestas_veredictos.go). NoAuto: no dejan pedir la unión sola; PorRevision: MergeWhy es por ellos.
	Rev                 PropRevision
	NoAuto, PorRevision bool
	PideMotivo          []string // quienes pidieron cambios y «Unir» a mano pasa por encima con un motivo
	ActAs               *ActAsNotice
	Withdraw            string  // la aprobación que quien mira puede retirar (no se pinta)
	Salida              *Salida // unida: en qué versión y entornos está ya su cambio
	RevertHref          string  // unida: la página para revertir su cambio; vacío para quien no puede
	CanUndo             bool    // unida: se puede abrir otra propuesta que la deshaga
	// A quién se le pidió revisar; solo se carga para miembros, quien la propuso y a quien se le pidió.
	Reviewers []proposals.ReviewRequest
	CanAsk    bool
	// Owners son los responsables de CODEOWNERS a quien aún se le puede pedir (solo con CanAsk).
	Owners []proposals.SuggestedOwner
	// Authors son, además, quienes escribieron lo que cambia (solo con CanAsk).
	Authors []proposals.SuggestedAuthor
	Me      uuid.UUID
	// Overlaps son las otras abiertas que tocan los mismos archivos (proposals/coincidencias.go).
	Overlaps []proposals.Overlap
	// Responsables, como en un issue; People solo para quien puede asignar.
	Assignees []issues.Assignee
	People    []issues.Candidate
	// Estados de quienes salen en «Asignados» y «Revisión pedida», lo que quien mira puede ver.
	Estados   map[string]StatusVM
	CanAssign bool
	// Su hito; Milestones (los abiertos) solo para quien puede cambiarlo.
	Milestone  *issues.MilestoneRef
	Milestones []issues.Milestone
	// «Depende de #N» (propuesta_depende.go).
	Deps      proposals.Dependencies
	CanDepend bool
	// CanLandDeps: puede unir, así que puede quitar también las dependencias protegidas.
	CanLandDeps bool

	// AnalysisDigest resume los informes de la versión (analisis_propuesta.go); nil si no hay o no se pueden ver.
	AnalysisDigest *analysis.ProposalDigest
	// Tests son las pruebas enviadas sobre la versión (resultados_pruebas.go); nil si no hay o no se pueden ver.
	Tests *TestsVM
}

func (vm PropVM) Base() string { return vm.CV.Base }

// purged dice si de la versión actual solo queda la lista: la copia se borró (proposals.PurgeEntered).
func (vm PropVM) purged() bool {
	return slices.ContainsFunc(vm.Changes, func(c proposals.Change) bool { return c.Purged })
}

func (s *Server) propNumber(r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("n"))
	return n, err == nil && n > 0
}

func (s *Server) propLoad(w http.ResponseWriter, r *http.Request, ref ProjectRef) (proposals.Proposal, bool) {
	n, ok := s.propNumber(r)
	if !ok {
		s.notFound(w, r)
		return proposals.Proposal{}, false
	}
	pr, err := s.props.Get(r.Context(), ref.Project, n)
	if err != nil {
		if errors.Is(err, proposals.ErrNotFound) {
			s.notFound(w, r)
		} else {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la propuesta", err.Error())
		}
		return pr, false
	}
	return pr, true
}

func propSubject(s *Server, ctx context.Context, ref ProjectRef, n int) conv.Subject {
	return proposals.Subject(convProject(ref), n)
}

// loadPropConv arma la conversación y las etiquetas de una propuesta para quien mira.
func (s *Server) loadPropConv(ctx context.Context, ref ProjectRef, u *store.User, pr proposals.Proposal, req conv.PageRequest) (ChangeConv, error) {
	var out ChangeConv
	sub := propSubject(s, ctx, ref, pr.Number)
	out.CanComment = s.can(ctx, u, authz.ProjectComment, ref)
	out.CanWrite = s.can(ctx, u, authz.ProjectLand, ref)
	out.CanSettings = s.can(ctx, u, authz.ProjectSettings, ref)
	out.Emojis = conv.Emojis
	cv, err := s.conv.LoadPage(ctx, sub, s.propViewer(ctx, ref, u, pr), req)
	if err != nil {
		return out, err
	}
	out.Conv = cv
	out.Relaciones = s.relaciones(ctx, ref, u, sub, cv, &pr.Author.ID)
	if cv.Lock != nil && !cv.Moderator { // hilo bloqueado: sin respuestas ni reacciones nuevas para quien no modera
		out.CanComment = false
	}
	if u != nil { // título y descripción (proposals.Moderated); comentar lo decide el bloqueo de arriba
		switch err := s.props.Moderated(ctx, sub, reopenActor(ctx, u), true); {
		case errors.Is(err, conv.ErrLocked):
			out.Conv.Description.CanEdit = false
		case err == nil:
			out.CanDescribe = s.canEditProp(ctx, ref, *u, pr)
			if !out.CanDescribe { // haberla editado el último no la hace suya (canEditComment)
				out.Conv.Description.CanEdit = false
			}
		default:
			return out, err
		}
	}
	all, err := s.labels.Effective(ctx, convProject(ref))
	if err != nil {
		return out, err
	}
	key := strconv.Itoa(pr.Number)
	applied, err := s.labels.ForSubjects(ctx, convProject(ref), "proposal", []string{key})
	if err != nil {
		return out, err
	}
	out.Labels = applied[key]
	have := map[uuid.UUID]bool{}
	for _, l := range out.Labels {
		have[l.ID] = true
	}
	for _, l := range all {
		if !have[l.ID] {
			out.Available = append(out.Available, l)
		}
	}
	out.Links, err = s.conv.Links(ctx, sub)
	s.titleLinks(ctx, ref.Project.ID, out.Links)
	return out, err
}

func (s *Server) propPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, pr proposals.Proposal, tab, alert string, status int, changes ...func(*PropVM)) {
	r = r.WithContext(conAutorDePropuesta(r.Context(), pr.Author.ID))
	ctx := r.Context()
	crumbs := []Crumb{{Label: "Propuestas", Href: ref.Base() + "/propuestas"}, {Label: "#" + strconv.Itoa(pr.Number)}}
	pg, err := s.dbPage(ctx, ref, u, "propuestas", "#"+strconv.Itoa(pr.Number)+" "+pr.Title, crumbs...)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	x, err := s.loadPropConv(ctx, ref, u, pr, convRequest(r))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la conversación", err.Error())
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	var tip uint64 // cero: el código no se puede leer ahora
	if pg.Status != nil {
		tip = pg.Status.Tip
	}
	vm := PropVM{P: pr, Tab: tab, Alert: alert, Tip: tip, Proyecto: ref.Base()}
	vm.CV = ChangeVM{Page: pg, Tab: "resumen", Base: ref.Base() + "/propuestas/" + strconv.Itoa(pr.Number), X: x}
	vm.CV.Autolinks = s.conv.Autolinks(ctx, ref.Project.ID)
	vm.SignedIn = u != nil
	if tab != "archivos" && tab != "versiones" {
		vm.AnalysisDigest = s.analysisDigest(ctx, ref, u, pr)
		vm.Tests = s.proposalTests(ctx, ref, u, pr)
	}
	if tab == "archivos" {
		vm.Analysis = s.analysisProposalHref(ctx, ref, u, pr)
		if href := s.mineHref(u, vm.CV.Base); href != "" {
			vm.Mine = href + "?v=" + strconv.Itoa(pr.Rev)
		}
	}
	if pr.State == proposals.StateMerged && pr.Trunk == trunks.Principal && pr.MergedTx > 0 {
		vm.Salida = s.salidaDe(ctx, ref, u, pr.MergedTx)
		vm.RevertHref = s.revertHref(r, ref, u, pr.MergedTx)
		vm.CanUndo = u != nil && !ref.Project.ArchivedAt.Valid && s.can(ctx, u, authz.ProjectPropose, ref)
	}
	vm.IsAuthor = u != nil && pr.Author.ID == u.ID
	if vm.IsAuthor && tab != "archivos" && tab != "versiones" {
		sub := proposals.Subject(convProject(ref), pr.Number)
		vm.Welcome = s.welcomeFor(ctx, ref, u, sub.Kind, sub.Key, true)
	}
	if tab != "archivos" && tab != "versiones" {
		vm.CV.AgentSummary = s.summaryVM(ctx, ref, u, proposals.Subject(convProject(ref), pr.Number), vm.CV.Base, x.Conv)
		vm.CV.Unseen = s.visit(ctx, u, proposals.Subject(convProject(ref), pr.Number), &vm.CV.X.Conv)
		s.pinned(ctx, ref, u, proposals.Subject(convProject(ref), pr.Number), &vm.CV, vm.CV.Base)
		vm.CV.Participants = s.participants(ctx, proposals.Subject(convProject(ref), pr.Number))
		vm.CV.Reminder = s.reminderVM(ctx, ref, u, proposals.Subject(convProject(ref), pr.Number), vm.CV.Base)
	}
	open := pr.State == proposals.StateOpen
	waiting := pr.PendingApproval != ""
	if open && waiting {
		vm.Withdraw = s.canWithdraw(ctx, ref.Project, u, pr.PendingApproval)
	}
	member := s.isMember(ctx, ref.Project, u)
	vm.P.PendingApproval = authz.MembersOnly(member, vm.P.PendingApproval)
	if err := s.loadAssignees(ctx, ref, u, &vm); err != nil {
		s.logErr(r, err)
	}
	if err := s.loadPropMilestone(ctx, ref, &vm); err != nil {
		s.logErr(r, err)
	}
	if u != nil {
		vm.Me = u.ID
		vm.CanAsk = s.mayAskReview(r, ref, *u, pr)
		if err := s.loadReviewers(ctx, ref, u, &vm, member); err != nil {
			s.logErr(r, err)
		}
		if vm.Follow, err = s.props.FollowState(ctx, ref.Project, pr.Number, u.ID); err != nil {
			s.logErr(r, err)
		}
	}
	vm.CanMerge = open && x.CanWrite && !waiting && pg.Status != nil
	if vm.CanMerge && u != nil { // no se ofrece lo que la revisión exigida negaría
		veto, err := s.props.ReviewVeto(ctx, ref.Project, *u, pr)
		if err != nil {
			s.logErr(r, err)
		}
		vm.CanMerge = err == nil && veto == ""
	}
	if vm.CanMerge && u != nil {
		text, err := s.props.MergeText(ctx, ref.Project, pr)
		if err == nil {
			vm.Cierres, err = s.issues.Cierres(ctx, convProject(ref), *u, text)
		}
		if err != nil {
			s.logErr(r, err)
		}
	}
	own := u != nil && s.props.ActsForAuthor(ctx, u.ID, pr)                             // quien propuso, o responde por el agente
	vm.CanClose = open && (!waiting && (x.CanWrite || own) || own && vm.Withdraw != "") // cerrar lo que espera lo retira
	vm.CanSpam = open && !waiting && !own && s.canModerate(ctx, u, ref)
	if u != nil && pr.State == proposals.StateClosed {
		re, err := s.props.Reopening(ctx, ref.Project, reopenActor(ctx, u), pr)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la propuesta", err.Error())
			return
		}
		vm.CanReopen = re.Allowed
		if !re.Allowed && own {
			vm.ReopenWhy = re.Why
		}
	}
	vm.CanUpdate = open && !waiting && (x.CanWrite || vm.IsAuthor)
	vm.CanDepend = open && !waiting && (x.CanWrite || own)
	vm.CanLandDeps = x.CanWrite
	if err := s.loadPropDependencies(ctx, pr, &vm); err != nil {
		s.logErr(r, err)
	}
	vm.CanReady = open && pr.Draft && (x.CanWrite || vm.IsAuthor)
	vm.CanDraft = open && !pr.Draft && !waiting && (x.CanWrite || vm.IsAuthor)
	if open && pr.Draft {
		vm.MergeWhy = "Es un borrador: " + pr.Author.Handle + " tiene que marcarla lista para revisión antes de unirla."
	}
	if vm.Cadena, err = s.props.Chain(ctx, ref.Project, pr); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la propuesta", err.Error())
		return
	}
	if vm.Cadena.Waiting && vm.MergeWhy == "" {
		vm.MergeWhy = vm.Cadena.Status
	}
	if unmet := vm.Deps.Unmet(); open && len(unmet) > 0 && vm.MergeWhy == "" {
		vm.MergeWhy = dependencyWhy(unmet)
	}
	if vm.Overlaps, _, err = s.props.Overlaps(ctx, pr); err != nil { // es un aviso: sin él la página sale igual
		slog.Warn("propuesta: coincidencias", "proyecto", ref.Project.Slug, "propuesta", pr.Number, "error", err)
		vm.Overlaps = nil
	}
	vm.CanRebase = vm.CanUpdate && (pr.BaseTx < tip || vm.Cadena.Stale)
	needsRun := (x.CanWrite || vm.IsAuthor) && s.props.NeedsRunApproval(ctx, ref.Project, pr)
	vm.CanApprove = x.CanWrite && needsRun
	if needsRun {
		vm.SinProbar = s.propRunnerVeto(ctx, ref.Project, u, x.CanWrite)
	}
	vm.Seen = seenVersion(r, u)
	if alert == proposals.ActAsMessage {
		vm.ActAs, vm.Alert = s.actAsNotice(ctx, u), ""
	}
	vm.Origin = propOriginOf(pr, s.propSources(ctx, r, u, pr))
	s.propOriginRev(ctx, r, pr, vm.Origin)
	if vm.Changes, err = s.props.Files(ctx, pr, 0); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los cambios", err.Error())
		return
	}
	s.propDesdeVM(r, ref, u, &vm)
	switch tab {
	case "versiones":
		vm.Revs, _ = s.props.Revisions(ctx, pr)
	case "resumen":
		// Sin memoria para comprobar no se pinta la página a medias: «Unir» saldría sin saber si entra.
		var busy *tope.MemoryError
		if vm.Checks, err = s.props.Checks(ctx, ref.Project, pr); errors.As(err, &busy) {
			s.jigdFail(w, r, err)
			return
		}
		vm.Checks = proposals.ForViewer(vm.Checks, pr, member)
		vm.Moved = s.propMoved(ctx, ref, u, pr, vm.Checks)
		if open && u != nil {
			paths := make([]string, 0, len(vm.Changes))
			for _, c := range vm.Changes {
				paths = append(paths, c.Path)
				if c.OldPath != "" && c.OldPath != c.Path { // la historia está con el nombre de antes
					paths = append(paths, c.OldPath)
				}
			}
			vm.CV.Missing = s.missingFrom(ctx, ref.Project, tip, paths, codeLinks{Base: ref.Base(), Tx: tip, AtTip: true})
		}
		if open {
			if vm.Falta, err = s.props.ToMerge(ctx, ref.Project, pr, s.propAsker(ctx, ref, u, member, x.CanWrite), vm.Checks); err != nil {
				s.logErr(r, err)
				vm.Falta = proposals.ToMerge{} // a medias no se enseña
			}
		}
		// El porqué entero va una sola vez, junto a «Unir»; en la comprobación, lo corto.
		for i, c := range vm.Checks {
			switch c.Detail {
			case proposals.ActAsMessage:
				vm.Checks[i].Detail = "No se pudo probar antes de unir: a la instalación le falta un permiso de jig."
			}
		}
		// Se dice al abrir la propuesta, no después de pulsar: sin `act_as` aquí no se puede unir.
		if open && (vm.CanMerge || vm.IsAuthor) && !s.props.DelegatesAuthor(ctx, ref.Project) {
			vm.ActAs, vm.CanApprove = s.actAsNotice(ctx, u), false
			vm.MergeWhy = "En esta instalación no se puede unir: falta un permiso de jig (act_as)."
		}
	}
	if open && vm.MergeWhy == "" {
		for _, c := range vm.Checks {
			if c.Name == "aplica" && c.State == "fail" {
				vm.MergeWhy = "Ya no entra limpia sobre la punta: hay que subir una versión nueva."
				vm.CanRebase = vm.CanRebase && vm.Cadena.Stale // poner al día solo sirve cuando todo entra limpio, salvo que la de abajo cambiara
			}
		}
	}
	if err := s.propReviewVM(ctx, ref, u, &vm, member); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la revisión", err.Error())
		return
	}
	if open && vm.MergeWhy == "" {
		if why := vm.Rev.State.Missing(false); why != "" {
			vm.MergeWhy, vm.PorRevision = why, true
		} else {
			vm.PideMotivo = vm.Rev.State.Blocking // no frenan «Unir» a mano, pero hay que decir por qué
		}
	}
	if tab == "resumen" {
		s.autoMergeVM(ctx, ref.Project, u, &vm, member)
		s.backportVM(ctx, ref, u, &vm, member)
	}
	if vm.CV.TitlesHref, err = s.propTitlesHref(ctx, r, ref, u, pr.Number, x.Conv.Entries); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la propuesta", err.Error())
		return
	}
	for _, change := range changes {
		change(&vm)
	}
	s.render(w, r, status, propPageView(vm))
}

// propAsker es quien pide la lista de lo que falta, con los mismos permisos que se usan para unir.
func (s *Server) propAsker(ctx context.Context, ref ProjectRef, u *store.User, member, canLand bool) proposals.Asker {
	who := proposals.Asker{Member: member}
	if u == nil {
		return who
	}
	who.User, who.CanLand = *u, canLand
	if canLand && s.exch != nil {
		if v := s.exch.PuedeEntrar(ctx, actorOf(u), ref.Project); v != nil {
			who.Gate = v.Motivo
		}
	}
	return who
}

// propClashes enseña la página con los archivos por los que no se unió o no se puso al día, y qué hacer.
func (s *Server) propClashes(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, pr proposals.Proposal, what string, need *proposals.ErrNeedsUpdate) {
	alert := fmt.Sprintf("%s: la propuesta ya no entra limpia sobre @%d. No se guardó nada. %s", what, need.Tip, proposals.NextStep)
	s.propPage(w, r, ref, &u, pr, "resumen", alert, statusRejected, func(vm *PropVM) { vm.Choques = need.Clashes })
}

func (s *Server) propSummary(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if pr, ok := s.propLoad(w, r, ref); ok {
		s.propPage(w, r, ref, u, pr, "resumen", "", http.StatusOK)
	}
}

func (s *Server) propFiles(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if pr, ok := s.propLoad(w, r, ref); ok {
		s.propPage(w, r, ref, u, pr, "archivos", "", http.StatusOK)
	}
}

func (s *Server) propVersions(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if pr, ok := s.propLoad(w, r, ref); ok {
		s.propPage(w, r, ref, u, pr, "versiones", "", http.StatusOK)
	}
}

// propDiffJSON entrega el diff de la versión actual con el contrato de la isla del diff.
func (s *Server) propDiffJSON(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok || s.colourOff(w, r) {
		return
	}
	if r.URL.Query().Get("desde") != "" { // solo lo que cambió desde esa versión (desde.go)
		s.propCompareJSON(w, r, ref, u, pr)
		return
	}
	if r.URL.Query().Get("imagen") != "" { // antes y después (comparar_imagenes.go)
		s.propImageJSON(w, r, ref, u, pr)
		return
	}
	if r.URL.Query().Get("entero") != "" { // el archivo como queda (entero.go)
		s.propWholeFile(w, r, ref, u, pr)
		return
	}
	if r.URL.Query().Get("celdas") != "" { // por celdas (comparar_celdas.go)
		s.propCellsJSON(w, r, ref, u, pr)
		return
	}
	ctx, release, err := s.props.ReserveView(r.Context(), pr) // antes de leer nada guardado, también de un solo archivo
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	// De lo borrado (proposals.PurgeEntered) la isla pide cada archivo al elegirlo.
	if path := r.URL.Query().Get("archivo"); path != "" {
		c, found, err := s.props.File(ctx, ref.Project, pr, path, u != nil)
		switch {
		case err != nil:
			s.jigdFail(w, r, err)
		case !found:
			s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "La versión no toca ese archivo."})
		case wantsColour(r):
			s.writeBuiltJSON(ctx, w, map[string][]string{"hl": s.diffColour(ctx, path, c.OldPath, c.Diff)})
		default:
			s.writeBuiltJSON(ctx, w, map[string]any{"files": []islandFile{propIslandFile(c)}})
		}
		return
	}
	cs, err := s.props.Changes(ctx, pr, 0)
	if err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, "No pudimos leer los cambios de la propuesta.", err)})
		return
	}
	type label struct {
		Kind   string `json:"kind"`
		Motive string `json:"motive"`
		Rango  string `json:"rango"`
	}
	out := struct {
		Files   []islandFile `json:"files"`
		Added   int          `json:"added"`
		Removed int          `json:"removed"`
		Label   label        `json:"label"`
		Version int          `json:"version"`
		Visto   string       `json:"visto,omitempty"` // a dónde dice la isla que pintó esta versión (version_vista.go)
	}{Files: []islandFile{}, Version: pr.Rev, Label: label{Kind: "proposal", Motive: pr.Title, Rango: "propuesta #" + strconv.Itoa(pr.Number) + " · versión " + strconv.Itoa(pr.Rev)}}
	if u != nil {
		out.Visto = ref.Base() + "/propuestas/" + strconv.Itoa(pr.Number) + "/visto"
	}
	for _, c := range cs {
		f := propIslandFile(c)
		if u != nil && !c.Purged { // la base se lee de jig, y eso pide sesión
			f.Cells = cellsKind(c.Path)
			f.Image = isImageName(c.Path)
		}
		if c.Rebuildable() { // sin sesión no se lee de jig
			if u != nil {
				f.Pending = true
			} else {
				f.Gone, f.Note = true, proposals.PurgedNote(pr.MergedTx)
			}
		}
		out.Added += c.Added
		out.Removed += c.Removed
		out.Files = append(out.Files, f)
	}
	s.writeBuiltJSON(ctx, w, out)
}

// writeBuiltJSON es writeJSON para una respuesta grande: la codifica, deja apartado solo lo que ocupa y la envía. Así quien lea
// despacio no retiene lo de armarla.
func (s *Server) writeBuiltJSON(ctx context.Context, w http.ResponseWriter, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, "No pudimos leer los cambios de la propuesta.", err)})
		return
	}
	body = append(body, '\n')
	tope.Heavy.Yield(ctx, int64(cap(body))) // lo que ocupa de verdad, no solo lo escrito
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// propIslandFile es un archivo de la propuesta con el contrato de la isla del diff.
func propIslandFile(c proposals.Change) islandFile {
	f := islandFile{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Added: c.Added, Removed: c.Removed, Diff: c.Diff, Binary: c.Binary, Hash: proposals.FileHash(c), Generated: isGenerated(c.Path)}
	if c.Binary {
		f.Note = "archivo binario"
	}
	if c.NotCompared() {
		f.Truncated, f.Note = true, proposals.NotComparedNote
	}
	if c.ModeOnly() {
		f.Note = proposals.ModeNote(c.Executable)
	}
	if c.Missing != "" {
		f.Gone, f.Note = true, c.Missing
	}
	if c.Shifted {
		f.Aviso = proposals.ShiftedNote
	}
	return f
}

// ---------- conversación ----------

func (s *Server) propCommentsJSON(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	n, ok := s.propNumber(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	threads, next, _, err := s.conv.LinePage(ctx, propSubject(s, ctx, ref, n), s.propViewer(ctx, ref, u, pr), lineCursor(r))
	if errors.Is(err, conv.ErrBadCursor) {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "La lista cambió: recarga la página."})
		return
	}
	if err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, "No pudimos leer los comentarios.", err)})
		return
	}
	out := struct {
		Threads    []jsonThread   `json:"threads"`
		CanComment bool           `json:"canComment"`
		LoggedIn   bool           `json:"loggedIn"`
		Emojis     []jsonReaction `json:"emojis"`
		// Como en changeComments.
		Next         *uuid.UUID `json:"next,omitempty"`
		Conversation string     `json:"conversation"`
		Batch        bool       `json:"batch"` // admite «Empezar revisión» (lote.go)
	}{Threads: []jsonThread{}, CanComment: s.can(ctx, u, authz.ProjectComment, ref), LoggedIn: u != nil,
		Next: next, Conversation: ref.Base() + "/propuestas/" + strconv.Itoa(n), Batch: u != nil}
	de := s.responsables(conAutorDePropuesta(ctx, pr.Author.ID), u)
	for _, t := range s.propLines(ctx, ref, pr, threads) {
		out.Threads = append(out.Threads, s.conResponsablesJSON(ctx, de, toJSONThread(t, ref.Base())))
	}
	s.conRelacionesJSON(ctx, ref, u, propSubject(s, ctx, ref, n), out.Threads)
	for _, e := range conv.Emojis {
		out.Emojis = append(out.Emojis, jsonReaction{Key: e.Key, Glyph: e.Glyph, Label: e.Label})
	}
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) propComment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	ctx := r.Context()
	in := s.parseComment(r)
	ci := conv.CommentInput{Body: in.Body, Pending: in.Pending}
	if ci.Pending {
		quiet(r) // un pendiente no avisa a nadie: tampoco a la página en vivo de los demás
	}
	if in.Thread != "" {
		id, err := uuid.Parse(in.Thread)
		if err != nil {
			s.commentFail(w, r, ref, conv.ErrBadThread)
			return
		}
		ci.ThreadID = &id
	} else if in.Cell != 0 { // sobre una celda o una fila (proposals.CellAnchor)
		if in.Line != 0 || in.Start != 0 {
			s.commentFail(w, r, ref, conv.ErrBadCell)
			return
		}
		a, err := s.props.CellAnchor(ctx, ref.Project, pr, in.Path, in.Side, in.Cell)
		if err != nil {
			s.commentFail(w, r, ref, err)
			return
		}
		ci.Anchor = a
	} else if in.wholeFile() {
		// Sin pedirle nada a jig: para comentar el archivo basta con que esté en la versión actual.
		_, there, err := s.props.File(ctx, ref.Project, pr, in.Path, false)
		if err == nil && !there {
			err = conv.ErrNotInChange
		}
		if err != nil {
			s.commentFail(w, r, ref, err)
			return
		}
		ci.Anchor = conv.FileAnchor(uint64(pr.Rev), in.Path)
	} else if in.Path != "" {
		diff, there, err := s.props.FileDiff(ctx, ref.Project, pr, in.Path)
		if err != nil {
			s.commentFail(w, r, ref, err)
			return
		}
		var lines []conv.CtxLine
		err = conv.ErrBadAnchor
		if there {
			lines, err = conv.RangeFromDiff(diff, in.Side, in.Start, in.Line, 3)
		}
		if err != nil {
			s.commentFail(w, r, ref, err)
			return
		}
		ci.Anchor = &conv.Anchor{Tx: uint64(pr.Rev), Path: in.Path, Side: in.Side, Start: in.Start, Line: in.Line, Ctx: lines}
	}
	c, err := s.conv.AddComment(ctx, propSubject(s, ctx, ref, pr.Number), convActor(u), ci)
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	if !ci.Pending {
		s.props.NotifyComment(ctx, ref.Project, pr, u, c)
	}
	if wantsJSON(r) {
		s.writeThread(w, http.StatusCreated, s.propThreadJSON(ctx, ref, pr, &u, rootOf(c)))
		return
	}
	s.done(w, r, ref, "", "c-"+c.ID.String())
}

func (s *Server) propThreadJSON(ctx context.Context, ref ProjectRef, pr proposals.Proposal, u *store.User, root uuid.UUID) any {
	th, err := s.conv.LoadThread(ctx, propSubject(s, ctx, ref, pr.Number), s.propViewer(ctx, ref, u, pr), root)
	if err != nil {
		return unreadThread(ctx, err)
	}
	if th != nil && th.Root.Anchor != nil {
		for _, t := range s.propLines(ctx, ref, pr, []conv.Thread{*th}) {
			j := s.conResponsablesJSON(ctx, s.responsables(conAutorDePropuesta(ctx, pr.Author.ID), u), toJSONThread(t, ref.Base()))
			s.conRelacionesJSON(ctx, ref, u, propSubject(s, ctx, ref, pr.Number), []jsonThread{j})
			return j
		}
	}
	return map[string]string{"gone": root.String()}
}

// propLines sitúa los hilos por línea en el diff de la versión actual: uno escrito sobre otra versión va donde esté ahora su
// línea y, si ya no está, sale marcado como de una versión anterior (Outdated), aparte de las líneas. Si el diff no se puede leer sin
// pedírselo a jig, se deja donde estaba. El de un archivo entero no tiene línea que recolocar.
func (s *Server) propLines(ctx context.Context, ref ProjectRef, pr proposals.Proposal, lines []conv.Thread) []conv.Thread {
	diffs := map[string]string{}
	var out []conv.Thread
	for _, t := range lines {
		// Una celda no se recoloca por sus líneas: sobre otra versión, el hilo sale aparte con lo que comentaba.
		if a := t.Root.Anchor; a != nil && a.Cell() > 0 {
			t.Outdated = a.Tx != uint64(pr.Rev)
		} else if a != nil && !a.WholeFile() && a.Tx != uint64(pr.Rev) {
			diff, seen := diffs[a.Path]
			if !seen {
				if c, _, err := s.props.File(ctx, ref.Project, pr, a.Path, false); err == nil {
					diff = c.Diff
				}
				diffs[a.Path] = diff
			}
			if diff != "" {
				line, ok := conv.Relocate(diff, a)
				if !ok {
					t.Outdated = true
				} else {
					moved := *a
					moved.Line = line
					if moved.Start > 0 { // el rango se mueve entero: Relocate exige que siga igual y seguido
						moved.Start = line - (a.Line - a.Start)
					}
					t.Root.Anchor = &moved
				}
			}
		}
		out = append(out, t)
	}
	return out
}

// canEditProp dice si quien actúa es el autor o puede hacer land.
func (s *Server) canEditProp(ctx context.Context, ref ProjectRef, u store.User, pr proposals.Proposal) bool {
	return pr.Author.ID == u.ID || s.can(ctx, &u, authz.ProjectLand, ref)
}

func (s *Server) propDescription(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canEditProp(r.Context(), ref, u, pr) {
		s.deny(w, r, ref)
		return
	}
	body := r.FormValue("body")
	if _, err := s.props.Rewrite(descriptionBase(r), ref.Project, u, pr.Number, nil, &body); err != nil {
		if !s.staleDescription(w, r, err) {
			s.commentFail(w, r, ref, err)
		}
		return
	}
	s.done(w, r, ref, "descrito", "descripcion")
}

func (s *Server) propTitle(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canEditProp(r.Context(), ref, u, pr) {
		s.deny(w, r, ref)
		return
	}
	title := r.FormValue("titulo")
	if _, err := s.props.Rewrite(r.Context(), ref.Project, u, pr.Number, &title, nil); err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	s.done(w, r, ref, "prop-titulo", "")
}

func (s *Server) propReact(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	ctx := r.Context()
	id, err := s.conv.EnsureDescriptionID(ctx, propSubject(s, ctx, ref, pr.Number))
	if err == nil {
		_, err = s.conv.ToggleReaction(ctx, id, u.ID, r.FormValue("emoji"))
	}
	if err != nil {
		s.commentFail(w, r, ref, err)
		return
	}
	s.done(w, r, ref, "", "descripcion")
}

func (s *Server) propLabel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.FormValue("etiqueta"))
	if err != nil {
		s.done(w, r, ref, "etiqueta", "etiquetas")
		return
	}
	sub := propSubject(s, r.Context(), ref, pr.Number)
	if r.FormValue("accion") == "quitar" {
		_, err = s.labels.Remove(r.Context(), sub, id, convActor(u))
	} else {
		_, err = s.labels.Apply(r.Context(), sub, id, convActor(u))
	}
	if s.overLimit(w, r, err) {
		return
	}
	code := ""
	if err != nil {
		code = flashFor(err)
	}
	s.done(w, r, ref, code, "etiquetas")
}

func (s *Server) propLink(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	sub := propSubject(s, r.Context(), ref, pr.Number)
	var err error
	if id, perr := strconv.ParseInt(r.FormValue("quitar"), 10, 64); perr == nil {
		err = s.conv.RemoveLink(r.Context(), sub, convActor(u), id)
	} else {
		err = s.conv.AddLink(r.Context(), sub, convActor(u), r.FormValue("rel"), r.FormValue("destino"))
	}
	if s.overLimit(w, r, err) {
		return
	}
	code := ""
	if err != nil {
		code = flashFor(err)
	}
	s.done(w, r, ref, code, "enlaces")
}

// ---------- acciones ----------

// statusRejected es el de una acción que no se hizo y vuelve con la página y el porqué. Los formularios van por htmx, que solo
// pinta las respuestas 2xx y 422 (web/src/js/htmx.js): con un 409 la persona no llegaba a leer el motivo.
const statusRejected = http.StatusUnprocessableEntity

// propActionFail enseña por qué no se cerró, reabrió o marcó una propuesta.
func (s *Server) propActionFail(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, pr proposals.Proposal, err error) {
	if proposals.IsUserError(err) {
		s.propPage(w, r, ref, &u, pr, "resumen", err.Error(), limitStatus(w, r, err, statusRejected))
		return
	}
	s.logErr(r, err)
	s.jigdFail(w, r, err)
}

func (s *Server) propMerge(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if seenVersion(r, &u) == 0 {
		s.propPage(w, r, ref, &u, pr, "archivos", notSeenMessage, statusRejected)
		return
	}
	// Solo cierra lo que quien une dejó marcado y puede cerrar; lo demás entra como mención.
	var cierres []issues.Cierre
	text, err := s.props.MergeText(r.Context(), ref.Project, pr)
	if err == nil {
		cierres, err = s.issues.Cierres(r.Context(), convProject(ref), u, text)
	}
	if err != nil {
		s.logErr(r, err)
		s.propPage(w, r, ref, &u, pr, "resumen", "No pudimos leer los issues que cerraría. No se unió: prueba otra vez.", statusRejected)
		return
	}
	version := reviewedVersion(r, &u) // lee el formulario: antes que sus casillas
	marcados := r.PostForm["cierra"]
	var confirmados []issues.Confirmado
	for _, c := range cierres {
		if c.May && slices.Contains(marcados, c.Ref()) {
			confirmados = append(confirmados, issues.Confirmado{Project: c.ProjectID, Number: c.Number})
		}
	}
	res, err := s.props.MergeSeen(proposals.WithOverride(audit.WithIP(r.Context(), clientIP(r)), r.FormValue("motivo")), ref.Project, ref.Base(), u, pr.Number, version, r.FormValue("titulo"), confirmados...)
	if err != nil {
		var need *proposals.ErrNeedsUpdate
		var moved *proposals.ErrVersionChanged
		var shut *jigd.ClosedGate
		switch {
		case errors.As(err, &shut):
			s.propPage(w, r, ref, &u, pr, "resumen", shut.Motivo, statusRejected)
		case errors.Is(err, proposals.ErrTitleChanged):
			if now, ok := s.propLoad(w, r, ref); ok {
				s.propPage(w, r, ref, &u, now, "resumen", err.Error(), statusRejected)
			}
		case errors.As(err, &moved):
			// Con la versión de ahora a la vista: es la que hay que revisar.
			if now, ok := s.propLoad(w, r, ref); ok {
				s.propPage(w, r, ref, &u, now, "archivos", err.Error(), statusRejected)
			}
		case errors.As(err, &need):
			s.propClashes(w, r, ref, u, pr, "No se unió", need)
		case proposals.IsUserError(err):
			s.propPage(w, r, ref, &u, pr, "resumen", err.Error(), limitStatus(w, r, err, statusRejected))
		case errors.As(err, new(*tope.MemoryError)):
			s.jigdFail(w, r, err)
		default:
			s.logErr(r, err)
			s.propPage(w, r, ref, &u, pr, "resumen", "jig no pudo unirla: "+jigd.Plain(err), statusRejected)
		}
		return
	}
	code := flashAlEntrar("prop-unida", res.SinCheck)
	if res.Pending {
		code = "prop-pendiente"
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// propReady marca una propuesta lista para revisión (ready) o la devuelve a borrador (!ready). Solo quien la subió o quien puede hacer land.
func (s *Server) propReady(ready bool) func(http.ResponseWriter, *http.Request, ProjectRef, store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
		pr, ok := s.propLoad(w, r, ref)
		if !ok {
			return
		}
		if !s.canEditProp(r.Context(), ref, u, pr) {
			s.deny(w, r, ref)
			return
		}
		code := "prop-lista"
		var err error
		if ready {
			err = s.props.MarkReady(r.Context(), ref.Project, u, pr.Number)
		} else {
			code = "prop-a-borrador"
			err = s.props.MarkDraft(r.Context(), ref.Project, u, pr.Number)
		}
		if err != nil {
			s.propActionFail(w, r, ref, u, pr, err)
			return
		}
		s.setFlash(w, code)
		http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
	}
}

func (s *Server) propClose(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	reason := s.props.CloseReasonFor(r.Context(), u.ID, pr)
	if reason != proposals.ReasonAuthor && !s.can(r.Context(), &u, authz.ProjectLand, ref) {
		s.deny(w, r, ref)
		return
	}
	if pr.PendingApproval != "" && reason == proposals.ReasonAuthor && !s.withdrawToClose(w, r, ref, u, pr) {
		return
	}
	if err := s.props.Close(r.Context(), ref.Project, u, pr.Number, reason, strings.TrimSpace(r.FormValue("nota"))); err != nil {
		s.propActionFail(w, r, ref, u, pr, err)
		return
	}
	s.setFlash(w, "prop-cerrada")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// propSpam cierra como spam una propuesta ajena: moderar es de personas.
func (s *Server) propSpam(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canModerate(r.Context(), &u, ref) {
		s.deny(w, r, ref)
		return
	}
	if err := s.props.CloseAsSpam(r.Context(), ref.Project, u, pr.Number, ""); err != nil {
		s.propActionFail(w, r, ref, u, pr, err)
		return
	}
	s.setFlash(w, "prop-spam")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// withdrawToClose retira la versión que espera una zona para que quien propuso pueda cerrar la propuesta. Si otra persona decidió
// antes, manda lo suyo; false es que ya respondió.
func (s *Server) withdrawToClose(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, pr proposals.Proposal) bool {
	svc := approvals.Service{Q: s.q, Authz: s.authz, JD: s.jd, OnDecided: s.approvalDecided}
	_, err := svc.Withdraw(r.Context(), reopenActor(r.Context(), &u), ref.Project, pr.PendingApproval, clientIP(r))
	late := errors.Is(err, approvals.ErrDecided) || errors.Is(err, approvals.ErrNotFound)
	switch {
	case errors.Is(err, approvals.ErrNotYours):
		s.fail(w, r, http.StatusForbidden, "No puedes cerrar esta propuesta mientras espera", capitalize(err.Error())+".")
		return false
	case err != nil && !late:
		s.jigdFail(w, r, err)
		return false
	}
	s.cache.drop("approvals:" + jigKey(ref.Project))
	s.propWatch(r.Context(), ref.Project, false)
	// Lo decidido antes puede haberla dejado abierta (rechazada): entonces se cierra igual.
	if now, err := s.props.Get(r.Context(), ref.Project, pr.Number); late && err == nil && (now.State != proposals.StateOpen || now.PendingApproval != "") {
		s.setFlash(w, "prop-tarde-cerrar")
		http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
		return false
	}
	return true
}

// reopenActor es quien pregunta por los permisos: el del token si la petición trae uno, si no la cuenta de la sesión.
func reopenActor(ctx context.Context, u *store.User) authz.Actor {
	if a, ok := ctxActor(ctx); ok {
		return a
	}
	return actorOf(u)
}

func (s *Server) propReopen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if err := s.props.Reopen(r.Context(), ref.Project, reopenActor(r.Context(), &u), pr.Number); err != nil {
		s.propActionFail(w, r, ref, u, pr, err)
		return
	}
	s.setFlash(w, "prop-reabierta")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// propRunnerVeto es lo que se dice de una propuesta de fuera cuando quien mira no puede mandarla a la máquina que prueba el
// proyecto. A quien no puede entrar cambios no se le dice de quién es.
func (s *Server) propRunnerVeto(ctx context.Context, p store.Project, u *store.User, canWrite bool) string {
	owners, err := s.props.RunnerOwners(ctx, p)
	if err != nil {
		slog.WarnContext(ctx, "propuestas: no se pudo leer de quién son las máquinas", "proyecto", p.Slug, "error", err)
		return ""
	}
	handle := ""
	if u != nil {
		handle = u.Handle
	}
	why := proposals.RunnerVeto(owners, handle)
	if why != "" && !canWrite {
		return "Sin probar: las pruebas de este proyecto corren en la máquina de una persona, y el código de alguien de fuera solo corre ahí si ella lo aprueba."
	}
	return why
}

func (s *Server) propApproveChecks(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if seenVersion(r, &u) == 0 {
		s.propPage(w, r, ref, &u, pr, "archivos", notSeenMessage, statusRejected)
		return
	}
	if err := s.props.ApproveChecks(r.Context(), ref.Project, u, pr.Number, reviewedVersion(r, &u)); err != nil {
		s.propActionFail(w, r, ref, u, pr, err)
		return
	}
	s.setFlash(w, "prop-pruebas")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// propUnstack quita de la cadena una propuesta cuya de abajo se cerró sin entrar.
func (s *Server) propUnstack(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canEditProp(r.Context(), ref, u, pr) {
		s.deny(w, r, ref)
		return
	}
	version, _ := strconv.Atoi(r.FormValue("version"))
	if _, err := s.props.Unstack(r.Context(), ref.Project, u, pr.Number, version); err != nil {
		var need *proposals.ErrNeedsUpdate
		if errors.As(err, &need) {
			s.propClashes(w, r, ref, u, pr, "No se quitó de la cadena", need)
			return
		}
		if proposals.IsUserError(err) {
			s.propPage(w, r, ref, &u, pr, "resumen", err.Error(), limitStatus(w, r, err, statusRejected))
			return
		}
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	s.setFlash(w, "prop-actualizada")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

func (s *Server) propRebase(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canEditProp(r.Context(), ref, u, pr) {
		s.deny(w, r, ref)
		return
	}
	version, _ := strconv.Atoi(r.FormValue("version"))
	if _, err := s.props.Rebase(r.Context(), ref.Project, u, pr.Number, version); err != nil {
		var need *proposals.ErrNeedsUpdate
		if errors.As(err, &need) {
			s.propClashes(w, r, ref, u, pr, "No se puso al día", need)
			return
		}
		if proposals.IsUserError(err) {
			s.propPage(w, r, ref, &u, pr, "resumen", err.Error(), limitStatus(w, r, err, statusRejected))
			return
		}
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	s.setFlash(w, "prop-actualizada")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

func (s *Server) propEditForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canEditProp(ctx, ref, *u, pr) || pr.State != proposals.StateOpen {
		s.deny(w, r, ref)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "propuestas", "Actualizar #"+strconv.Itoa(pr.Number), Crumb{Label: "Propuestas", Href: ref.Base() + "/propuestas"},
		Crumb{Label: "#" + strconv.Itoa(pr.Number), Href: ref.Base() + "/propuestas/" + strconv.Itoa(pr.Number)}, Crumb{Label: "Actualizar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := PropFormVM{Page: pg, Update: &pr, Title: pr.Title, TitleSeen: pr.Title, Mode: "archivo"}
	s.propForm(ctx, ref, u, &vm)
	s.propDerivadoUpdate(&vm, pr)
	// La conversación va antes de reservar: pinta comentario a comentario y puede tardar.
	if d, err := s.conv.Description(ctx, propSubject(s, ctx, ref, pr.Number)); err == nil {
		vm.Body = d.Raw
	}
	vm.BodySeen = textHash(vm.Body)
	// Se precarga la versión actual puesta sobre la punta, sin deshacer lo que entró después: los archivos que caben en las
	// casillas. Al enviarlo, el servicio conserva los demás.
	// Sin memoria no se enseña el formulario vacío: guardarlo borraría lo propuesto. Lo cargado sigue vivo en el formulario
	// hasta que se envía, así que la reserva dura lo que la función.
	ctx, release, err := s.props.ReserveView(ctx, pr)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	full, stale, err := s.props.ContentsOnTip(ctx, ref.Project, pr)
	switch {
	case proposals.IsUserError(err):
		vm.Alert = err.Error()
	case err != nil: // como arriba: nada de formulario vacío
		s.jigdFail(w, r, err)
		return
	default:
		var seen, unseen []string // los que chocan, según salgan o no en las casillas
		slot, hidden := 0, 0
		for _, f := range full {
			clash := slices.Contains(stale, f.Path)
			if f.Hidden {
				hidden++
				if clash {
					unseen = append(unseen, f.Path)
				}
				continue
			}
			if clash {
				seen = append(seen, f.Path)
			}
			eol, _ := eolOf(f.Content)
			vm.Files[slot] = PropFileSlot{Path: f.Path, Content: string(f.Content), Delete: f.Delete, EOL: eol}
			slot++
		}
		var notes []string
		if len(seen) > 0 {
			notes = append(notes, "El tronco cambió "+strings.Join(seen, ", ")+" y no se puede juntar solo: abajo está tu contenido, sin esos cambios. Compáralo con la punta antes de subirlo.")
		}
		if len(unseen) > 0 {
			notes = append(notes, "El tronco cambió "+strings.Join(unseen, ", ")+", que aquí no se ve, y no se puede juntar solo: para subir otra versión, pega un parche con la propuesta entera.")
		}
		if hidden > 0 {
			notes = append(notes, fmt.Sprintf("La propuesta lleva más archivos de los que se ven aquí (%d sin mostrar): al editar archivos se quedan como están. Para cambiarlos, pega un parche con la propuesta entera, que la reemplaza.", hidden))
		}
		vm.Alert = strings.Join(notes, " ")
	}
	s.render(w, r, http.StatusOK, propFormView(vm))
}

func (s *Server) propUpdate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canEditProp(ctx, ref, u, pr) {
		s.deny(w, r, ref)
		return
	}
	pg, err := s.projectPage(ctx, ref, &u, "propuestas", "Actualizar #"+strconv.Itoa(pr.Number), Crumb{Label: "Propuestas", Href: ref.Base() + "/propuestas"}, Crumb{Label: "Actualizar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := PropFormVM{Page: pg, Update: &pr}
	s.propForm(ctx, ref, &u, &vm)
	in, err := s.inputFromForm(ctx, r, ref, &u, &vm)
	if err != nil {
		s.formFail(w, r, vm, &proposals.Error{Msg: err.Error()})
		return
	}
	in.KeepsBody = true
	in.FromEditor = vm.Mode == "archivo"
	vm.TitleSeen = r.FormValue("titulo_antes")
	if in.Title == strings.TrimSpace(vm.TitleSeen) {
		in.Title = ""
	}
	vm.BodySeen = r.FormValue("descripcion_antes")
	// El formulario partió de una versión: otra que entró después no se pisa sin avisar. La página vuelve con la de ahora, y
	// enviarla otra vez la reemplaza.
	seen, _ := strconv.Atoi(r.FormValue("version"))
	if seen <= 0 {
		s.formFail(w, r, vm, &proposals.Error{Msg: "No se subió nada: al formulario le falta la versión de la que partiste. Vuelve a abrirlo."})
		return
	}
	if seen != pr.Rev {
		s.formFail(w, r, vm, &proposals.Error{Msg: fmt.Sprintf("No se subió nada: mientras editabas entró la versión %d y este formulario partió de la %d. Mírala en la propuesta; si aun así quieres reemplazarla, vuelve a pulsar «Subir la versión».", pr.Rev, seen)})
		return
	}
	in.Expect(seen)
	// La descripción, como el título: sin tocar no se escribe; tocada y cambiada por otra persona entretanto, se avisa antes de
	// subir nada.
	sub := propSubject(s, ctx, ref, pr.Number)
	desc, err := s.descriptionNow(ctx, sub)
	if err != nil {
		s.formFail(w, r, vm, err)
		return
	}
	write, clash := fieldChange(vm.Body, vm.BodySeen, desc)
	write = write && strings.TrimSpace(vm.Body) != ""
	switch {
	case !write:
		if strings.TrimSpace(vm.Body) != "" { // si el formulario vuelve, trae la de ahora
			vm.Body, vm.BodySeen = desc, textHash(desc)
		}
		in.Body = ""
	case clash:
		vm.BodySeen = textHash(desc)
		s.formFail(w, r, vm, &proposals.Error{Msg: "No se subió nada: alguien cambió la descripción mientras editabas. Mírala en la propuesta; si aun así quieres reemplazarla por la tuya, vuelve a pulsar «Subir la versión»."})
		return
	default:
		if err := conv.CheckText(ctx, vm.Body); err != nil { // antes de subir la versión: la descripción se perdería
			s.formFail(w, r, vm, err)
			return
		}
	}
	if _, err := s.props.AddRevision(ctx, ref.Project, u, pr.Number, in); err != nil {
		s.formFail(w, r, vm, err)
		return
	}
	flash := "prop-actualizada"
	if write {
		if err := s.conv.SetDescription(conv.WithSeenText(ctx, desc), sub, convActor(u), vm.Body); errors.Is(err, conv.ErrStale) {
			flash = "prop-sin-descripcion" // cambió mientras subía la versión
		} else if err != nil {
			s.logErr(r, err) // la versión ya está; la descripción anterior se queda
		}
	}
	s.setFlash(w, flash)
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

// propLive es el flujo en vivo de una propuesta: además de su conversación, avisa cuando el tronco avanza o cambia su verde, porque
// la franja de comprobaciones («entra limpia», zonas) se calcula contra la punta de ahora.
func (s *Server) propLive(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	n, err := strconv.ParseUint(r.PathValue("n"), 10, 64)
	if err != nil || n == 0 {
		s.notFound(w, r)
		return
	}
	state := func(ctx context.Context) string {
		st, err := s.loadStatus(ctx, ref.Project)
		if err != nil {
			return ""
		}
		return fmt.Sprintf("%d/%d/%d", st.Tip, st.Green, st.GreenFull)
	}
	s.streamLive(w, r, ref, "conversacion:proposal", n, state, nil)
}

// canWithdraw devuelve id si quien mira puede retirar esa aprobación; ante la duda, "".
func (s *Server) canWithdraw(ctx context.Context, p store.Project, u *store.User, id string) string {
	if u == nil {
		return ""
	}
	a, err := s.jd.Approval(ctx, p.JigdProject, id)
	if err != nil {
		return ""
	}
	rule := approvals.Service{Q: s.q, Authz: s.authz}
	if ok, err := rule.CanWithdraw(ctx, p, actorOf(u), a); err != nil || !ok {
		return ""
	}
	return id
}

// propWatch lo llama el Watcher: resuelve las aprobaciones de zona que jig ya decidió, recalcula las comprobaciones si el tronco
// avanzó y avisa a quien tenga abierta una propuesta que cambió.
func (s *Server) propWatch(ctx context.Context, p store.Project, tipMoved bool) {
	changed, err := s.props.Reconcile(ctx, p)
	if err != nil {
		slog.Warn("propuestas: no se pudieron resolver las aprobaciones de zona", "proyecto", p.Slug, "error", err)
	}
	if more, err := s.props.ReconcileTrunks(ctx, p); err != nil {
		slog.Debug("propuestas: no se pudieron leer los troncos cortos", "proyecto", p.Slug, "error", err)
	} else {
		changed = append(changed, more...)
	}
	if tipMoved {
		more, err := s.props.RefreshChecks(ctx, p)
		if err != nil {
			slog.Debug("propuestas: no se pudieron recalcular las comprobaciones", "proyecto", p.Slug, "error", err)
		}
		changed = append(changed, more...)
	}
	// Lo pedido «cuando pase» que ya tiene algo decidido (verde, rojo, choque, versión nueva) va a la cola.
	if err := s.props.KickAutoMerges(ctx, p); err != nil {
		slog.Debug("propuestas: no se pudieron mirar las uniones pedidas", "proyecto", p.Slug, "error", err)
	}
	if s.vivo.bus != nil {
		for _, n := range changed {
			s.vivo.bus.Send(live.Signal{Project: p.ID, Kind: "conversacion:proposal", Tx: uint64(n)})
		}
	}
}
