package web

// «Me toca revisar» (/por-revisar): la cola de internal/porrevisar, lo que más urge primero.

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/porrevisar"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// PorRevisarRow es una fila lista para pintar.
type PorRevisarRow struct {
	Kind, Why, Title, Href, Project, ProjectHref, Meta string
	// Decline es a dónde se manda «No me toca» (vacío si no te lo pidieron); DeclineField y DeclineValue, qué.
	Decline, DeclineField, DeclineValue string
	// Prop es la propuesta de la fila (0: no es una o ya van bastantes), para la señal de cambios debajo; Base, su proyecto.
	Prop int
	Base string
	// ErrandTo y Agent son el formulario de recado de un agente que dice estar atascado (vacíos si quien mira no puede mandarlo).
	ErrandTo, Agent string
}

// maxUnderRows son las filas que preguntan por cambios debajo: la señal es un aviso y no se pide para toda la cola.
const maxUnderRows = 15

// PorRevisarVM es el dato de `/por-revisar`.
type PorRevisarVM struct {
	Page       Page
	All        bool   // «todo lo que espera de mí», no solo revisar
	Only       string // el tipo filtrado; vacío, todos
	Counts     map[string]int
	Total      int
	Rows       []PorRevisarRow
	Truncated  bool
	Incomplete bool
}

// porRevisarLabels es cómo se llama cada tipo en el filtro.
var porRevisarLabels = map[string]string{
	porrevisar.KindApproval:   "Aprobaciones",
	porrevisar.KindDeploy:     "Despliegues",
	porrevisar.KindVeto:       "Pediste cambios",
	porrevisar.KindAsked:      "Te lo pidieron",
	porrevisar.KindChange:     "Cambios @N",
	porrevisar.KindSince:      "Cambió desde tu revisión",
	porrevisar.KindFree:       "Puedes unir",
	porrevisar.KindQuestion:   "Preguntas",
	porrevisar.KindProceeded:  "Siguieron sin respuesta",
	porrevisar.KindHeld:       "Retenidos",
	porrevisar.KindScript:     "Guiones",
	porrevisar.KindBrake:      "Frenos",
	porrevisar.KindTries:      "Intentos agotados",
	porrevisar.KindNoAgent:    "Sin agente",
	porrevisar.KindCapped:     "Pasadas de tope",
	porrevisar.KindSaysStuck:  "Agentes atascados",
	porrevisar.KindHelpOffer:  "Ofrecimientos de ayuda",
	porrevisar.KindSuggestion: "Sugerencias a la wiki",
	porrevisar.KindReport:     "Reportes",
	porrevisar.KindAppeal:     "Apelaciones",
}

// porRevisarWhy dice en cada fila por qué está en la cola.
var porRevisarWhy = map[string]string{
	porrevisar.KindApproval:   "Espera tu aprobación",
	porrevisar.KindDeploy:     "Despliegue que espera tu visto bueno",
	porrevisar.KindVeto:       "Pediste cambios y hay versión nueva",
	porrevisar.KindAsked:      "Te pidieron revisarla",
	porrevisar.KindChange:     "Te pidieron revisar el cambio",
	porrevisar.KindSince:      "Cambió desde tu revisión",
	porrevisar.KindFree:       "Puedes revisarla y unirla",
	porrevisar.KindQuestion:   "Un agente espera tu respuesta",
	porrevisar.KindProceeded:  "Nadie contestó a tiempo y siguió con lo anunciado: míralo o corrígelo",
	porrevisar.KindHeld:       "Retenido: hay que decidirlo",
	porrevisar.KindScript:     "Guion que espera tu aprobación",
	porrevisar.KindBrake:      "Freno puesto",
	porrevisar.KindTries:      "Agotó sus intentos",
	porrevisar.KindNoAgent:    "Ningún agente de los que piden puede tomarlo",
	porrevisar.KindCapped:     "Pasó su tope de tokens o de tiempo",
	porrevisar.KindSaysStuck:  "Tu agente dice que está atascado",
	porrevisar.KindHelpOffer:  "Se ofrece a ayudar: hay que decidirlo",
	porrevisar.KindSuggestion: "Sugerencia a la wiki sin decidir",
	porrevisar.KindReport:     "Reporte sin resolver",
	porrevisar.KindAppeal:     "Apelación sin resolver",
}

