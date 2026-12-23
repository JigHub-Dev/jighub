package web

// El primer día de quien lleva muchos agentes: crear varios de una vez, con sus topes, sus proyectos y un token cada uno.
// No hay nada nuevo por debajo: cada paso llama al mismo servicio que la página de un agente, con sus permisos, cupos y
// auditoría, y el envío pide confirmar la identidad porque emite tokens. Solo en la web.

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/topesagente"
)

// maxBatchAgents son los agentes de un envío.
const maxBatchAgents = 50

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		for _, path := range []string{"/ajustes/agentes-lote", "/orgs/{org}/agentes-lote"} {
			g.HandleFunc("GET "+path, s.acct(s.agentBatchView))
			g.HandleFunc("POST "+path, s.acct(s.fresh(s.agentBatchRun)))
		}
	})
}

// AgentBatchVM es la pantalla: el formulario y, tras enviarlo, lo que se hizo con cada nombre.
type AgentBatchVM struct {
	Page
	Base, List   string // la ruta del formulario y la lista de agentes a la que se vuelve
	Org          *store.Organization
	Orgs         []store.Organization
	Roles        []authz.Role // en la organización y en los proyectos
	Perms        []PermOpt
	Projects     []ProjectOpt
	TTLDays      []int
	Form         AgentBatchForm
	Error        string
	Done         []AgentBatchRow
	Secrets      string // una línea «agente<tabulador>token» por cada token creado; solo se ve en esta respuesta
	SecretsCount int
}

// AgentBatchForm es lo escrito, para no perderlo si algo no vale.
type AgentBatchForm struct {
	Names, Bio, Resp  string
	Role, ProjectRole authz.Role
	PerHour, MaxFiles string
	Token, OnlyThese  bool
	TokenName         string
	Days              int
}

// AgentBatchRow es un nombre del envío.
type AgentBatchRow struct {
	Handle, Href string // Href: vacío si no se creó
	Secret       string
	Problems     []string
}

var agentNameRange = regexp.MustCompile(`^(.*[^0-9])?([0-9]{1,4})\.\.([0-9]{1,4})$`)

// parseAgentNames lee los nombres: uno por línea, o separados por espacios o comas. «revisor-01..40» son cuarenta, con los
// ceros del primer número. Los repetidos cuentan una vez.
func parseAgentNames(text string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(name string) error {
		if seen[name] {
			return nil
		}
		if len(out) >= maxBatchAgents {
			return errors.New("son como mucho " + strconv.Itoa(maxBatchAgents) + " agentes por envío")
		}
		if err := accounts.CheckAgentHandle(name); err != nil {
			return errString("«" + name + "»: " + err.Error())
		}
		seen[name], out = true, append(out, name)
		return nil
	}
	for _, f := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t' }) {
		f = strings.TrimPrefix(f, "@")
		m := agentNameRange.FindStringSubmatch(f)
		if m == nil {
			if err := add(f); err != nil {
				return nil, err
			}
			continue
		}
		from, _ := strconv.Atoi(m[2])
		to, _ := strconv.Atoi(m[3])
		if to < from || to-from >= maxBatchAgents {
			return nil, errString("«" + f + "»: el rango va de menor a mayor y son como mucho " + strconv.Itoa(maxBatchAgents))
		}
		for n := from; n <= to; n++ {
			digits := strconv.Itoa(n)
			if pad := len(m[2]) - len(digits); pad > 0 {
				digits = strings.Repeat("0", pad) + digits
			}
			if err := add(m[1] + digits); err != nil {
				return nil, err
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("escribe al menos un nombre de agente")
	}
	return out, nil
}

// agentBatchVM arma el formulario. Con {org} en la ruta, solo quien crea agentes en ella.
func (s *Server) agentBatchVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) (AgentBatchVM, bool) {
	ctx := r.Context()
	vm := AgentBatchVM{Base: "/ajustes/agentes-lote", List: "/ajustes/agentes", TTLDays: ttlChoices,
		Roles: []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer},
		Form:  AgentBatchForm{Resp: "yo", Role: authz.RoleContributor, ProjectRole: authz.RoleContributor, Token: true, OnlyThese: true, TokenName: "principal", Days: 30}}
	if r.PathValue("org") != "" {
		org, _, ok := s.loadOrg(w, r, c)
		if !ok {
			return vm, false
		}
		if !s.authz.Can(ctx, c.Actor, authz.OrgAgentCreate, authz.OrgRes(org.ID)) {
			s.notFound(w, r)
			return vm, false
		}
		vm.Org, vm.Base, vm.List = &org, "/orgs/"+org.Slug+"/agentes-lote", "/orgs/"+org.Slug+"/agentes"
	} else {
		orgs, err := s.q.ListOrgsForUser(ctx, u.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus organizaciones", err.Error())
			return vm, false
		}
		for _, o := range orgs {
			if s.authz.Can(ctx, c.Actor, authz.OrgAgentCreate, authz.OrgRes(o.ID)) {
				vm.Orgs = append(vm.Orgs, store.Organization{ID: o.ID, Slug: o.Slug, Name: o.Name})
			}
		}
	}
	vm.Perms = permOpts(map[string]bool{string(authz.ProjectRead): true, string(authz.ProjectPropose): true}, false)
	vm.Projects, _ = s.projectOpts(r, u)
	vm.Page = s.pageFor(w, r, u, "Crear varios agentes", "ajustes", Crumb{Label: "Agentes", Href: vm.List}, Crumb{Label: "Crear varios"})
	return vm, true
}

