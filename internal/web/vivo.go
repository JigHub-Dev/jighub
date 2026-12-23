package web

import (
	"context"
	"net/http"
	"sync"
	"time"

	"jighub/internal/authz"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/tokens"
	"jighub/internal/web/ui"
)

// vivoDeps reúne lo de la capa en vivo y las notificaciones: el Hub que reparte avisos, el Bus que avisa a la web y el
// Watcher que sondea jigd. Se conecta con SetVivo después de crear el servidor; sin él las pantallas funcionan igual
// (sondeo de la franja) y solo faltan las notificaciones.
type vivoDeps struct {
	hub   *notify.Hub
	bus   *live.Bus
	watch *live.Watcher
	mail  bool // el correo saliente está configurado

	inboxBeat time.Duration // latido del flujo de «Para mirar»; 0 es inboxBeatDefault (lo acortan las pruebas)

	jigdNames sync.Map // uuid del proyecto → nombre en jigd (para olvidar sus datos guardados al llegar una señal)
	scripts   sync.Map // uuid del proyecto → scriptsRead, las tareas que esperan aprobación (enjambre_org.go)
}

// Keyring es el anillo de claves de firma (lo usa el emisor de tokens hacia jigd por red).
func (s *Server) Keyring() *tokens.Keyring { return s.keys }

// SetMail dice si el correo saliente está configurado (la pantalla de avisos lo explica).
func (s *Server) SetMail(on bool) {
	s.vivo.mail = on
	s.api.SetMail(on)
}

// SetVivo conecta la capa en vivo.
func (s *Server) SetVivo(h *notify.Hub, b *live.Bus, w *live.Watcher) {
	s.vivo.hub, s.vivo.bus, s.vivo.watch = h, b, w
	s.props.SetHub(h)
	s.deps.Hub = h
	if h != nil {
		s.claves.Hub = h // sin Hub se detecta igual, sin avisar
		s.budgets.Hub = h
	}
	if b != nil {
		b.Before = s.dropLive
	}
	s.watchAgentLimits(h, w)
	if h != nil {
		h.SetSink(s.bridge) // los webhooks reciben cada evento, con el reparto
		if b != nil {
			h.SetLive(b) // la web en vivo se entera al guardar y al terminar el reparto
		}
	}
	if w != nil {
		w.OnVerify = s.onVerify // issues: cerrar los `fixes` y reabrir al revertir
		w.OnTrunkVerify = s.onTrunkVerify
		if s.freeze != nil {
			w.OnTrunkLand = s.freeze.Landed // congelaciones: avisar de lo que entró con una en vigor
			w.OtherTrunksFrozen, w.OnOtherTrunkLand = s.freeze.OtherTrunksSince, s.freeze.LandedOn
		}
		w.OnRun = s.bridge.VerifyRun
		w.OnNow = s.recordNow   // enjambre_org.go
		w.OnState = s.propWatch // propuestas: aprobaciones de zona resueltas y comprobaciones al día
	}
}

// dropLive olvida lo que la web guardó de los datos vivos del proyecto (estado, enjambre, verificación, aprobaciones): llega una
// señal porque algo cambió, y la página que pida el fragmento enseguida debe verlo (el sondeo de antes lo arreglaba en el
// siguiente ciclo; con SSE no hay siguiente ciclo).
func (s *Server) dropLive(sg live.Signal) {
	name, ok := s.vivo.jigdNames.Load(sg.Project)
	if !ok {
		p, err := s.q.GetProjectByID(rls.Maintenance(context.Background(), "señal en vivo de un proyecto: se busca por id"), sg.Project)
		if err != nil {
			return
		}
		name = p.JigdProject
		s.vivo.jigdNames.Store(sg.Project, name)
	}
	j := name.(string)
	s.cache.drop("status:"+j, "swarm:"+j, "queue:"+j, "verifyfull:"+j, "runs:"+j+"#", "approvals:"+j, "refresh:"+j, "tests:"+j+"#", "fix:"+j+"#", "cov:"+j+"#")
}

// routesVivoGlobal registra las rutas personales (fuera de un proyecto).
func (s *Server) routesVivoGlobal(g *http.ServeMux) {
	g.HandleFunc("GET /para-mirar", s.needUser(s.inbox))
	g.HandleFunc("GET /para-mirar/vivo", s.needUser(s.inboxFragment))
	g.HandleFunc("GET /para-mirar/eventos", s.needUser(s.inboxSSE))
	g.HandleFunc("POST /para-mirar/{id}/hecho", s.needUser(s.inboxDone))
	g.HandleFunc("POST /para-mirar/{id}/posponer", s.needUser(s.inboxSnooze))
	g.HandleFunc("POST /para-mirar/{id}/despertar", s.needUser(s.inboxWake))
	g.HandleFunc("POST /para-mirar/{id}/no-leido", s.needUser(s.inboxUnread))
	g.HandleFunc("POST /para-mirar/{id}/guardar", s.needUser(s.inboxSave))
	g.HandleFunc("POST /para-mirar/{id}/silenciar", s.needUser(s.inboxMute))
	g.HandleFunc("POST /para-mirar/todo-hecho", s.needUser(s.inboxAllDone))
	g.HandleFunc("GET /ajustes/avisos", s.acct(s.avisosForm))
	g.HandleFunc("POST /ajustes/avisos", s.acct(s.avisosSave))
}

