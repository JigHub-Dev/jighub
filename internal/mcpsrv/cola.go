package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
)

// La cola de trabajo para agentes: poner y sacar un issue (solo una persona), tomar el siguiente y renovar o soltar lo tomado.
// Todo lo decide /api/v1.

type takeIssueInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; sin él, el siguiente de cualquiera de tus proyectos"`
	Agent   string `json:"agent,omitempty" jsonschema:"tu JIG_AGENT; con token de agente sobra"`
	// Lo declarado y Max solo reparten: no dan permisos.
	Can     []string `json:"can,omitempty" jsonschema:"lo que de verdad sabes hacer (go, css, sql…): lo que pida otra cosa no te toca"`
	Folders []string `json:"folders,omitempty" jsonschema:"carpetas en que trabajas (internal/web, docs…): un issue que toca otra no te toca"`
	MaxSize string   `json:"max_size,omitempty" jsonschema:"la talla más grande que quieres: pequeña, mediana o grande; sin él, cualquiera"`
	Level   string   `json:"level,omitempty" jsonschema:"bajo, medio o alto; sin decirlo no te toca ningún issue que pida nivel"`
	Max     int      `json:"max,omitempty" jsonschema:"si quieres menos issues a la vez que el tope del proyecto (3 si no lo cambió), cuántos"`
	Under   int      `json:"under,omitempty" jsonschema:"solo lo que cuelga de ese issue (el plan que repartiste); con project"`
}

