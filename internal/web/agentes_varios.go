package web

// Configurar muchos agentes a la vez: copiar topes, horario, troncos y reglas de la cola de uno a los demás, darles un
// proyecto, renovar sus tokens o cortar sus credenciales. Cada paso es el de la página de un agente, con el mismo permiso
// (authz.AgentManage), los mismos servicios y la misma auditoría, uno por uno. Solo en la web, y siempre confirmando la
// identidad: es mucho de golpe.

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/horario"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/topesagente"
)

// maxBulkAgents son los agentes de un envío: cada uno son varias lecturas y escrituras.
const maxBulkAgents = 100

// Las acciones del formulario.
const (
	bulkPreview = "copiar-ver"
	bulkCopy    = "copiar"
	bulkAccess  = "acceso"
	bulkRotate  = "rotar"
	bulkCut     = "cortar"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		for _, path := range []string{"/ajustes/agentes-varios", "/orgs/{org}/agentes-varios"} {
			g.HandleFunc("GET "+path, s.acct(s.agentsBulkView))
			g.HandleFunc("POST "+path, s.acct(s.fresh(s.agentsBulkRun)))
		}
	})
}

// AgentsBulkVM es la pantalla.
type AgentsBulkVM struct {
	Page
	Base, List   string
	Agents       []AgentPick
	Projects     []ProjectOpt
	Roles        []authz.Role
	Form         AgentsBulkForm
	Error        string
	Preview      bool // Done es lo que cambiaría, todavía sin aplicar
	Done         []AgentBatchRow
	Secrets      string // «agente<tabulador>token<tabulador>secreto»; solo en esta respuesta
	SecretsCount int
}

// AgentPick es un agente que se puede marcar. Stopped dice por qué está frenado; vacío: no lo está.
type AgentPick struct {
	Handle, Name, State string
	Checked             bool
}

// AgentsBulkForm es lo elegido.
type AgentsBulkForm struct {
	All                          bool
	Model, Project               string
	Role                         authz.Role
	Limits, Hours, Trunks, Queue bool
	ExpiresDays                  int // rotar los que vencen en estos días; 0: todos
	ConfirmCut                   bool
}

// bulkList son los agentes de la lista de la ruta que quien pide gestiona, sin los desactivados.
func (s *Server) bulkList(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (AgentsBulkVM, []store.User, bool) {
	ctx := r.Context()
	vm := AgentsBulkVM{Base: "/ajustes/agentes-varios", List: "/ajustes/agentes",
		Roles: []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer},
		Form:  AgentsBulkForm{Role: authz.RoleContributor, Limits: true, Hours: true, Trunks: true, Queue: true, ExpiresDays: 14}}
	var rows []store.User
	var err error
	if r.PathValue("org") != "" {
		org, _, ok := s.loadOrg(w, r, c)
		if !ok {
			return vm, nil, false
		}
		vm.Base, vm.List = "/orgs/"+org.Slug+"/agentes-varios", "/orgs/"+org.Slug+"/agentes"
		rows, err = s.q.ListAgentsOfOrg(ctx, &org.ID)
	} else {
		rows, err = s.q.ListAgentsOfUser(ctx, &u.ID)
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los agentes", err.Error())
		return vm, nil, false
	}
	var mine []store.User
	for _, a := range rows {
		if a.DisabledAt.Valid || !s.authz.Can(ctx, c.Actor, authz.AgentManage, authz.AgentRes(a)) {
			continue
		}
		mine = append(mine, a)
		pick := AgentPick{Handle: a.Handle, Name: a.DisplayName}
		switch {
		case a.PausedAt.Valid:
			pick.State = "en pausa"
		case a.HaltedAt.Valid:
			pick.State = "parado"
		}
		vm.Agents = append(vm.Agents, pick)
	}
	vm.Projects, _ = s.projectOpts(r, u)
	vm.Page = s.pageFor(w, r, u, "Configurar varios agentes", "ajustes", Crumb{Label: "Agentes", Href: vm.List}, Crumb{Label: "Configurar varios"})
	return vm, mine, true
}

func (s *Server) agentsBulkView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if vm, _, ok := s.bulkList(w, r, u, c); ok {
		s.render(w, r, http.StatusOK, agentsBulkPage(vm))
	}
}

// agentConfig es lo que se copia de un agente.
type agentConfig struct {
	limits topesagente.Limits
	hours  *horario.Schedule
	trunks []string
	queue  issues.QueueRules
}