// routesVivoProject registra las pantallas vivas de un proyecto: Enjambre, Cola, Verificación y Aprobaciones.
func (s *Server) routesVivoProject(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/enjambre", s.project(s.swarm))
	p.HandleFunc("GET /{org}/{proj}/enjambre/vivo", s.project(s.swarmFragment))
	p.HandleFunc("GET /{org}/{proj}/enjambre/listo", s.project(s.swarmReady)) // listo.go
	p.HandleFunc("GET /{org}/{proj}/cola", s.project(s.queuePage))
	p.HandleFunc("GET /{org}/{proj}/cola/vivo", s.project(s.queueFragment))
	p.HandleFunc("GET /{org}/{proj}/verificacion", s.project(s.verify))
	p.HandleFunc("GET /{org}/{proj}/verificacion/vivo", s.project(s.verifyFragment))
	p.HandleFunc("GET /{org}/{proj}/verificacion/prueba", s.project(s.testHistoryPage)) // historia_prueba.go
	p.HandleFunc("GET /{org}/{proj}/verificacion/ruta", s.project(s.pathFailuresPage))  // pruebas_ruta.go
	p.HandleFunc("POST /{org}/{proj}/verificacion/incidente/{id}/tomar", s.project(s.claimIncident))
	p.HandleFunc("POST /{org}/{proj}/verificacion/cancelar", s.project(s.cancelVerify))
	p.HandleFunc("GET /{org}/{proj}/incidentes", s.project(s.incidentList))
	p.HandleFunc("GET /{org}/{proj}/incidentes/vivo", s.project(s.incidentListFragment))
	p.HandleFunc("GET /{org}/{proj}/incidentes/{id}", s.project(s.incidentPage))
	p.HandleFunc("GET /{org}/{proj}/incidentes/{id}/informe", s.project(s.incidentReport)) // incidentes_informe.go
	p.HandleFunc("POST /{org}/{proj}/incidentes/{id}/notas", s.project(s.addIncidentNote))
	p.HandleFunc("POST /{org}/{proj}/incidentes/{id}/soltar", s.project(s.releaseIncident))
	p.HandleFunc("POST /{org}/{proj}/incidentes/{id}/cola", s.project(s.queueIncident))    // incidente_cola.go
	p.HandleFunc("POST /{org}/{proj}/incidentes/cola-sola", s.project(s.incidentAutoSave)) // incidente_cola.go
	p.HandleFunc("POST /{org}/{proj}/incidentes/{id}/notas/{nota}/borrar", s.project(s.deleteIncidentNote))
	p.HandleFunc("GET /{org}/{proj}/estadisticas", s.project(s.stats))
	p.HandleFunc("GET /{org}/{proj}/gasto", s.project(s.tokenUsagePageShow)) // gasto.go
	p.HandleFunc("GET /{org}/{proj}/gasto.svg", s.usageBadge)                // gasto_imagen.go
	p.HandleFunc("POST /{org}/{proj}/gasto/imagen", s.project(s.writer(authz.ProjectVisibility, s.usageBadgeSave)))
	p.HandleFunc("GET /{org}/{proj}/enjambre/tropiezos", s.project(s.cutsPage))
	p.HandleFunc("POST /{org}/{proj}/enjambre/tropiezos/{id}/resuelto", s.project(s.resolveCut))
	p.HandleFunc("GET /{org}/{proj}/eventos", s.project(s.eventsSSE))
	// La insignia no pasa por s.project: un anónimo no debe ir a la pantalla de entrada, sino ver un 404 si no puede leerla.
	p.HandleFunc("GET /{org}/{proj}/insignia/verde.svg", s.statusBadge)
	p.HandleFunc("GET /{org}/{proj}/insignia/tarea/{archivo}", s.taskBadge)
	p.HandleFunc("GET /{org}/{proj}/insignia/version.svg", s.versionBadge) // insignia_proyecto.go
	p.HandleFunc("GET /{org}/{proj}/insignia/tareas.svg", s.startersBadge)
	p.HandleFunc("GET /{org}/{proj}/insignia/entorno/{archivo}", s.environmentBadge) // insignia_entorno.go
	p.HandleFunc("GET /{org}/{proj}/aprobaciones", s.project(s.approvals))
	p.HandleFunc("GET /{org}/{proj}/aprobaciones/vivo", s.project(s.approvalsFragment))
	p.HandleFunc("GET /{org}/{proj}/aprobaciones/historial", s.project(s.approvalsHistory))
	p.HandleFunc("GET /{org}/{proj}/aprobaciones/{id}/cambios", s.project(s.approvalChanges))
	p.HandleFunc("POST /{org}/{proj}/aprobaciones/{id}/aprobar", s.project(s.decideApproval(true)))
	p.HandleFunc("POST /{org}/{proj}/aprobaciones/{id}/rechazar", s.project(s.decideApproval(false)))
	p.HandleFunc("POST /{org}/{proj}/aprobaciones/{id}/retirar", s.project(s.withdrawApproval))
	p.HandleFunc("POST /{org}/{proj}/propuestas/{n}/retirar", s.project(s.withdrawProposal))
}

// statusStaticProps es la franja de estado sin sondeo propio: las pantallas vivas ya se sondean enteras.
func statusStaticProps(ref ProjectRef, st Status) ui.StatusProps {
	sp := statusProps(ref, st)
	sp.PollURL = ""
	return sp
}
