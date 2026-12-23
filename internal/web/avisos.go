package web

import (
	"net/http"
	"net/mail"
	"slices"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// AvisosKind es un tipo de aviso inmediato con su interruptor de correo.
type AvisosKind struct {
	Kind  string
	Label string
	On    bool
}

// mailKindLabels dice cada tipo con la frase de los ajustes, en el orden de notify.MailKinds.
var mailKindLabels = map[notify.Kind]string{
	notify.KindQuestion:     "Preguntas de tus agentes",
	notify.KindRecurringOff: "Issues que se repiten y se apagan solos",
	notify.KindRuleOff:      "Automatizaciones que se apagan solas",

	notify.KindApproval:   "Aprobaciones pendientes",
	notify.KindIncident:   "Incidentes sin dueño",
	notify.KindRevert:     "Reversiones de lo tuyo",
	notify.KindRepair:     "Reparaciones pendientes",
	notify.KindStalled:    "Agentes parados",
	notify.KindStuck:      "Cola de land atascada",
	notify.KindStall:      "El enjambre se atasca (alertas del proyecto)",
	notify.KindProposal:   "Propuestas",
	notify.KindDeployment: "Despliegues",
	notify.KindTaskHold:   "Tareas que esperan aprobación",
	notify.KindTaskFailed: "Tareas que fallan",
	notify.KindQueue:      "Issues que agotan sus intentos en la cola de agentes",
	notify.KindAgentLimit: "Agentes parados por un tope",
	notify.KindAgentStuck: "Un agente tuyo dice que está atascado",
	notify.KindBudget:     "Presupuesto de tokens cerca del tope o agotado",
	notify.KindHistory:    "Historia de git subida",

	notify.KindAppRequest: "Solicitudes de aplicaciones (dueños)",
	notify.KindVisibility: "Cambia quién puede ver algo que administras",
	notify.KindHeld:       "Textos de primera contribución que esperan tu aprobación",
}

// personalLabels dice cada categoría de lo dirigido a la persona, en el orden de notify.PersonalCategories.
var personalLabels = map[string]string{
	notify.CatMention: "Me mencionan",
	notify.CatReply:   "Me responden",
	notify.CatReview:  "Revisan algo mío o me piden revisar",
	notify.CatMerge:   "Se une algo mío",
	notify.CatInvite:  "Me invitan a una organización o a un proyecto",
	notify.CatExpiry:  "Va a caducar un token o una credencial que administro",
	notify.CatFollow:  "Hay novedades en algo que sigo",
}

// AvisosRow es un proyecto con el nivel de suscripción de la persona.
type AvisosRow struct {
	ID    string
	Name  string
	Level string
}

// AvisosVM es el dato de la pantalla de ajustes de avisos.
type AvisosVM struct {
	Page
	Email         string
	Immediate     bool
	Digest        string
	Projects      []AvisosRow
	Muted         []string
	MailOn        bool
	MailKinds     []AvisosKind
	Personal      []AvisosKind // lo dirigido a la persona: llega salvo que lo apague
	Pending       string       // dirección pedida y sin confirmar
	InstanceAdmin bool         // puede cambiar direcciones desde Administración, haya o no correo saliente
	Rejected      []string     // direcciones suyas que el servidor de correo rechaza: solo reciben los códigos de acceso
	QueueNew      bool         // avisar de trabajo nuevo en la cola de agentes
	Affected      bool         // avisar de propuestas que afectan a lo que mantiene
}

func (s *Server) avisosForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	vm := AvisosVM{Page: s.pageFor(w, r, u, "Avisos", "ajustes", Crumb{Label: "Ajustes"}, Crumb{Label: "Avisos"}), Digest: "nunca", Affected: true} // el correo de actividad nace apagado; los avisos de seguridad no se apagan
	var off []string
	if pr, err := s.q.GetPrefs(ctx, u.ID); err == nil {
		vm.Email, vm.Immediate, vm.Digest, off, vm.QueueNew = pr.Email, pr.EmailImmediate, pr.Digest, pr.EmailOffKinds, pr.QueueNew
		vm.Affected = pr.AffectsOutside
	}
	for _, k := range notify.MailKinds {
		vm.MailKinds = append(vm.MailKinds, AvisosKind{Kind: string(k), Label: mailKindLabels[k], On: !slices.Contains(off, string(k))})
	}
	for _, c := range notify.PersonalCategories {
		vm.Personal = append(vm.Personal, AvisosKind{Kind: c, Label: personalLabels[c], On: !slices.Contains(off, c)})
	}
	vm.MailOn = s.vivo.mail
	pending, err := s.accounts.PendingNoticeEmail(ctx, c)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus ajustes", err.Error())
		return
	}
	vm.Pending = pending
	current := vm.Email
	if current == "" && u.Email != nil {
		current = *u.Email
	}
	rejected, err := s.q.ListSuppressedMail(ctx, []string{strings.ToLower(current), strings.ToLower(pending)})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus ajustes", err.Error())
		return
	}
	vm.Rejected = rejected
	vm.InstanceAdmin = u.IsInstanceAdmin
	projects, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus proyectos", err.Error())
		return
	}
	levels := map[string]string{}
	if subs, err := s.q.ListUserSubscriptions(ctx, u.ID); err == nil {
		for _, sub := range subs {
			levels[sub.ProjectID.String()] = sub.Level
		}
	}
	_, names := s.projectOpts(r, u)
	for _, p := range projects {
		lv := levels[p.ID.String()]
		if lv == "" {
			lv = "excepciones"
		}
		vm.Projects = append(vm.Projects, AvisosRow{ID: p.ID.String(), Name: names[p.ID], Level: lv})
	}
	vm.Muted, _ = s.q.ListMutedAgents(ctx, u.ID)
	s.render(w, r, http.StatusOK, avisosPage(vm))
}