func (s *Server) agentBatchView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if vm, ok := s.agentBatchVM(w, r, u, c); ok {
		s.render(w, r, http.StatusOK, agentBatchPage(vm))
	}
}

// batchProjects resuelve los proyectos marcados: solo los que quien pide ve y cuya organización le deja pasar ahora. Si
// no, ya respondió (la pantalla de la organización) o devuelve el motivo.
func (s *Server) batchProjects(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, ids []string) ([]store.Project, string, bool) {
	ctx := r.Context()
	var out []store.Project
	for _, raw := range ids {
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, "Uno de los proyectos elegidos no existe.", true
		}
		p, err := s.q.GetProjectByID(ctx, id)
		if err != nil || !s.canView(ctx, p, &u) || p.JigdDoubtMs != nil {
			return nil, "Uno de los proyectos elegidos no existe o no se puede tocar ahora.", true
		}
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return nil, "No pudimos leer la organización de un proyecto.", true
		}
		if s.strongAuthWall(w, r, org, c.Actor) {
			return nil, "", false
		}
		out = append(out, p)
	}
	return out, "", true
}

// batchProblem es lo que se dice de un paso que falló.
func batchProblem(err error) string {
	if isUserFacing(err) {
		return err.Error()
	}
	return "Falló algo nuestro: comprueba si se hizo antes de repetirlo."
}

// giveProject da a un agente un rol en un proyecto, como Ajustes → Acceso del proyecto.
func (s *Server) giveProject(ctx context.Context, c accounts.Caller, by store.User, p store.Project, agent store.User, role authz.Role) (string, error) {
	if err := s.accounts.SetProjectUserRoleUntil(ctx, c, p, agent.Handle, role, nil); err != nil {
		return "", err
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return "", nil
	}
	if n, invited := s.pendingNotice(ctx, by, org, &p, agent.Handle); invited {
		s.evAccess(ctx, by, n.To, org.ID, n.Dest, n.Event)
		return "En " + p.Name + " queda una invitación: " + invitedMessage(n.Invitee), nil
	}
	return "", nil
}

