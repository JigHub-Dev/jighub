package esperapormi

// Cómo se contesta cada cosa. Aquí no se escribe nada: cada respuesta señala la ruta de la API, la orden de jh, la herramienta
// de /mcp y el formulario de la web que ya existen, y es esa ruta la que decide quién puede, qué confirma y qué anota. La API,
// jh y MCP solo se ofrecen si la credencial que pregunta alcanza el permiso de esa ruta; lo que pide una persona en la web
// (una sesión, a veces con su passkey) se ofrece solo como enlace y formulario.

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Answer es una respuesta posible.
type Answer struct {
	ID, Label string
	// Method y Path son la ruta de la API que la hace, y Body lo que ya se sabe de su cuerpo; vacíos si por la API no se puede.
	Method, Path string
	Body         map[string]any
	// Needs son los campos que ha de poner quien contesta, en el cuerpo o en el formulario.
	Needs []string
	// JH es la orden de jh y Tool la herramienta de /mcp que la hacen, si las hay.
	JH, Tool string
	// Form es el formulario de la web.
	Form *Form
	// Link es la página donde contestarlo, cuando desde fuera de ella no se puede.
	Link string
}

// Form es un POST de la web: sus campos fijos y, en Needs, cómo se llaman en él los que faltan.
type Form struct {
	Action string
	Fields map[string]string
	Needs  []string
}

func form(action string, fields map[string]string, needs ...string) *Form {
	return &Form{Action: action, Fields: fields, Needs: needs}
}