func (s *Server) avisosSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "Formulario ilegible", err.Error())
		return
	}
	email := strings.TrimSpace(r.PostForm.Get("email"))
	if email != "" {
		a, err := mail.ParseAddress(email)
		if err != nil {
			s.finish(w, r, "/ajustes/avisos", errString("Ese correo no parece válido."), "")
			return
		}
		email = a.Address
	}
	digest := r.PostForm.Get("resumen")
	if digest != "nunca" && digest != "hora" && digest != "dia" {
		digest = "dia"
	}
	var off []string
	for _, k := range notify.MailKinds {
		if r.PostForm.Get("correo_"+string(k)) != "on" {
			off = append(off, string(k))
		}
	}
	for _, c := range notify.PersonalCategories {
		if r.PostForm.Get("correo_"+c) != "on" {
			off = append(off, c)
		}
	}
	// La dirección se guarda aparte (ChangeNoticeEmail): el resto de ajustes no depende de que se pueda cambiar.
	current, err := s.accounts.NoticeEmail(ctx, c)
	if err != nil {
		s.finish(w, r, "/ajustes/avisos", err, "")
		return
	}
	// Antes de guardar nada: si cambia la dirección, hay que confirmar quién la cambia.
	if !strings.EqualFold(email, current) && !s.requireConfirmed(w, r, u) {
		return
	}
	if err := s.q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: u.ID, Email: current, EmailImmediate: r.PostForm.Get("inmediato") == "on", Digest: digest, EmailOffKinds: off}); err != nil {
		s.finish(w, r, "/ajustes/avisos", err, "")
		return
	}
	if err := s.q.SetQueueNewNotice(ctx, store.SetQueueNewNoticeParams{UserID: u.ID, Enabled: r.PostForm.Get("cola_nueva") == "on"}); err != nil {
		s.finish(w, r, "/ajustes/avisos", err, "")
		return
	}
	if err := s.q.SetAffectedNotice(ctx, store.SetAffectedNoticeParams{UserID: u.ID, Enabled: r.PostForm.Get("afectados") == "on"}); err != nil {
		s.finish(w, r, "/ajustes/avisos", err, "")
		return
	}
	projects, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err == nil {
		for _, p := range projects {
			lv := r.PostForm.Get("nivel_" + p.ID.String())
			if lv == "excepciones" || lv == "todo" || lv == "silencio" {
				_ = s.q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: u.ID, ProjectID: p.ID, Level: lv})
			}
		}
	}
	for _, a := range r.PostForm["desilenciar"] {
		_ = s.q.UnmuteAgent(ctx, store.UnmuteAgentParams{UserID: u.ID, Agent: a})
	}
	if a := strings.TrimSpace(r.PostForm.Get("silenciar")); a != "" && len(a) <= 80 {
		_ = s.q.MuteAgent(ctx, store.MuteAgentParams{UserID: u.ID, Agent: a})
	}
	msg := "Guardado."
	if !strings.EqualFold(email, current) {
		res, err := s.accounts.ChangeNoticeEmail(ctx, c, email, s.vivo.mail)
		if err != nil {
			s.finish(w, r, "/ajustes/avisos", err, "")
			return
		}
		if res == accounts.NoticeEmailPending {
			msg = "Guardado. La dirección cambia cuando abras el enlace que enviamos a la nueva; vale un día."
		}
	}
	s.finish(w, r, "/ajustes/avisos", nil, msg)
}
