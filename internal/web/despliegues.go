package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Entornos y despliegues (docs/diseno/despliegues.md): /{org}/{proj}/entornos y sus ajustes. Las reglas están en
// internal/deployments; aquí se pinta, se encaminan los formularios y se enganchan los avisos. Solo para quien pertenece al
// proyecto o a su organización, aunque el proyecto sea público.

func init() {
	// Se engancha aquí (como las demás piezas) para no tocar New ni routes en server.go.
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		s.wireDeployments()
		s.routesDeployments(p)
	})
	auditLabels[audit.EnvironmentSaved] = "Guardó un entorno de despliegue"
	auditLabels[audit.EnvironmentRemoved] = "Quitó un entorno de despliegue"
	auditLabels[audit.DeploymentApproved] = "Dio el visto bueno a un despliegue"
	auditLabels[audit.DeploymentRejected] = "Rechazó un despliegue"
}

// wireDeployments crea el servicio y lo engancha a los webhooks, los avisos y la API.
func (s *Server) wireDeployments() {
	s.deploys = deployments.New(s.q, s.pool, s.authz, s.audit)
	s.deploys.OnEvent = func(ctx context.Context, p store.Project, d deployments.Deployment, action string, who deployments.Who) {
		ctx = context.WithoutCancel(ctx)
		s.bridge.DeploymentChanged(ctx, p, d, action, who.Actor.Handle, who.Actor.ID)
		s.deploymentNotice(ctx, p, d, action, who)
	}
	s.deploys.Verified = func(ctx context.Context, p store.Project) (uint64, error) {
		st, err := s.loadStatus(ctx, p)
		return max(st.Green, st.GreenFull), err
	}
	s.deploys.ByVerifier = s.byVerifier
	s.api.SetDeployments(api.DeploymentTools{
		Deployments: s.deploys,
		Tip: func(ctx context.Context, p store.Project) (uint64, error) {
			st, err := s.loadStatus(ctx, p)
			return st.Tip, err
		},
		Refresh: s.refreshInline,
	})
}

func (s *Server) routesDeployments(p *http.ServeMux) {
	const b = "/{org}/{proj}"
	p.HandleFunc("GET "+b+"/entornos", s.project(s.envOverview))
	p.HandleFunc("GET "+b+"/entornos/{name}", s.project(s.envPage))
	p.HandleFunc("GET "+b+"/entornos/{name}/subida", s.project(s.envShip))
	p.HandleFunc("POST "+b+"/entornos/{name}/desplegar", s.project(s.writer(authz.ProjectDeploy, s.envDeploy)))
	p.HandleFunc("POST "+b+"/entornos/{name}/volver", s.project(s.writer(authz.ProjectDeploy, s.envRollback)))
	p.HandleFunc("POST "+b+"/despliegues/{id}/estado", s.project(s.writer(authz.ProjectDeploy, s.deploymentState)))
	// Cancelar lo puede además quien ajusta el proyecto, aunque no despliegue.
	p.HandleFunc("POST "+b+"/despliegues/{id}/cancelar", s.project(s.writer(authz.ProjectRead, s.deploymentCancel)))
	p.HandleFunc("POST "+b+"/despliegues/{id}/decidir", s.project(s.writer(authz.ProjectApprove, s.deploymentDecide)))
	p.HandleFunc("GET "+b+"/ajustes/entornos", s.project(s.envSettings))
	p.HandleFunc("POST "+b+"/ajustes/entornos", s.project(s.writer(authz.ProjectSettings, s.envSave)))
	p.HandleFunc("POST "+b+"/ajustes/entornos/{name}/quitar", s.project(s.writer(authz.ProjectSettings, s.envRemove)))
}

// ---------- avisos ----------