func (s *session) takeIssue(ctx context.Context, in takeIssueInput) (string, error) {
	path := "/api/v1/user/queue/next"
	if in.Project != "" {
		base, err := projectPath(in.Project)
		if err != nil {
			return "", err
		}
		path = base + "/queue/next"
	}
	var got struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		Skipped []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"skipped"`
		Taken     bool       `json:"taken"`
		Number    int        `json:"number"`
		Agent     string     `json:"agent"`
		ExpiresAt *time.Time `json:"expires_at"`
		Brief     string     `json:"brief"`
		Holding   int        `json:"holding"`
		Limit     int        `json:"limit"`
		Held      int        `json:"clash_waiting"`
		Paused    string     `json:"paused"`
		Idle      []struct {
			Reason  string `json:"reason"`
			Count   int    `json:"count"`
			Numbers []int  `json:"numbers"`
		} `json:"idle"`
		Rules *struct {
			Labels  []string `json:"labels"`
			Folders []string `json:"folders"`
		} `json:"rules"`
	}
	body := map[string]any{"agent": in.Agent, "can": in.Can, "folders": in.Folders, "max_size": in.MaxSize, "level": in.Level, "max": in.Max}
	if in.Under != 0 {
		body["under"] = in.Under
	}
	if err := s.post(ctx, path, body, &got); err != nil {
		return "", err
	}
	if !got.Taken || got.ExpiresAt == nil {
		out := s.ficha("No hay ningún issue en la cola que puedas tomar ahora.")
		switch {
		case got.Paused != "": // lleva el motivo que escribió una persona
			out, _ = issues.VisibleLine(got.Paused)
		case got.Held > 0:
			out += fmt.Sprintf(s.dice(" Esperan %d que podrías tomar: otro está en sus carpetas. Vuelve a pedir más tarde."), got.Held)
		case len(got.Skipped) == 0 && len(got.Idle) == 0:
			out += s.dice(" Un issue entra en la cola solo cuando una persona lo pone desde su ficha o la lista.")
			if in.Project == "" { // sin ningún rol la respuesta es la misma que con las colas vacías
				out += s.ficha(queueOnlyMine)
			}
		}
		for _, x := range got.Idle {
			out += fmt.Sprintf("\n- %d %s (%s)", x.Count, x.Reason, numberList(x.Numbers))
		}
		for _, x := range got.Skipped {
			out += fmt.Sprintf(s.dice("\n%s/%s tiene algo, pero no te lo da: %s"), x.Org, x.Project, x.Reason)
		}
		if got.Rules != nil {
			rules := issues.QueueRules{Labels: got.Rules.Labels, Folders: got.Rules.Folders}
			out += s.dice("\nQuien responde por tu agente solo le deja tomar issues ") + rules.TextIn(idioma.Con(ctx, string(s.lang()))) + ". Declarar otra cosa no lo cambia."
		}
		if s.c.pr.Actor.Kind == "agent" && got.Paused == "" && got.Held == 0 {
			out += s.dice("\nSi te pidieron un issue concreto, léelo con get_issue y trabaja en él sin tomarlo. Si no sabes en qué trabajar, list_issues enseña los abiertos y ask_question se lo pregunta a quien responde por ti.")
		}
		return out, nil
	}
	where := ""
	if got.Project != "" {
		where = s.dice(" de ") + got.Org + "/" + got.Project
	}
	base := path
	if got.Project != "" {
		base = "/api/v1/projects/" + url.PathEscape(got.Org) + "/" + url.PathEscape(got.Project) + "/queue/next"
	}
	// El encargo ya trae lo escrito por otras personas entre sus marcas (issues.Brief).
	// Van antes del encargo: detrás de él va lo que escribieron otros. El encargo habla de jig y aquí puede no haberlo.
	steps := s.takenSteps(ctx, strings.TrimSuffix(base, "/queue/next"), got.Number)
	return fmt.Sprintf(s.dice("Tomaste el issue #%d%s como %s (llevas %d de %d). Es tuyo hasta %s: renueva con queue_update si necesitas más, o suéltalo (queue_update con action=release) si no puedes.\n%s\n\n%s"),
		got.Number, where, got.Agent, got.Holding, got.Limit, got.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"), steps, got.Brief), nil
}

// takenSteps es cómo se hace el encargo con herramientas. A quien no puede entrar cambios no se le manda a «jig land» ni a
// report_check, y se le dice que no suelte lo que ya propuso.
func (s *session) takenSteps(ctx context.Context, base string, number int) string {
	var p struct {
		Can []string `json:"can"`
	}
	// Sin poder leerlo, el texto de quien puede entrar, que ya dice qué pasa sin permiso.
	lands := s.get(ctx, base, &p) != nil || slices.Contains(p.Can, "project.land")
	var how string
	if lands {
		how = fmt.Sprintf(s.dice("Si no trabajas en una carpeta de jig, haz lo del encargo con herramientas: list_files o find_files y read_file para leer (dicen el @N); "+
			"write_files con base = ese @N y motive «qué hiciste, fixes #%d» para entrar (sin permiso de entrar queda como propuesta y el cierre lo confirma quien la une); report_check con lo que probaste "+
			"sobre el @N que entró; request_review si quieres que lo miren."), number)
	} else {
		how = fmt.Sprintf(s.dice("Aquí no puedes entrar cambios: donde el encargo dice «jig land», tú propones. Lee con list_files o find_files y read_file (dicen el @N) y escribe con "+
			"write_files, base = ese @N y motive «qué hiciste, fixes #%d»: queda como propuesta y el cierre lo confirma quien la une (síguela con get_review). Con la propuesta abierta el issue sigue siendo tuyo: no lo sueltes."), number)
	}
	return how + fmt.Sprintf(s.dice(" Si no sale, queue_update con action=release, tried y reason; si te quedas sin contexto o presupuesto a medias, además remaining y where. "+
		"Si la tarea está mal descrita, ya está hecha o pide una decisión, no la sueltes sin más (se la darían a otro): antes pregunta con ask_question (issue=%d, blocked=true) y luego suéltala."), number)
}

// queueOnlyMine dice, al pedir en todas las colas y no salir nada, que sin rol en un proyecto no hay de dónde repartir.
const queueOnlyMine = " Solo se reparte de los proyectos donde eres miembro (my_work los enseña): si no hay ninguno, pide a quien responde por ti un rol en uno."

type queueUpdateInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number" jsonschema:"número del issue tomado"`
	Action  string `json:"action" jsonschema:"add, remove o cap (solo token de persona), renew o release"`
	Agent   string `json:"agent,omitempty" jsonschema:"el nombre con que lo tomaste; con un token de agente sobra"`
	Reason  string `json:"reason,omitempty" jsonschema:"para release: por qué no salió o por qué lo sueltas (hasta 200 caracteres)"`
	Tried   string `json:"tried,omitempty" jsonschema:"para release, obligatorio: qué intentaste (hasta 500 caracteres); lo recibe quien lo vuelva a tomar. En renew: qué llevas hecho"`
	// Remaining hace de la suelta un relevo.
	Remaining string `json:"remaining,omitempty" jsonschema:"para release a medias (relevo) o renew: qué falta, hasta 500 caracteres"`
	Where     string `json:"where,omitempty" jsonschema:"para un relevo o renew: la carpeta o lote de jig donde vas (hasta 200 caracteres)"`
	Doing     string `json:"doing,omitempty" jsonschema:"para renew: en qué vas, en una línea para el enjambre"`
	Stuck     bool   `json:"stuck,omitempty" jsonschema:"para renew: no puedes seguir sin ayuda"`
	Brief     bool   `json:"brief,omitempty" jsonschema:"para renew: vuelve a darte el encargo, si perdiste el contexto"`
	Tokens    int64  `json:"tokens,omitempty" jsonschema:"para renew o release: tokens que llevas gastados en esta toma, en total; cuentan para el tope de la tarea"`
	// De aquí a Plan, solo para cap.
	MaxTokens  int64 `json:"max_tokens,omitempty" jsonschema:"para cap: tope de tokens declarados por tarea; 0 sin él"`
	MaxMinutes int   `json:"max_minutes,omitempty" jsonschema:"para cap: tope de minutos tomada; 0 sin él"`
	TakeAway   bool  `json:"take_away,omitempty" jsonschema:"para cap: al pasarse, quitársela contando un intento"`
	Plan       bool  `json:"plan,omitempty" jsonschema:"para cap: también para lo que cuelga del issue"`
	// De aquí abajo, solo para add.
	Priority string   `json:"priority,omitempty" jsonschema:"para add: alta, normal o baja; sin él, normal"`
	Needs    []string `json:"needs,omitempty" jsonschema:"para add: lo que hay que saber para tomarlo (go, css); sin el campo se queda como estaba y vacío lo quita"`
	Folders  []string `json:"folders,omitempty" jsonschema:"para add: carpetas que toca; sin el campo se quedan y vacío las quita"`
	Size     *string  `json:"size,omitempty" jsonschema:"para add: talla, pequeña, mediana o grande; sin el campo se queda y vacío la quita"`
	Level    *string  `json:"level,omitempty" jsonschema:"para add: nivel mínimo, bajo, medio o alto; sin el campo se queda y vacío lo quita"`
}

type queueHistoryInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number" jsonschema:"número del issue"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"el de la respuesta anterior, para seguir"`
}

func (s *session) queueHistory(ctx context.Context, in queueHistoryInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var got struct {
		Data []struct {
			Attempt   int       `json:"attempt"`
			Agent     string    `json:"agent"`
			By        string    `json:"by"`
			Outcome   string    `json:"outcome"`
			Tried     string    `json:"tried"`
			Why       string    `json:"why"`
			Relay     bool      `json:"relay"`
			Remaining string    `json:"remaining"`
			Where     string    `json:"where"`
			Erased    bool      `json:"erased"`
			EndedAt   time.Time `json:"ended_at"`
		} `json:"data"`
		Next     string `json:"next_cursor"`
		Reverted []struct {
			Tx        uint64    `json:"tx"`
			RevertTx  uint64    `json:"revert_tx"`
			Agent     string    `json:"agent"`
			Motive    string    `json:"motive"`
			Why       string    `json:"why"`
			At        time.Time `json:"at"`
			Tests     []string  `json:"tests"`
			MoreTests int       `json:"more_tests"`
			Files     []string  `json:"files"`
			MoreFiles int       `json:"more_files"`
			Output    string    `json:"output"`
			Cut       bool      `json:"output_truncated"`
			Missing   []string  `json:"missing"`
		} `json:"reverted"`
		RevertedTotal int `json:"reverted_total"`
	}
	if err := s.get(ctx, withCursor(fmt.Sprintf("%s/issues/%d/queue/attempts", base, in.Number), in.Cursor), &got); err != nil {
		return "", err
	}
	list := make([]issues.Attempt, len(got.Data))
	for k, x := range got.Data {
		list[k] = issues.Attempt{N: x.Attempt, Agent: x.Agent, By: x.By, Outcome: x.Outcome, Tried: x.Tried, Why: x.Why, Relay: x.Relay, Remaining: x.Remaining, Where: x.Where, Erased: x.Erased, EndedAt: x.EndedAt}
	}
	reverted := make([]issues.RevertedTry, len(got.Reverted))
	for k, x := range got.Reverted {
		reverted[k] = issues.RevertedTry{Tx: x.Tx, RevertTx: x.RevertTx, Agent: x.Agent, Motive: x.Motive, Why: x.Why, At: x.At, Tests: x.Tests,
			MoreTests: x.MoreTests, Files: x.Files, MoreFiles: x.MoreFiles, Output: x.Output, Cut: x.Cut, Missing: x.Missing}
	}
	if len(list) == 0 && len(reverted) == 0 {
		return fmt.Sprintf(s.dice("#%d no tiene intentos anteriores."), in.Number), nil
	}
	// Lo escrito por otros va entre las mismas marcas que en el encargo.
	say := idioma.Con(ctx, string(s.lang()))
	said := strings.TrimSpace(issues.AttemptsTextIn(say, list) + issues.RevertedTextIn(say, reverted, got.RevertedTotal))
	if got.Next != "" {
		said += fmt.Sprintf(s.dice("\n(hay más: repite con cursor=%q)"), got.Next)
	}
	return said, nil
}

