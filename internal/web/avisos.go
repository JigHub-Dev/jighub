package web

import (
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// mailKindLabels es mailKindTexts en español.
var mailKindLabels = func() map[notify.Kind]string {
	out := map[notify.Kind]string{}
	for k, t := range mailKindTexts {
		out[k] = t.En(idioma.ES)
	}
	return out
}()

// mailKindTexts dice cada tipo con la frase de los ajustes, en el orden de notify.MailKinds.
var mailKindTexts = map[notify.Kind]idioma.Texto{
	notify.KindQuestion:     textos.CuentasDatosTipoPreguntas,
	notify.KindRecurringOff: textos.CuentasDatosTipoRepetidos,
	notify.KindRuleOff:      textos.CuentasDatosTipoReglas,

	notify.KindApproval:   textos.CuentasDatosTipoAprobaciones,
	notify.KindIncident:   textos.CuentasDatosTipoIncidentes,
	notify.KindRevert:     textos.CuentasDatosTipoReversiones,
	notify.KindRepair:     textos.CuentasDatosTipoReparaciones,
	notify.KindStalled:    textos.CuentasDatosTipoParados,
	notify.KindStuck:      textos.CuentasDatosTipoColaLand,
	notify.KindStall:      textos.CuentasDatosTipoEnjambre,
	notify.KindProposal:   textos.CuentasDatosTipoPropuestas,
	notify.KindDeployment: textos.CuentasDatosTipoDespliegues,
	notify.KindTaskHold:   textos.CuentasDatosTipoTareasEsperan,
	notify.KindTaskFailed: textos.CuentasDatosTipoTareasFallan,
	notify.KindQueue:      textos.CuentasDatosTipoCola,
	notify.KindAgentLimit: textos.CuentasDatosTipoParadas,
	notify.KindAgentStuck: textos.CuentasDatosTipoAtascado,
	notify.KindBudget:     textos.CuentasDatosTipoPresupuesto,
	notify.KindHistory:    textos.CuentasDatosTipoHistoria,

	notify.KindAppRequest: textos.CuentasDatosTipoSolicitudes,
	notify.KindVisibility: textos.CuentasDatosTipoVisibilidad,
	notify.KindHeld:       textos.CuentasDatosTipoRetenidos,
}

// personalTexts dice cada categoría de lo dirigido a la persona, en el orden de notify.PersonalCategories.
var personalTexts = map[string]idioma.Texto{
	notify.CatMention: textos.CuentasDatosPersonalMencion,
	notify.CatReply:   textos.CuentasDatosPersonalRespuesta,
	notify.CatReview:  textos.CuentasDatosPersonalRevision,
	notify.CatMerge:   textos.CuentasDatosPersonalUnion,
	notify.CatInvite:  textos.CuentasDatosPersonalInvitacion,
	notify.CatExpiry:  textos.CuentasDatosPersonalCaducidad,
	notify.CatFollow:  textos.CuentasDatosPersonalSigo,
}

func (s *Server) avisosForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	vm := vcuentas.AvisosVM{Page: s.pageFor(w, r, u, textos.CuentasDatosAvisos.T(ctx), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx)}, vbase.Crumb{Label: textos.CuentasDatosAvisos.T(ctx)}), Digest: "nunca", Affected: true} // el correo de actividad nace apagado; los avisos de seguridad no se apagan
	var off []string
	// Sin poder leer lo guardado no se pinta el formulario: guardarlo pondría los valores por omisión en su lugar.
	switch pr, err := s.q.GetPrefs(ctx, u.ID); {
	case err == nil:
		vm.Email, vm.Immediate, vm.Digest, off, vm.QueueNew = pr.Email, pr.EmailImmediate, pr.Digest, pr.EmailOffKinds, pr.QueueNew
		vm.Affected = pr.AffectsOutside
	case !errors.Is(err, pgx.ErrNoRows):
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerAjustesTuyos.T(ctx), err.Error())
		return
	}
	for _, k := range notify.MailKinds {
		vm.MailKinds = append(vm.MailKinds, vcuentas.AvisosKind{Kind: string(k), Label: mailKindTexts[k].T(ctx), On: !slices.Contains(off, string(k))})
	}
	for _, c := range notify.PersonalCategories {
		vm.Personal = append(vm.Personal, vcuentas.AvisosKind{Kind: c, Label: personalTexts[c].T(ctx), On: !slices.Contains(off, c)})
	}
	vm.MailOn = s.vivo.Mail
	every, sched, err := notify.DaySettings(ctx, s.q, u.ID)
	if err != nil { // pintado con los valores por omisión, guardarlo apagaría el que tenía
		slog.WarnContext(ctx, "correo del resumen: preferencias", "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerAjustesTuyos.T(ctx), err.Error())
		return
	}
	vm.Every, vm.Hour, vm.Zone = every, sched.Hour, sched.Zone
	if vm.MailOn {
		if vm.Choices, err = s.todayChoices(ctx, u, sched.Projects); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerProyectos.T(ctx), err.Error())
			return
		}
	}
	pending, err := s.accounts.PendingNoticeEmail(ctx, c)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerAjustesTuyos.T(ctx), err.Error())
		return
	}
	vm.Pending = pending
	current := vm.Email
	if current == "" && u.Email != nil {
		current = *u.Email
	}
	rejected, err := s.q.ListSuppressedMail(ctx, []string{strings.ToLower(current), strings.ToLower(pending)})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerAjustesTuyos.T(ctx), err.Error())
		return
	}
	vm.Rejected = rejected
	vm.InstanceAdmin = u.IsInstanceAdmin
	projects, err := s.authz.VisibleProjects(ctx, actorOf(&u))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerProyectos.T(ctx), err.Error())
		return
	}
	levels := map[string]string{}
	subs, err := s.q.ListUserSubscriptions(ctx, u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerAjustesTuyos.T(ctx), err.Error())
		return
	}
	for _, sub := range subs {
		levels[sub.ProjectID.String()] = sub.Level
	}
	_, names := s.projectOpts(r, u)
	for _, p := range projects {
		lv := levels[p.ID.String()]
		if lv == "" {
			lv = "excepciones"
		}
		vm.Projects = append(vm.Projects, vcuentas.AvisosRow{ID: p.ID.String(), Name: names[p.ID], Level: lv})
	}
	if vm.Muted, err = s.q.ListMutedAgents(ctx, u.ID); err != nil {
		slog.ErrorContext(ctx, "avisos: no se pudieron leer los agentes silenciados", "error", err)
		vm.MutedUnread = true
	}
	s.render(w, r, http.StatusOK, vcuentas.AvisosPage(vm))
}