// deploymentNotice avisa en la bandeja: lo que espera visto bueno o una vuelta atrás, a quien lo resuelve; el resultado de un
// visto bueno o un fallo, a quien lo pidió (y a quien responde de él). El texto lleva nombres de usuario, el entorno y el @N.
func (s *Server) deploymentNotice(ctx context.Context, p store.Project, d deployments.Deployment, action string, who deployments.Who) {
	if s.vivo.hub == nil {
		return
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		slog.Warn("despliegues: sin organización para el aviso", "error", err)
		return
	}
	subject := "despliegue " + d.ID.String()
	at := "@" + strconv.FormatUint(d.Tx, 10) + " en " + d.Environment
	ev := notify.Event{Project: p, Kind: notify.KindDeployment, Tx: d.Tx, Actor: who.Actor.Handle, Subject: subject,
		Href: "/" + org.Slug + "/" + p.Slug + "/entornos/" + d.Environment, Key: "despliegue:" + d.ID.String() + ":" + d.State}
	rollback := action == deployments.ActionAuthorized && d.Rollback && d.DecidedAt.IsZero()
	if action != deployments.ActionRequested && !rollback {
		s.vivo.hub.Resolve(ctx, p, notify.KindDeployment, subject) // ya no espera a nadie
	}
	switch {
	case action == deployments.ActionRequested:
		ev.Title, ev.Body = at+" espera visto bueno", "Lo pidió "+d.RequestedBy+"."
		ev.Except = d.Responsible() // no pueden aprobar lo suyo
	case rollback:
		ev.Title, ev.Body = "Volver a "+at, "Lo pidió "+d.RequestedBy+". Lo aplica el guion de despliegue."
		ev.Except = []uuid.UUID{who.Actor.ID}
		if env, err := s.deploys.Environment(ctx, p, d.Environment); err == nil && env.PeopleOnly {
			for _, person := range env.Deployers {
				if person.ID == who.Actor.ID {
					continue
				}
				// Puede seguir elegido y haber dejado el proyecto: en uno público le llegaría igual.
				u, err := s.q.GetUser(ctx, person.ID)
				if err == nil && s.deploys.CanView(ctx, authz.ActorOf(u), p) {
					ev.Targets = append(ev.Targets, person.ID)
				}
			}
			if len(ev.Targets) == 0 {
				return
			}
		}
	default:
		switch {
		case action == deployments.ActionRejected:
			ev.Title, ev.Body = "Sin visto bueno: "+at, who.Actor.Handle+" lo rechazó."
		case action == deployments.ActionAuthorized && !d.DecidedAt.IsZero():
			ev.Title, ev.Body = "Visto bueno para "+at, "Lo dio "+who.Actor.Handle+"."
		case d.State == deployments.StateFailed:
			ev.Title, ev.Body = "Falló el despliegue de "+at, "Lo apuntó "+who.Actor.Handle+"."
		default:
			return
		}
		ev.Subject = subject + " resultado"
		for _, id := range d.Responsible() {
			if id == who.Actor.ID {
				continue
			}
			u, err := s.q.GetUser(ctx, id)
			if err == nil && s.deploys.CanView(ctx, authz.ActorOf(u), p) { // puede haber dejado el proyecto
				ev.Targets = append(ev.Targets, id)
			}
		}
		if len(ev.Targets) == 0 {
			return
		}
	}
	if _, err := s.vivo.hub.Publish(ctx, ev); err != nil {
		slog.Warn("despliegues: no se pudo avisar", "entorno", d.Environment, "error", err)
	}
}

// ---------- lo que se pinta ----------

// DeployRow es un despliegue abierto con lo que puede hacer con él quien mira.
type DeployRow struct {
	D       deployments.Deployment
	Approve bool // puede dar o negar el visto bueno
	Run     bool // puede decir que empezó o cómo terminó
	Cancel  bool
}

// EnvCard es un entorno con lo que tiene y lo que quien mira puede hacer en él.
type EnvCard struct {
	S    deployments.EnvStatus
	Can  bool // puede desplegar aquí
	Open []DeployRow
}

// DeployHistory es una página del historial.
type DeployHistory struct {
	Rows  []deployments.Deployment
	Next  string // identificador para ?antes=; vacío si no hay más
	Later bool   // se está viendo una página que no es la primera
	Path  string // página que pagina
}

// EnvOverviewVM es /entornos.
type EnvOverviewVM struct {
	Page
	Base      string
	Member    bool
	Configure bool
	Guarded   bool // hay entornos con condiciones
	Tip       uint64
	Envs      []EnvCard
	History   DeployHistory
}

// EnvPageVM es la página de un entorno.
type EnvPageVM struct {
	Page
	Base          string
	Tip           uint64
	E             EnvCard
	Missing       []deployments.Change // lo que falta hasta la punta
	MissingTotal  int64
	FromPrev      []deployments.Change // lo que el anterior tiene y este no
	FromPrevTotal int64
	History       DeployHistory
	// Lo escrito en «Apuntar un despliegue».
	FormTx string
	Green  uint64 // último @N verificado; 0 si no hay o no se sabe
}

// EnvSettingsVM son los ajustes de entornos.
type EnvSettingsVM struct {
	ProjectSettingsVM
	Envs []deployments.Environment
}

func (s *Server) depWho(r *http.Request, u *store.User) deployments.Who {
	return deployments.Who{Actor: actorOf(u), IP: clientIP(r)}
}