func (s *session) queueUpdate(ctx context.Context, in queueUpdateInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := fmt.Sprintf("%s/issues/%d/queue/", base, in.Number)
	if s.c.pr.Actor.Kind == "agent" && (in.Action == "add" || in.Action == "remove" || in.Action == "cap") {
		return "", fmt.Errorf("«%s» solo lo hace una persona: un agente no puede con ningún permiso. Si hace falta, pídelo con ask_question (project=%s, issue=%d)", in.Action, in.Project, in.Number)
	}
	switch in.Action {
	case "cap":
		body := map[string]any{"max_tokens": in.MaxTokens, "max_minutes": in.MaxMinutes, "take_away": in.TakeAway, "plan": in.Plan}
		if err := s.call(ctx, http.MethodPut, path+"cap", body, nil); err != nil {
			return "", err
		}
		if in.MaxTokens == 0 && in.MaxMinutes == 0 {
			return fmt.Sprintf(s.dice("#%d ya no tiene tope."), in.Number), nil
		}
		return fmt.Sprintf(s.dice("#%d tiene tope. Los tokens son los que declare el agente: no es una medida ni corta su gasto."), in.Number), nil
	case "add":
		body := map[string]any{"priority": in.Priority, "needs": in.Needs, "folders": in.Folders, "size": in.Size, "level": in.Level}
		if err := s.call(ctx, http.MethodPut, strings.TrimSuffix(path, "/"), body, nil); err != nil {
			return "", err
		}
		return fmt.Sprintf(s.dice("#%d está en la cola. Si su texto cambia, no se reparte hasta que se vuelva a poner."), in.Number), nil
	case "remove":
		if err := s.call(ctx, http.MethodDelete, strings.TrimSuffix(path, "/"), nil, nil); err != nil {
			return "", err
		}
		return fmt.Sprintf(s.dice("#%d ya no está en la cola: nadie lo tomará. El issue sigue igual; add lo vuelve a poner."), in.Number), nil
	case "renew":
		var got struct {
			ExpiresAt          time.Time    `json:"expires_at"`
			CommentsSinceTaken int          `json:"comments_since_taken"`
			TextChanged        bool         `json:"text_changed"`
			Blocked            bool         `json:"blocked"`
			QueuePaused        bool         `json:"queue_paused"`
			PlanPaused         int          `json:"plan_paused"`
			ProgressNote       string       `json:"progress_note"`
			Brief              string       `json:"brief"`
			Cap                *queueCapOut `json:"cap"`
			TakenAway          bool         `json:"taken_away"`
		}
		body := map[string]any{"agent": in.Agent}
		if in.Tokens != 0 {
			body["tokens"] = in.Tokens
		}
		if in.Brief {
			body["brief"] = true
		}
		if in.Doing != "" || in.Stuck {
			body["doing"], body["stuck"] = in.Doing, in.Stuck
		}
		saved := ""
		if in.Tried != "" || in.Remaining != "" || in.Where != "" {
			body["done"], body["remaining"], body["where"] = in.Tried, in.Remaining, in.Where
			saved = s.dice(" Estado guardado: si se corta tu sesión, lo recibe quien lo tome; tú, con my_status.")
		}
		if err := s.post(ctx, path+"renew", body, &got); err != nil {
			return "", err
		}
		if got.CommentsSinceTaken > 0 {
			saved += fmt.Sprintf(s.dice(" Ojo: comentarios de otros desde que lo tomaste: %d. Léelos con get_issue antes de seguir."), got.CommentsSinceTaken)
		}
		if got.TextChanged {
			saved += s.dice(" Ojo: reescribieron su título o descripción: vuelve a leerlo con get_issue.")
		}
		if got.Blocked {
			saved += s.dice(" Ojo: ahora lo bloquea otro issue abierto.")
		}
		if got.QueuePaused {
			saved += s.dice(" El reparto de la cola está pausado: termina o suelta lo que tienes y no pidas más.")
		}
		if got.PlanPaused > 0 {
			saved += fmt.Sprintf(s.dice(" El plan #%d está en pausa: termina o suelta esto; de ese plan no habrá más."), got.PlanPaused)
		}
		if note, _ := issues.VisibleLine(got.ProgressNote); note != "" {
			saved += " " + note
		} else if in.Stuck && !got.TakenAway {
			saved += fmt.Sprintf(s.dice(" Quedó marcado como atascado: se ve en el enjambre y se avisa a quien responde por ti. Di qué necesitas con ask_question (issue=%d, blocked=true); cuando sigas, renew con doing y sin stuck."), in.Number)
		}
		if got.TakenAway {
			return fmt.Sprintf(s.dice("#%d se te ha quitado: pasó el tope de la tarea (%s). No sigas con él.%s"), in.Number, got.Cap.text(idioma.Con(ctx, string(s.lang()))), saved), nil
		}
		if got.Cap != nil {
			say := idioma.Con(ctx, string(s.lang()))
			saved += s.dice(" Tope de la tarea: ") + got.Cap.text(say) + ". " + textos.EncargoConsejoDelTope(say, got.Cap.Note)
		}
		if got.Brief != "" { // ya trae entre sus marcas lo que escribieron otros
			saved += "\n\n" + got.Brief
		}
		return fmt.Sprintf(s.dice("Plazo renovado: #%d es tuyo hasta %s.%s"), in.Number, got.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"), saved), nil
	case "release":
		// Sin nombre, a una persona que gestiona issues la API le deja soltar lo de cualquiera: un agente no hace eso.
		if in.Agent == "" && s.c.pr.Actor.Kind != "agent" {
			return "", errors.New("di en «agent» el nombre con que lo tomaste")
		}
		body := map[string]any{"agent": in.Agent, "reason": in.Reason, "tried": in.Tried}
		if in.Tokens != 0 {
			body["tokens"] = in.Tokens
		}
		if in.Remaining != "" || in.Where != "" {
			body["remaining"], body["where"] = in.Remaining, in.Where
		}
		if err := s.post(ctx, path+"release", body, nil); err != nil {
			// El «no» de la API dice qué contar, pero no en qué campo.
			var no *apiError
			if errors.As(err, &no) && no.Status == http.StatusUnprocessableEntity && (strings.TrimSpace(in.Reason) == "" || strings.TrimSpace(in.Tried) == "") {
				return "", fmt.Errorf("%w. Van en «reason» (por qué) y «tried» (qué intentaste), los dos", err)
			}
			return "", err
		}
		if in.Remaining != "" {
			return fmt.Sprintf(s.dice("Dejaste #%d de relevo: quien lo tome recibe tu nota. No lo pidas otra vez en esta sesión. Desde el cuarto relevo de un issue, cada uno gasta además un intento."), in.Number), nil
		}
		return fmt.Sprintf(s.dice("Soltaste #%d: vuelve a la cola."), in.Number), nil
	}
	return "", errors.New("«action» es add, remove, cap, renew o release; para decir que estás atascado, renew con stuck=true y doing")
}

// queueCapOut es el tope que contesta la API.
type queueCapOut struct {
	MaxTokens      int64  `json:"max_tokens"`
	MaxMinutes     int    `json:"max_minutes"`
	DeclaredTokens int64  `json:"declared_tokens"`
	Minutes        int    `json:"minutes"`
	Note           string `json:"note"`
}

func (c *queueCapOut) text(ctx context.Context) string {
	if c == nil {
		return ""
	}
	return issues.QueueCap{MaxTokens: c.MaxTokens, MaxMinutes: c.MaxMinutes, Tokens: c.DeclaredTokens, Elapsed: time.Duration(c.Minutes) * time.Minute}.TextIn(ctx)
}

// numberList escribe números de issue como «#3, #5».
func numberList(ns []int) string {
	out := make([]string, len(ns))
	for k, n := range ns {
		out[k] = "#" + strconv.Itoa(n)
	}
	return strings.Join(out, ", ")
}