func porRevisarRow(ref ProjectRef, it porrevisar.Item) PorRevisarRow {
	row := PorRevisarRow{Kind: it.Kind, Why: porRevisarWhy[it.Kind], Title: it.Title,
		Project: ui.FullName(ref.Org.Slug, ref.Project.Slug), ProjectHref: ref.Base()}
	meta := ""
	switch {
	case it.Path != "": // lo que solo sale en «todo»
		row.Href = ref.Base() + it.Path
		if it.Project == uuid.Nil { // de la cuenta, no de un proyecto
			row.Href, row.Project, row.ProjectHref = it.Path, "", ""
		}
		if it.Author != "" {
			meta = "de @" + it.Author
		}
	case it.Deployment != "":
		row.Href = ref.Base() + "/entornos/" + it.Environment
		meta = "pedido por @" + it.AskedBy
		if it.Note != "" {
			meta += " · " + it.Note
		}
	case it.Approval != "":
		row.Href = ref.Base() + "/aprobaciones"
		meta = it.Approval
		if it.Trunk != "" {
			meta += " · tronco " + it.Trunk
		}
		if it.Author != "" {
			meta += " · de @" + it.Author
		}
	case it.Tx != 0:
		n := strconv.FormatUint(it.Tx, 10)
		row.Href = ref.Base() + "/cambio/" + n
		row.Title = "Cambio @" + n
		meta = "pedida por @" + it.AskedBy
		if it.Note != "" {
			meta += " · " + it.Note
		}
	default:
		row.Href = ref.Base() + "/propuestas/" + strconv.Itoa(it.Number)
		row.Base, row.Prop = ref.Base(), it.Number
		meta = "#" + strconv.Itoa(it.Number) + " · de @" + it.Author
		if it.AskedBy != "" {
			meta += " · pedida por @" + it.AskedBy
		}
		if it.Draft {
			meta += " · borrador"
		}
		if it.SeenRev > 0 && it.SeenRev < it.Rev {
			meta += " · miraste la versión " + strconv.Itoa(it.SeenRev) + " y va por la " + strconv.Itoa(it.Rev)
			row.Href += "/archivos?desde=" + strconv.Itoa(it.SeenRev)
		}
	}
	if signal := it.Signal(); signal != "" {
		meta += " · " + signal
	}
	row.Meta = meta
	if it.AskedBy != "" && it.Approval == "" && it.Deployment == "" {
		row.Decline = ref.Base() + "/por-revisar/quitarme"
		if it.Tx != 0 {
			row.DeclineField, row.DeclineValue = "cambio", strconv.FormatUint(it.Tx, 10)
		} else {
			row.DeclineField, row.DeclineValue = "propuesta", strconv.Itoa(it.Number)
		}
	}
	return row
}

func (s *Server) porRevisar(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	_ = s.syncProjects(ctx)
	fail := func(err error) {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos armar tu cola de revisión", err.Error())
	}
	visible, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err != nil {
		fail(err)
		return
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		fail(err)
		return
	}
	refs := map[uuid.UUID]ProjectRef{}
	shown := make([]store.Project, 0, len(visible))
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = ProjectRef{Org: org, Project: p}
			shown = append(shown, p)
		}
	}
	svc := porrevisar.Service{Q: s.q, Props: s.props, Authz: s.authz, JD: s.jd, Tasks: s.TaskRuns(), Limits: s.agentLimits, Community: s.com}
	all := r.URL.Query().Get("de") == "todo"
	read := svc.Queue
	if all {
		read = svc.Waiting
	}
	q, err := read(ctx, actorOf(&u), shown)
	if err != nil {
		fail(err)
		return
	}
	vm := PorRevisarVM{All: all, Counts: q.Counts, Total: len(q.Items), Truncated: q.Truncated, Incomplete: q.Incomplete}
	if only := r.URL.Query().Get("ver"); porRevisarLabels[only] != "" {
		vm.Only, q = only, q.Only(only)
	}
	asked := 0
	for _, it := range q.Items {
		row := porRevisarRow(refs[it.Project], it)
		// Los mismos permisos que en «Recados a agentes»; a quién puede escribirle lo vuelve a mirar el envío.
		if ref := refs[it.Project]; it.Kind == porrevisar.KindSaysStuck && s.errandWebPerson(ctx, ref, &u) {
			row.ErrandTo, row.Agent = ref.Base()+"/enjambre/recados", it.Author
		}
		if row.Prop > 0 {
			if asked++; asked > maxUnderRows {
				row.Prop = 0
			}
		}
		if all && !it.Since.IsZero() {
			if row.Meta != "" {
				row.Meta += " · "
			}
			row.Meta += "desde " + fechaHora(it.Since)
		}
		vm.Rows = append(vm.Rows, row)
	}
	vm.Page = s.liteUser(w, r, &u, "mis-propuestas", "Me toca revisar", Crumb{Label: "Propuestas", Href: "/propuestas"}, Crumb{Label: "Me toca revisar"})
	s.render(w, r, http.StatusOK, porRevisarView(vm))
}

// porRevisarQuitarme es «No me toca»: quita la petición hecha a quien pulsa y vuelve a la cola.
func (s *Server) porRevisarQuitarme(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	number, _ := strconv.Atoi(r.PostFormValue("propuesta"))
	change, _ := strconv.ParseUint(r.PostFormValue("cambio"), 10, 63)
	if (number > 0) == (change > 0) || number < 0 {
		s.notFound(w, r)
		return
	}
	removed, err := porrevisar.Decline(r.Context(), s.q, s.props, s.reviews, ref.Project, convProject(ref), actorOf(&u), convActor(u), number, change)
	if err == nil && !removed {
		err = errString("No tenías una revisión pedida ahí.")
	}
	s.finish(w, r, "/por-revisar", err, "Ya no se te pide esa revisión.")
}

// porRevisarURL es la dirección de una vista de la página.
func porRevisarURL(all bool, kind string) string {
	q := url.Values{}
	if all {
		q.Set("de", "todo")
	}
	if kind != "" {
		q.Set("ver", kind)
	}
	if len(q) == 0 {
		return "/por-revisar"
	}
	return "/por-revisar?" + q.Encode()
}

// porRevisarKinds son los tipos con alguna fila, en orden de urgencia: los botones del filtro.
func porRevisarKinds(counts map[string]int, all bool) []string {
	kinds := porrevisar.Kinds
	if all {
		kinds = porrevisar.WaitingKinds
	}
	var out []string
	for _, k := range kinds {
		if counts[k] > 0 {
			out = append(out, k)
		}
	}
	return out
}