// depTip es la punta del tronco con el índice al día; si jig no responde, hasta donde llegó el índice.
func (s *Server) depTip(ctx context.Context, p store.Project, pg Page) uint64 {
	if pg.Status != nil {
		s.refreshInline(ctx, p, pg.Status.Tip)
		return pg.Status.Tip
	}
	state, err := s.q.GetIndexState(ctx, p.ID)
	if err != nil {
		return 0
	}
	return uint64(state.IndexedTip)
}

func (s *Server) envCards(ctx context.Context, p store.Project, who deployments.Who, list []deployments.EnvStatus) []EnvCard {
	envs := make([]deployments.Environment, len(list))
	for i, st := range list {
		envs[i] = st.Environment
	}
	can := s.deploys.Deploys(ctx, p, envs, who)
	configure := s.deploys.CanConfigure(ctx, who.Actor, p)
	out := make([]EnvCard, 0, len(list))
	for _, st := range list {
		c := EnvCard{S: st, Can: can[st.Name]}
		for _, d := range st.Open {
			row := DeployRow{D: d, Cancel: !p.ArchivedAt.Valid && (c.Can || configure)}
			if d.State == deployments.StateRequested {
				row.Approve = s.deploys.MayApprove(ctx, p, who, d) == nil
			} else {
				row.Run = c.Can
			}
			c.Open = append(c.Open, row)
		}
		out = append(out, c)
	}
	return out
}

func (s *Server) depHistory(ctx context.Context, r *http.Request, p store.Project, env *uuid.UUID, path string) (DeployHistory, error) {
	h := DeployHistory{Path: path}
	var before *uuid.UUID
	if raw := r.URL.Query().Get("antes"); raw != "" {
		if id, err := uuid.Parse(raw); err == nil {
			before, h.Later = &id, true
		}
	}
	rows, next, err := s.deploys.History(ctx, p, env, before, deployments.PageSize)
	if err != nil {
		var e *deployments.Error
		if before == nil || !errors.As(err, &e) {
			return h, err
		}
		h.Later = false // un punto que ya no existe: se enseña el principio
		rows, next, err = s.deploys.History(ctx, p, env, nil, deployments.PageSize)
		if err != nil {
			return h, err
		}
	}
	h.Rows = rows
	if next != nil {
		h.Next = next.String()
	}
	return h, nil
}

func (s *Server) depBroken(w http.ResponseWriter, r *http.Request, err error) {
	s.logErr(r, err)
	s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los despliegues", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
}

func (s *Server) envOverview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, p := r.Context(), ref.Project
	pg, err := s.dbPage(ctx, ref, u, "entornos", "Entornos", Crumb{Label: "Entornos"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	who := s.depWho(r, u)
	vm := EnvOverviewVM{Page: pg, Base: ref.Base(), Member: s.deploys.CanView(ctx, who.Actor, p)}
	if !vm.Member {
		s.render(w, r, http.StatusOK, envOverviewView(vm))
		return
	}
	vm.Configure = s.deploys.CanConfigure(ctx, who.Actor, p)
	vm.Tip = s.depTip(ctx, p, vm.Page)
	list, err := s.deploys.Overview(ctx, p, vm.Tip)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	vm.Envs = s.envCards(ctx, p, who, list)
	vm.Guarded = slices.ContainsFunc(list, func(e deployments.EnvStatus) bool { return e.Protected() })
	if vm.History, err = s.depHistory(ctx, r, p, nil, ref.Base()+"/entornos"); err != nil {
		s.depBroken(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, envOverviewView(vm))
}

func (s *Server) envPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, p := r.Context(), ref.Project
	who := s.depWho(r, u)
	name := r.PathValue("name")
	if !s.deploys.CanView(ctx, who.Actor, p) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "entornos", name, Crumb{Label: "Entornos", Href: ref.Base() + "/entornos"}, Crumb{Label: name})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	vm := EnvPageVM{Page: pg, Base: ref.Base()}
	vm.Tip = s.depTip(ctx, p, vm.Page)
	list, err := s.deploys.Overview(ctx, p, vm.Tip)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	i := slices.IndexFunc(list, func(e deployments.EnvStatus) bool { return e.Name == name })
	if i < 0 {
		s.notFound(w, r)
		return
	}
	vm.E = s.envCards(ctx, p, who, list[i:i+1])[0]
	var from uint64
	if vm.E.S.Current != nil {
		from = vm.E.S.Current.Tx
	}
	if vm.Missing, vm.MissingTotal, err = s.deploys.Changes(ctx, p, from, vm.Tip); err != nil {
		s.depBroken(w, r, err)
		return
	}
	if vm.E.S.BehindPrev > 0 {
		if vm.FromPrev, vm.FromPrevTotal, err = s.deploys.Changes(ctx, p, from, vm.E.S.PreviousTx); err != nil {
			s.depBroken(w, r, err)
			return
		}
	}
	id := vm.E.S.ID
	if vm.History, err = s.depHistory(ctx, r, p, &id, ref.Base()+"/entornos/"+name); err != nil {
		s.depBroken(w, r, err)
		return
	}
	if vm.Status != nil {
		vm.Green = max(vm.Status.Green, vm.Status.GreenFull)
	}
	switch {
	case vm.E.S.VerifiedOnly && vm.Green > 0:
		vm.FormTx = strconv.FormatUint(vm.Green, 10)
	case vm.Tip > 0 && !vm.E.S.VerifiedOnly:
		vm.FormTx = strconv.FormatUint(vm.Tip, 10)
	}
	s.render(w, r, http.StatusOK, envPageView(vm))
}