func (s *Server) agentBatchRun(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	vm, ok := s.agentBatchVM(w, r, u, c)
	if !ok {
		return
	}
	ctx := r.Context()
	f := &vm.Form
	f.Names, f.Bio, f.PerHour, f.MaxFiles = r.PostFormValue("nombres"), formVal(r, "bio"), formVal(r, "por_hora"), formVal(r, "archivos")
	f.Token, f.OnlyThese, f.TokenName = formVal(r, "con_token") != "", formVal(r, "alcance") == "estos", formVal(r, "token_nombre")
	f.Role, f.ProjectRole = authz.Role(formVal(r, "rol")), authz.Role(formVal(r, "rol_proyecto"))
	if v := formVal(r, "responsable"); v != "" {
		f.Resp = v
	}
	f.Days, _ = strconv.Atoi(formVal(r, "dias"))
	for i := range vm.Perms {
		vm.Perms[i].Checked = slices.Contains(r.PostForm["permiso"], vm.Perms[i].Action)
	}
	for i := range vm.Projects {
		vm.Projects[i].Checked = slices.Contains(r.PostForm["proyecto"], vm.Projects[i].ID.String())
	}
	refuse := func(why string) {
		vm.Error = why
		s.render(w, r, http.StatusUnprocessableEntity, agentBatchPage(vm))
	}

	// Todo lo que se puede saber antes de crear se mira antes: un envío que no vale no deja nada a medias.
	names, err := parseAgentNames(f.Names)
	if err != nil {
		refuse(capitalize(err.Error()) + ".")
		return
	}
	perHour, errHour := limitField(r, "por_hora")
	maxFiles, errFiles := limitField(r, "archivos")
	if errors.Join(errHour, errFiles) != nil || perHour > topesagente.MaxPerHour || maxFiles > topesagente.MaxFiles {
		refuse(capitalize(topesagente.ErrRange.Error()) + ".")
		return
	}
	org := vm.Org
	if org == nil && f.Resp != "yo" {
		i := slices.IndexFunc(vm.Orgs, func(o store.Organization) bool { return o.Slug == f.Resp })
		if i < 0 {
			refuse("No puedes crear agentes en esa organización.")
			return
		}
		full, err := s.q.GetOrg(ctx, vm.Orgs[i].ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la organización", err.Error())
			return
		}
		if s.strongAuthWall(w, r, full, c.Actor) {
			return
		}
		org = &full
	}
	if len(r.PostForm["proyecto"]) > 0 && (!f.ProjectRole.Valid() || f.ProjectRole == authz.RoleOwner) {
		refuse("Elige el rol en los proyectos.")
		return
	}
	projects, why, ok := s.batchProjects(w, r, u, c, r.PostForm["proyecto"])
	if !ok {
		return
	}
	if why != "" {
		refuse(why)
		return
	}
	var token tokens.CreateInput
	if f.Token {
		token = tokens.CreateInput{Name: f.TokenName, TTL: time.Duration(max(f.Days, 0)) * 24 * time.Hour}
		for _, p := range r.PostForm["permiso"] {
			token.Permissions = append(token.Permissions, authz.Action(p))
		}
		if f.OnlyThese {
			for _, p := range projects {
				token.ProjectIDs = append(token.ProjectIDs, p.ID)
			}
			if len(token.ProjectIDs) == 0 {
				refuse("Marca al menos un proyecto, o elige que el token valga en todos los que tenga cada agente.")
				return
			}
		}
		if err := tokens.CheckRequest(token); err != nil {
			refuse(batchProblem(err))
			return
		}
	}

	var lines []string
	stopped := ""
	for _, name := range names {
		row := AgentBatchRow{Handle: name}
		if stopped != "" {
			row.Problems = []string{"No se intentó: " + stopped}
			vm.Done = append(vm.Done, row)
			continue
		}
		in := accounts.AgentInput{Handle: name, Bio: f.Bio, Org: org}
		if org != nil {
			in.OrgRole = f.Role
		}
		a, err := s.accounts.CreateAgent(ctx, c, in)
		if err != nil {
			row.Problems = []string{batchProblem(err)}
			// Un cupo o un tope del día fallaría igual con los que quedan.
			if k := accounts.KindOf(err); k == accounts.KindQuota || k == accounts.KindRate {
				stopped = batchProblem(err)
			}
			vm.Done = append(vm.Done, row)
			continue
		}
		row.Href = "/ajustes/agentes/" + a.Handle
		if org != nil {
			row.Href = "/orgs/" + org.Slug + "/agentes/" + a.Handle
		}
		for _, p := range projects {
			note, err := s.giveProject(ctx, c, u, p, a, f.ProjectRole)
			if err != nil {
				row.Problems = append(row.Problems, "Sin acceso a "+p.Name+": "+batchProblem(err))
			} else if note != "" {
				row.Problems = append(row.Problems, note)
			}
		}
		if perHour > 0 || maxFiles > 0 {
			if err := s.saveAgentLimits(ctx, c, a, topesagente.Limits{PerHour: perHour, MaxFiles: maxFiles}); err != nil {
				row.Problems = append(row.Problems, "Sin topes: "+batchProblem(err))
			}
		}
		if f.Token {
			one := token
			one.Owner = a
			raw, _, err := s.tokens.Create(ctx, c, one)
			if err != nil {
				row.Problems = append(row.Problems, "Sin token: "+batchProblem(err))
			} else {
				row.Secret = raw
				lines = append(lines, a.Handle+"\t"+raw)
			}
		}
		vm.Done = append(vm.Done, row)
	}
	vm.Secrets, vm.SecretsCount = strings.Join(lines, "\n"), len(lines)
	noStore(w)
	s.render(w, r, http.StatusOK, agentBatchPage(vm))
}

// saveAgentLimits pone los topes de un agente que c gestiona y lo apunta, como la página del agente.
func (s *Server) saveAgentLimits(ctx context.Context, c accounts.Caller, a store.User, l topesagente.Limits) error {
	if !s.authz.Can(ctx, c.Actor, authz.AgentManage, authz.AgentRes(a)) {
		return &accounts.Error{Kind: accounts.KindForbidden, Msg: "No gestionas este agente."}
	}
	if err := s.agentLimits.Save(ctx, a.ID, c.Actor.ID, l); err != nil {
		return err
	}
	s.audit.Log(ctx, audit.Event{OrgID: a.ResponsibleOrgID, Action: audit.AgentLimitsSet, ResourceKind: "agent", ResourceID: a.Handle, IP: c.IP,
		Detail: map[string]any{"cambios_por_hora": l.PerHour, "archivos_por_cambio": l.MaxFiles}}.By(c.Actor))
	return nil
}