func (s *Server) readAgentConfig(ctx context.Context, a store.User) (agentConfig, error) {
	var out agentConfig
	s.agentLimits.Forget(a.ID)
	st, err := s.agentLimits.State(ctx, a.ID, a.Handle, s.agentLimits.Clock())
	if err != nil {
		return out, err
	}
	out.limits = st.Limits
	if out.hours, err = horario.Load(ctx, s.q, a.ID); err != nil {
		return out, err
	}
	if out.trunks, err = tokens.AgentTrunks(ctx, s.q, a.ID); err != nil {
		return out, err
	}
	out.queue, err = s.issues.AgentQueueRules(ctx, a.ID)
	return out, err
}

func limitsText(l topesagente.Limits) string {
	var out []string
	if l.PerHour > 0 {
		out = append(out, strconv.Itoa(l.PerHour)+" cambios por hora")
	}
	if l.MaxFiles > 0 {
		out = append(out, strconv.Itoa(l.MaxFiles)+" archivos por cambio")
	}
	if len(out) == 0 {
		return "sin topes"
	}
	return strings.Join(out, " y ")
}

func hoursText(sc *horario.Schedule) string {
	if sc == nil {
		return "sin horario"
	}
	return sc.String()
}

func trunksText(names []string) string {
	if names == nil {
		return "todos"
	}
	return strings.Join(names, ", ")
}

func queueText(r issues.QueueRules) string {
	if !r.Set() {
		return "sin reglas"
	}
	return r.Text()
}

// configChange es una cosa que cambiaría en un agente.
type configChange struct {
	what, from, to string
	apply          func() error
}

// configChanges son las diferencias entre lo que tiene a y el modelo, solo en lo elegido.
func (s *Server) configChanges(ctx context.Context, c accounts.Caller, a store.User, now, model agentConfig, f AgentsBulkForm) []configChange {
	var out []configChange
	add := func(on bool, what, from, to string, apply func() error) {
		if on && from != to {
			out = append(out, configChange{what, from, to, apply})
		}
	}
	add(f.Limits, "Topes", limitsText(now.limits), limitsText(model.limits), func() error { return s.saveAgentLimits(ctx, c, a, model.limits) })
	add(f.Hours, "Horario", hoursText(now.hours), hoursText(model.hours), func() error { return s.putAgentHours(ctx, c, a, model.hours) })
	add(f.Trunks, "Troncos", trunksText(now.trunks), trunksText(model.trunks), func() error { return s.putAgentTrunks(ctx, c, a, model.trunks) })
	add(f.Queue, "Cola", queueText(now.queue), queueText(model.queue), func() error { return s.putAgentQueueRules(ctx, c, a, model.queue) })
	return out
}

// rotateDue renueva los tokens vigentes de un agente que vencen antes de until (cero: todos). Los que ya tienen sucesor no
// se tocan. Devuelve una línea por token nuevo.
func (s *Server) rotateDue(ctx context.Context, c accounts.Caller, a store.User, until time.Time, row *AgentBatchRow) []string {
	list, err := s.tokens.List(ctx, c, a)
	if err != nil {
		row.Problems = append(row.Problems, batchProblem(err))
		return nil
	}
	replaced := map[uuid.UUID]bool{}
	for _, t := range list {
		if t.RotatedFrom != nil {
			replaced[*t.RotatedFrom] = true
		}
	}
	var lines []string
	for _, t := range list {
		if replaced[t.ID] || t.RevokedAt.Valid || !until.IsZero() && t.ExpiresAt.Time.After(until) || !t.ExpiresAt.Time.After(time.Now()) {
			continue
		}
		raw, tok, err := s.tokens.Rotate(ctx, c, t.ID, 0)
		if err != nil {
			row.Problems = append(row.Problems, "«"+t.Name+"»: "+batchProblem(err))
			continue
		}
		row.Problems = append(row.Problems, "«"+tok.Name+"» renovado, vence el "+fecha(tok.ExpiresAt.Time)+".")
		lines = append(lines, a.Handle+"\t"+tok.Name+"\t"+raw)
	}
	if len(row.Problems) == 0 {
		row.Problems = []string{"Sin tokens que renovar."}
	}
	return lines
}