// ---------- a la vista fuera de Entornos ----------

// HomeEnv es un entorno en «Acerca de» de la portada.
type HomeEnv struct {
	Name   string
	Tx     uint64 // 0: todavía sin ningún despliegue correcto
	At     time.Time
	Behind int64
	Failed bool // el último intento falló
}

// homeEnvs son los entornos para la portada; nil para quien no ve los despliegues. Un fallo aquí no tumba la portada.
func (s *Server) homeEnvs(ctx context.Context, ref ProjectRef, u *store.User, st Status) []HomeEnv {
	if s.deploys == nil || u == nil || !s.deploys.CanView(ctx, actorOf(u), ref.Project) {
		return nil
	}
	list, err := s.deploys.Overview(ctx, ref.Project, st.Tip)
	if err != nil {
		slog.WarnContext(ctx, "despliegues: no se pudo leer para la portada", "error", err)
		return nil
	}
	out := make([]HomeEnv, 0, len(list))
	for _, e := range list {
		h := HomeEnv{Name: e.Name, Behind: e.Behind, Failed: e.Failed != nil}
		if e.Current != nil {
			h.Tx, h.At = e.Current.Tx, e.Current.FinishedAt
		}
		out = append(out, h)
	}
	return out
}

// envChips pone junto a su @N, en el Tronco, los entornos que están exactamente ahí. Solo para quien ve los despliegues.
func (s *Server) envChips(ctx context.Context, ref ProjectRef, u *store.User, marks map[uint64][]ui.MarkerChip) {
	if s.deploys == nil || u == nil || !s.deploys.CanView(ctx, actorOf(u), ref.Project) {
		return
	}
	at, err := s.deploys.At(ctx, ref.Project)
	if err != nil {
		slog.WarnContext(ctx, "despliegues: no se pudo leer para el tronco", "error", err)
		return
	}
	for tx, names := range at {
		for _, name := range names {
			marks[tx] = append(marks[tx], ui.MarkerChip{Name: name, Kind: "entorno"})
		}
	}
}

// ---------- formularios ----------

// depDone vuelve a la página con el resultado. Un fallo va como aviso de peligro: con htmx la página (y lo escrito) se queda.
func (s *Server) depDone(w http.ResponseWriter, r *http.Request, to string, err error, ok string) {
	kind, msg := "ok", ok
	if err != nil {
		var e *deployments.Error
		if errors.As(err, &e) {
			kind, msg = "peligro", e.Msg
		} else {
			s.logErr(r, err)
			kind, msg = "peligro", "No se pudo completar. Es un fallo nuestro: comprueba la lista antes de repetirlo."
		}
	}
	s.avisoSet(w, kind, msg)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// envBack es la página desde la que se envió el formulario, si es de los entornos de este proyecto.
func envBack(r *http.Request, ref ProjectRef) string {
	all := ref.Base() + "/entornos"
	if v := r.FormValue("volver"); v == all || strings.HasPrefix(v, all+"/") && !strings.ContainsAny(v, "\r\n?#\\") {
		return v
	}
	return all
}

func (s *Server) envDeploy(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	to := ref.Base() + "/entornos/" + r.PathValue("name")
	tx, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(r.FormValue("cambio")), "@"), 10, 64)
	if err != nil || tx == 0 {
		s.depDone(w, r, to, &deployments.Error{Kind: deployments.KindInvalid, Msg: "El cambio tiene que ser un número de @N del tronco principal."}, "")
		return
	}
	s.landExists(ctx, ref, tx) // un @N recién entrado se indexa antes de apuntarlo
	d, err := s.deploys.Request(ctx, ref.Project, s.depWho(r, &u), deployments.Request{Environment: r.PathValue("name"), Tx: tx, LogURL: r.FormValue("registro"), Note: r.FormValue("nota")})
	msg := "Apuntado. Está autorizado: aplícalo y marca cómo terminó."
	if d.State == deployments.StateRequested {
		msg = "Pedido. Espera el visto bueno de otra persona."
	}
	s.depDone(w, r, to, err, msg)
}