func (s *Server) avisosSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.CuentasDatosFormIlegible.T(ctx), err.Error())
		return
	}
	// Un correo mal escrito no tira los demás cambios: se guarda todo menos la dirección y se dice al final.
	email, badEmail := strings.TrimSpace(r.PostForm.Get("email")), false
	if email != "" {
		if a, err := mail.ParseAddress(email); err != nil {
			badEmail = true
		} else {
			email = a.Address
		}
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
	if badEmail {
		email = current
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
	if err != nil {
		s.finish(w, r, "/ajustes/avisos", err, "")
		return
	}
	for _, p := range projects {
		lv := r.PostForm.Get("nivel_" + p.ID.String())
		if lv == "excepciones" || lv == "todo" || lv == "silencio" {
			if err := s.q.SetSubscription(ctx, store.SetSubscriptionParams{UserID: u.ID, ProjectID: p.ID, Level: lv}); err != nil {
				s.finish(w, r, "/ajustes/avisos", err, "")
				return
			}
		}
	}
	for _, a := range r.PostForm["desilenciar"] {
		if err := s.q.UnmuteAgent(ctx, store.UnmuteAgentParams{UserID: u.ID, Agent: a}); err != nil {
			s.finish(w, r, "/ajustes/avisos", err, "")
			return
		}
	}
	if a := strings.TrimSpace(r.PostForm.Get("silenciar")); a != "" && len(a) <= 80 {
		if err := s.q.MuteAgent(ctx, store.MuteAgentParams{UserID: u.ID, Agent: a}); err != nil {
			s.finish(w, r, "/ajustes/avisos", err, "")
			return
		}
	}
	msg := textos.CuentasDatosGuardado.T(ctx)
	if !strings.EqualFold(email, current) {
		res, err := s.accounts.ChangeNoticeEmail(ctx, c, email, s.vivo.Mail)
		if err != nil {
			s.finish(w, r, "/ajustes/avisos", err, "")
			return
		}
		if res == accounts.NoticeEmailPending {
			msg = textos.CuentasDatosGuardadoDireccion.T(ctx)
		}
	}
	if badEmail {
		s.finish(w, r, "/ajustes/avisos", errString(textos.CuentasDatosCorreoInvalido.T(ctx)), "")
		return
	}
	s.finish(w, r, "/ajustes/avisos", nil, msg)
}