func (s *Server) agentsBulkRun(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	vm, mine, ok := s.bulkList(w, r, u, c)
	if !ok {
		return
	}
	ctx := r.Context()
	action := formVal(r, "accion")
	f := &vm.Form
	f.All, f.Model, f.Project, f.Role = formVal(r, "todos") != "", formVal(r, "modelo"), formVal(r, "proyecto"), authz.Role(formVal(r, "rol"))
	f.Limits, f.Hours = formVal(r, "copiar_topes") != "", formVal(r, "copiar_horario") != ""
	f.Trunks, f.Queue = formVal(r, "copiar_troncos") != "", formVal(r, "copiar_cola") != ""
	f.ExpiresDays, _ = strconv.Atoi(formVal(r, "vencen"))
	f.ConfirmCut = formVal(r, "confirmo") != ""
	refuse := func(why string) {
		vm.Error = why
		s.render(w, r, http.StatusUnprocessableEntity, agentsBulkPage(vm))
	}

	// Solo los de la lista que quien pide gestiona: un nombre ajeno en el envío no está en ella y no cuenta.
	chosen := r.PostForm["agente"]
	var targets []store.User
	for i, a := range mine {
		if f.All || slices.Contains(chosen, a.Handle) {
			vm.Agents[i].Checked = !f.All
			targets = append(targets, a)
		}
	}
	if len(targets) == 0 {
		refuse("Marca al menos un agente.")
		return
	}
	if len(targets) > maxBulkAgents {
		refuse("Son como mucho " + strconv.Itoa(maxBulkAgents) + " agentes por envío: marca menos.")
		return
	}

	var lines []string
	row := func(a store.User) AgentBatchRow {
		href := "/ajustes/agentes/" + a.Handle
		if slug := r.PathValue("org"); slug != "" {
			href = "/orgs/" + slug + "/agentes/" + a.Handle
		}
		return AgentBatchRow{Handle: a.Handle, Href: href}
	}
	switch action {
	case bulkPreview, bulkCopy:
		if !f.Limits && !f.Hours && !f.Trunks && !f.Queue {
			refuse("Elige qué copiar.")
			return
		}
		i := slices.IndexFunc(mine, func(a store.User) bool { return a.Handle == f.Model })
		if i < 0 {
			refuse("Elige el agente del que se copia.")
			return
		}
		model, err := s.readAgentConfig(ctx, mine[i])
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el agente modelo", err.Error())
			return
		}
		vm.Preview = action == bulkPreview
		for _, a := range targets {
			if a.ID == mine[i].ID {
				continue
			}
			x := row(a)
			now, err := s.readAgentConfig(ctx, a)
			if err != nil {
				slog.WarnContext(ctx, "agentes a la vez: no se pudo leer", "agente", a.Handle, "error", err)
				x.Problems = []string{"No pudimos leer lo que tiene: no se tocó."}
				vm.Done = append(vm.Done, x)
				continue
			}
			for _, ch := range s.configChanges(ctx, c, a, now, model, *f) {
				line := ch.what + ": " + ch.from + " → " + ch.to
				if !vm.Preview {
					if err := ch.apply(); err != nil {
						line = ch.what + " sin cambiar: " + batchProblem(err)
					}
				}
				x.Problems = append(x.Problems, line)
			}
			if len(x.Problems) == 0 {
				x.Problems = []string{"Ya lo tiene igual."}
			}
			vm.Done = append(vm.Done, x)
		}
		if len(vm.Done) == 0 {
			refuse("Marca algún agente distinto del modelo.")
			return
		}
	case bulkAccess:
		if !f.Role.Valid() || f.Role == authz.RoleOwner || f.Project == "" {
			refuse("Elige el proyecto y el rol.")
			return
		}
		projects, why, ok := s.batchProjects(w, r, u, c, []string{f.Project})
		if !ok {
			return
		}
		if why != "" {
			refuse(why)
			return
		}
		for _, a := range targets {
			x := row(a)
			note, err := s.giveProject(ctx, c, u, projects[0], a, f.Role)
			switch {
			case err != nil:
				x.Problems = []string{"Sin cambios: " + batchProblem(err)}
			case note != "":
				x.Problems = []string{note}
			default:
				x.Problems = []string{"Rol de " + f.Role.Label() + " en " + projects[0].Name + "."}
			}
			vm.Done = append(vm.Done, x)
		}
	case bulkRotate:
		var until time.Time
		if f.ExpiresDays > 0 {
			until = time.Now().Add(time.Duration(f.ExpiresDays) * 24 * time.Hour)
		}
		for _, a := range targets {
			x := row(a)
			lines = append(lines, s.rotateDue(ctx, c, a, until, &x)...)
			vm.Done = append(vm.Done, x)
		}
	case bulkCut:
		if !f.ConfirmCut {
			refuse("Cortar no se puede deshacer: marca la casilla para confirmarlo.")
			return
		}
		for _, a := range targets {
			x := row(a)
			if _, err := s.accounts.CutAgentCredentials(ctx, c, a); err != nil {
				x.Problems = []string{"Sin cortar: " + batchProblem(err)}
			} else {
				x.Problems = []string{"Credenciales cortadas."}
			}
			vm.Done = append(vm.Done, x)
		}
	default:
		refuse("Elige qué hacer.")
		return
	}
	vm.Secrets, vm.SecretsCount = strings.Join(lines, "\n"), len(lines)
	noStore(w)
	s.render(w, r, http.StatusOK, agentsBulkPage(vm))
}