func (s *Server) envRollback(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	d, err := s.deploys.Rollback(r.Context(), ref.Project, s.depWho(r, &u), r.PathValue("name"))
	msg := "Pedida la vuelta a @" + strconv.FormatUint(d.Tx, 10) + ". La aplica el guion de despliegue."
	if d.State == deployments.StateRequested {
		msg = "Pedida la vuelta a @" + strconv.FormatUint(d.Tx, 10) + ". Espera el visto bueno de otra persona."
	}
	s.depDone(w, r, envBack(r, ref), err, msg)
}

// deploymentID es el identificador de la ruta; si no vale, ya respondió.
func (s *Server) deploymentID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) deploymentState(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.deploymentID(w, r)
	if !ok {
		return
	}
	to := r.FormValue("estado")
	_, err := s.deploys.SetState(r.Context(), ref.Project, s.depWho(r, &u), id, to, "", "")
	s.depDone(w, r, envBack(r, ref), err, "Despliegue marcado como "+strings.ReplaceAll(to, "_", " ")+".")
}

func (s *Server) deploymentCancel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.deploymentID(w, r)
	if !ok {
		return
	}
	_, err := s.deploys.SetState(r.Context(), ref.Project, s.depWho(r, &u), id, deployments.StateCancelled, "", "")
	s.depDone(w, r, envBack(r, ref), err, "Despliegue cancelado.")
}

func (s *Server) deploymentDecide(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.deploymentID(w, r)
	if !ok {
		return
	}
	var approve bool
	switch r.FormValue("que") {
	case "aprobar":
		approve = true
	case "rechazar":
	default:
		s.depDone(w, r, envBack(r, ref), &deployments.Error{Kind: deployments.KindInvalid, Msg: "Elige aprobar o rechazar."}, "")
		return
	}
	_, err := s.deploys.Decide(r.Context(), ref.Project, s.depWho(r, &u), id, approve, r.FormValue("nota"))
	msg := "Rechazado."
	if approve {
		msg = "Visto bueno dado."
	}
	s.depDone(w, r, envBack(r, ref), err, msg)
}

// ---------- ajustes ----------

func (s *Server) envSettings(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "entornos", "Entornos")
	if !ok {
		return
	}
	envs, err := s.deploys.Environments(r.Context(), ref.Project)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, envSettingsView(EnvSettingsVM{ProjectSettingsVM: base, Envs: envs}))
}

func (s *Server) envSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	to := ref.Base() + "/ajustes/entornos"
	position := 0
	if raw := strings.TrimSpace(r.FormValue("orden")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			s.depDone(w, r, to, &deployments.Error{Kind: deployments.KindInvalid, Msg: "El orden va de 0 a 999."}, "")
			return
		}
		position = n
	}
	in := deployments.EnvironmentInput{Name: r.FormValue("nombre"), URL: r.FormValue("direccion"), Position: position,
		PeopleOnly: r.FormValue("quien") == "elegidas", NeedsApproval: r.FormValue("aprobacion") == "1", VerifiedOnly: r.FormValue("verificados") == "1",
		Deployers: strings.FieldsFunc(r.FormValue("personas"), func(c rune) bool { return c == ',' || c == ' ' || c == '\n' || c == '\r' || c == '\t' })}
	who := s.depWho(r, &u)
	// «Crear» no pisa uno que ya existe con ese nombre.
	if r.FormValue("nuevo") == "1" {
		if _, err := s.deploys.Environment(r.Context(), ref.Project, in.Name); err == nil {
			s.depDone(w, r, to, &deployments.Error{Kind: deployments.KindConflict, Msg: "Ya hay un entorno con ese nombre. Cámbialo en su propio formulario."}, "")
			return
		}
	}
	env, created, err := s.deploys.SaveEnvironment(r.Context(), ref.Project, who, in)
	msg := "Entorno " + env.Name + " guardado."
	if created {
		msg = "Entorno " + env.Name + " creado."
	}
	s.depDone(w, r, to, err, msg)
}

func (s *Server) envRemove(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	name := r.PathValue("name")
	err := s.deploys.RemoveEnvironment(r.Context(), ref.Project, s.depWho(r, &u), name)
	s.depDone(w, r, ref.Base()+"/ajustes/entornos", err, "Entorno "+name+" quitado. Su historial se conserva.")
}