// answers son las respuestas de una cosa, la última siempre el enlace a su página.
func (s Service) answers(ctx context.Context, actor authz.Actor, p store.Project, t Thing, it porrevisar.Item) []Answer {
	web := "/" + t.Org + "/" + t.Project
	api := "/api/v1/projects/" + url.PathEscape(t.Org) + "/" + url.PathEscape(t.Project)
	proj := t.Org + "/" + t.Project
	may := func(act authz.Action) bool {
		return s.Authz != nil && s.Authz.Can(ctx, actor, act, authz.ProjectRes(p))
	}
	var out []Answer
	// add pone la respuesta; sin allowed, pierde lo que la credencial no alcanza y se queda con el formulario.
	add := func(allowed bool, a Answer) {
		if !allowed {
			a.Method, a.Path, a.Body, a.JH, a.Tool = "", "", nil, "", ""
			if a.Form == nil {
				return
			}
		}
		out = append(out, a)
	}
	human := actor.IsHuman()
	n, tx := strconv.Itoa(it.Number), strconv.FormatUint(it.Tx, 10)

	switch it.Kind {
	case porrevisar.KindQuestion, porrevisar.KindProceeded:
		// Contestar es de una persona con sesión en la web: no hay ruta de la API.
		action := web + "/preguntas/" + it.ID
		if it.Kind == porrevisar.KindProceeded {
			out = append(out, Answer{ID: "visto", Label: labelSeen, Form: form(action, map[string]string{"visto": "si"})})
			break
		}
		for i, o := range it.More().Options {
			k := strconv.Itoa(i + 1)
			out = append(out, Answer{ID: "opcion " + k, Label: textos.EsperaOpcion.T(ctx, short(o)), Form: form(action, map[string]string{"opcion": k})})
		}
		out = append(out, Answer{ID: "responder", Label: labelAnswer, Needs: []string{"text"}, Form: form(action, nil, "respuesta")})

	case porrevisar.KindApproval:
		q, flag := "", ""
		if it.Trunk != "" {
			q, flag = "?trunk="+url.QueryEscape(it.Trunk), " --tronco "+it.Trunk
		}
		fields := map[string]string{}
		if it.Trunk != "" {
			fields["destino"] = it.Trunk
		}
		route := api + "/approvals/" + url.PathEscape(it.Approval)
		action := web + "/aprobaciones/" + url.PathEscape(it.Approval)
		add(may(authz.ProjectApprove) && may(authz.ProjectLand), Answer{ID: "aprobar", Label: labelApprove, Method: "POST", Path: route + "/approve" + q,
			JH: "jh aprobar " + proj + " " + it.Approval + flag, Form: form(action+"/aprobar", fields)})
		add(may(authz.ProjectApprove), Answer{ID: "rechazar", Label: labelReject, Method: "POST", Path: route + "/reject" + q, Needs: []string{"reason"},
			JH: "jh rechazar " + proj + " " + it.Approval + flag + " --motivo T", Form: form(action+"/rechazar", fields, "motivo")})

	case porrevisar.KindDeploy:
		// El visto bueno se da en la web, por la API siempre contesta que no.
		action := web + "/despliegues/" + it.Deployment + "/decidir"
		approve := form(action, map[string]string{"que": "aprobar"})
		if it.Retires { // además hay que mandar qué se retira (`retira`), y eso solo lo pone la página que lo enseña
			approve.Needs = []string{"retira"}
		}
		out = append(out,
			Answer{ID: "aprobar", Label: labelApprove, Form: approve},
			Answer{ID: "rechazar", Label: labelReject, Needs: []string{"note"}, Form: form(action, map[string]string{"que": "rechazar"}, "nota")})

	case porrevisar.KindAsked, porrevisar.KindVeto, porrevisar.KindSince, porrevisar.KindFree, KindOutside:
		if it.Kind == KindOutside {
			add(may(authz.ProjectComment), Answer{ID: "contestar", Label: labelReply, Method: "POST", Path: api + "/proposals/" + n + "/comments",
				Needs: []string{"body"}, JH: "jh propuesta comentar " + proj + " " + n + " --texto T", Tool: "comment"})
		}
		route, action := api+"/proposals/"+n+"/verdicts", web+"/propuestas/"+n+"/veredicto"
		version := strconv.Itoa(it.Rev)
		comment := may(authz.ProjectComment)
		command := "jh propuesta revisar " + proj + " " + n + " --version " + version
		add(comment, Answer{ID: "aprobar", Label: labelOK, Method: "POST", Path: route, Body: map[string]any{"version": it.Rev, "verdict": "approve"},
			JH: command + " --visto-bueno", Tool: "review_proposal", Form: form(action, map[string]string{"version": version, "veredicto": "approve"})})
		add(comment, Answer{ID: "pedir_cambios", Label: labelChanges, Method: "POST", Path: route, Needs: []string{"body"},
			Body: map[string]any{"version": it.Rev, "verdict": "request_changes"}, JH: command + " --pide-cambios --texto T", Tool: "review_proposal",
			Form: form(action, map[string]string{"version": version, "veredicto": "request_changes"}, "texto")})
		if it.Kind == porrevisar.KindAsked {
			add(comment, Answer{ID: "no_me_toca", Label: labelDecline, Method: "DELETE", Path: api + "/review-queue?proposal=" + n,
				JH: "jh espera-por-mi quitarme " + proj + " " + n, Tool: "decline_review", Form: form(web+"/por-revisar/quitarme", map[string]string{"propuesta": n})})
		}

	case KindFix, KindClash, KindFailed:
		// Si salió de un derivado que quien pregunta puede leer, la orden que sube otra versión. Lo demás, desde su página o con
		// jig: aquí, contestar.
		if cmd := s.nextVersion(ctx, actor, p, it.Number); cmd != "" {
			out = append(out, Answer{ID: "subir_version", Label: labelNewRev, JH: cmd})
		}
		add(may(authz.ProjectComment), Answer{ID: "contestar", Label: labelAnswer, Method: "POST", Path: api + "/proposals/" + n + "/comments",
			Needs: []string{"body"}, JH: "jh propuesta comentar " + proj + " " + n + " --texto T", Tool: "comment"})

	case porrevisar.KindChange:
		route, action := api+"/changes/"+tx+"/reviews", web+"/cambio/"+tx+"/revision"
		command := "jh revisar " + proj + " @" + tx
		add(may(authz.ProjectLand), Answer{ID: "ok", Label: labelOK, Method: "POST", Path: route, Body: map[string]any{"state": "ok"},
			JH: command + " --ok", Tool: "answer_review", Form: form(action, map[string]string{"estado": "ok"})})
		add(may(authz.ProjectLand), Answer{ID: "reparo", Label: labelConcern, Method: "POST", Path: route, Body: map[string]any{"state": "concern"},
			Needs: []string{"body"}, JH: command + " --reparo --texto T", Tool: "answer_review", Form: form(action, map[string]string{"estado": "concern"}, "body")})
		add(may(authz.ProjectComment), Answer{ID: "no_me_toca", Label: labelDecline, Method: "DELETE", Path: api + "/review-queue?change=" + tx,
			JH: "jh espera-por-mi quitarme " + proj + " @" + tx, Tool: "decline_review", Form: form(web+"/por-revisar/quitarme", map[string]string{"cambio": tx})})

	case porrevisar.KindHeld:
		if held, revert := heldTx(it); revert {
			// Deshacer se confirma viendo antes qué se deshace.
			c := strconv.FormatUint(held, 10)
			add(human && may(authz.ProjectLand), Answer{ID: "ver_reversion", Label: labelPreview, Method: "POST", Path: api + "/changes/" + c + "/revert",
				Body: map[string]any{"dry_run": true}, Needs: []string{"motive"}, JH: "jh revertir " + proj + " @" + c})
			break
		}
		route, action := api+"/held/"+url.PathEscape(it.ID), web+"/en-espera/"+url.PathEscape(it.ID)
		add(may(authz.ProjectSettings), Answer{ID: "aprobar", Label: labelApprove, Method: "POST", Path: route + "/approve",
			JH: "jh primeras aprobar " + proj + " " + it.ID, Form: form(action+"/aprobar", nil)})
		add(may(authz.ProjectSettings), Answer{ID: "rechazar", Label: labelReject, Method: "POST", Path: route + "/reject",
			JH: "jh primeras rechazar " + proj + " " + it.ID, Form: form(action+"/rechazar", nil)})

	case porrevisar.KindBrake:
		brake, agent, _ := strings.Cut(it.ID, " ")
		switch brake {
		case "parada":
			out = append(out, Answer{ID: "reanudar", Label: labelResume, Form: form(web+"/enjambre/reanudar", nil)})
		case "reparto":
			add(human && may(authz.ProjectLand), Answer{ID: "reanudar", Label: labelResume, Method: "DELETE", Path: api + "/queue/pause",
				JH: "jh cola reanudar " + proj, Tool: "queue_pause", Form: form(web+"/issues/cola/reparto", map[string]string{"accion": "reanudar"})})
		case "cortacircuitos":
			add(human && may(authz.ProjectSettings), Answer{ID: "habilitar", Label: labelEnable, Method: "POST", Path: api + "/queue/breaker/resume",
				Body: map[string]any{"agent": agent}, JH: "jh cola habilitar " + proj + " " + agent,
				Form: form(web+"/issues/cola/habilitar", map[string]string{"agente": agent})})
		}
		// El presupuesto y los frenos de un agente se levantan en su página.

	case porrevisar.KindTries:
		add(human && may(authz.ProjectLand), Answer{ID: "devolver", Label: labelRetry, Method: "POST", Path: api + "/queue/retry",
			Body: map[string]any{"numbers": []int{it.Number}}, JH: "jh cola devolver " + proj + " " + n, Tool: "queue_retry",
			Form: form(web+"/issues/cola/devolver", map[string]string{"n": n})})

	case porrevisar.KindCapped, porrevisar.KindNoAgent:
		// En la cola manda una persona (también con su token).
		allowed := human && may(authz.ProjectLand)
		route, action := api+"/issues/"+n+"/queue", web+"/issues/"+n+"/cola"
		if it.Kind == porrevisar.KindCapped {
			add(allowed, Answer{ID: "cambiar_tope", Label: labelCap, Method: "PUT", Path: route + "/cap", Needs: []string{"max_tokens", "max_minutes"},
				JH: "jh cola tope " + proj + " " + n + " --tokens N --minutos N", Tool: "queue_update",
				Form: form(action, map[string]string{"accion": "tope"}, "tokens", "minutos")})
			add(allowed, Answer{ID: "quitar_tope", Label: labelUncap, Method: "PUT", Path: route + "/cap", Body: map[string]any{"max_tokens": 0, "max_minutes": 0},
				JH: "jh cola tope " + proj + " " + n + " --sin-tope", Tool: "queue_update", Form: form(action, map[string]string{"accion": "tope"})})
		}
		add(allowed, Answer{ID: "sacar", Label: labelDequeue, Method: "DELETE", Path: route, JH: "jh cola sacar " + proj + " " + n,
			Tool: "queue_update", Form: form(action, map[string]string{"accion": "sacar"})})

	case porrevisar.KindHelpOffer:
		id := strings.TrimPrefix(it.ID, it.Kind+" ")
		route, action := api+"/help-offers/"+url.PathEscape(id), web+"/ofrecimientos/"+url.PathEscape(id)+"/responder"
		allowed := may(authz.ProjectSettings)
		add(allowed, Answer{ID: "contestar", Label: labelReply, Method: "POST", Path: route + "/reply", Needs: []string{"text"},
			JH: "jh proyecto ofrecimiento-contestar " + proj + " " + id + " T", Tool: "answer_help_offer", Form: form(action, nil, "texto")})
		// Aceptar o rechazar es de una persona.
		add(allowed && human, Answer{ID: "aceptar", Label: labelAccept, Method: "POST", Path: route + "/decision",
			Body: map[string]any{"decision": "aceptar"}, JH: "jh proyecto ofrecimiento-aceptar " + proj + " " + id, Tool: "answer_help_offer",
			Form: form(action, map[string]string{"decision": "aceptar"})})
		add(allowed && human, Answer{ID: "rechazar", Label: labelReject, Method: "POST", Path: route + "/decision",
			Body: map[string]any{"decision": "rechazar"}, JH: "jh proyecto ofrecimiento-rechazar " + proj + " " + id, Tool: "answer_help_offer",
			Form: form(action, map[string]string{"decision": "rechazar"})})

	case porrevisar.KindSuggestion:
		route := api + "/wiki/suggestions/" + n
		allowed := may(authz.ProjectWiki) && may(authz.ProjectLand)
		// Aceptar pide la versión de la página que se miró (base_rev): no se rellena, para que nadie acepte sin haberla visto. Por
		// eso en la web no hay formulario, solo su página.
		add(allowed, Answer{ID: "aceptar", Label: labelAccept, Method: "POST", Path: route + "/accept", Needs: []string{"base_rev"},
			JH: "jh pagina sugerencia aceptar " + proj + " " + n + " --version V", Tool: "wiki_suggestion_resolve"})
		add(allowed, Answer{ID: "rechazar", Label: labelReject, Method: "POST", Path: route + "/reject", Needs: []string{"reason"},
			JH: "jh pagina sugerencia rechazar " + proj + " " + n + " --motivo M", Tool: "wiki_suggestion_resolve",
			Form: form(web+"/wiki/-/sugerencias/"+n+"/rechazar", nil, "motivo")})

	case porrevisar.KindSaysStuck:
		// Un recado es de una persona: con token, además, con el permiso de parar agentes.
		tokenOK := actor.Token == nil || s.Authz != nil && s.Authz.Can(ctx, actor, authz.AccountSessions, authz.UserRes(actor.ID))
		add(human && tokenOK, Answer{ID: "recado", Label: labelErrand, Method: "POST", Path: api + "/errands", Body: map[string]any{"agent": it.Author},
			Needs: []string{"text"}, JH: "jh recado mandar " + proj + " --agente " + it.Author + " --texto T",
			Form: form(web+"/enjambre/recados", map[string]string{"agente": it.Author}, "texto")})

	case porrevisar.KindIncident:
		if !it.More().Mine { // ya tomado: no hay nada que volver a tomar
			add(may(authz.ProjectLand), Answer{ID: "tomar", Label: labelClaim, Method: "POST", Path: api + "/incidents/" + n + "/claim",
				JH: "jh incidente tomar " + proj + " " + n, Tool: "update_incident", Form: form(web+"/verificacion/incidente/"+n+"/tomar", nil)})
		}
	}
	return append(out, Answer{ID: "abrir", Label: labelOpen, Link: t.Path})
}

// nextVersion es la orden de jh que sube otra versión de una propuesta propia desde su derivado; vacía si no salió de uno, no
// se puede o no se pudo leer.
func (s Service) nextVersion(ctx context.Context, actor authz.Actor, p store.Project, number int) string {
	if s.Props == nil || s.Authz == nil {
		return ""
	}
	pr, err := s.Props.Get(ctx, p, number)
	if err != nil || pr.Source == nil {
		return ""
	}
	u, err := s.Q.GetUser(ctx, actor.ID)
	if err != nil {
		return ""
	}
	o := s.Props.OriginOf(ctx, p, pr, &u, func(ctx context.Context, act authz.Action, d store.Project) bool {
		if !s.Authz.Can(ctx, actor, act, authz.ProjectRes(d)) {
			return false
		}
		if d.Visibility == authz.VisPublic {
			return true
		}
		shut, err := s.Authz.SSOShutsToken(ctx, actor, d.OrgID)
		return err == nil && !shut
	})
	if o == nil {
		return ""
	}
	return o.NextVersion
}
