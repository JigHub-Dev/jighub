package proposals

// Lo que le falta a una propuesta para unirse, en una sola lista: la que enseñan la página, la API, MCP y `jh propuesta falta`.
// Aquí no hay reglas propias: cada punto pregunta a la misma función que decide al unir (MergeSeen). Es solo para la vista de
// una propuesta: hace varias consultas y no se llama por fila de una lista.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Estado de un punto de la lista.
const (
	NeedDone    = "done"    // cumplido
	NeedMissing = "missing" // falta: alguien tiene que hacer algo, o hay que esperar
	NeedBlocked = "blocked" // bloquea: algo está mal y hay que arreglarlo antes
)

// MergeNeed es un punto de la lista.
type MergeNeed struct {
	Key    string `json:"key"`
	State  string `json:"state"` // done | missing | blocked
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Who    string `json:"who,omitempty"`    // quién puede resolverlo
	Action string `json:"action,omitempty"` // qué hacer
	// Optional: aunque no esté cumplido, no impide unir.
	Optional bool `json:"optional,omitempty"`
}

// ToMerge es la lista de una propuesta para quien la mira.
type ToMerge struct {
	Number  int    `json:"number"`
	Version int    `json:"version"`
	State   string `json:"state"` // open | draft | merged | closed
	// Ready: quien pregunta puede unirla ahora.
	Ready bool        `json:"ready"`
	Items []MergeNeed `json:"items"`
}

// Pending son los puntos sin cumplir.
func (t ToMerge) Pending() []MergeNeed {
	var out []MergeNeed
	for _, n := range t.Items {
		if n.State != NeedDone {
			out = append(out, n)
		}
	}
	return out
}

// Asker es quien pide la lista. Sus permisos los decide quien llama, con lo mismo que usa para unir.
type Asker struct {
	User    store.User // cero: sin sesión
	Member  bool       // miembro del proyecto (authz.MembersOnly)
	CanLand bool       // permiso de unir, ya con los límites de su token
	Gate    string     // por qué jighub no le deja meter cambios ahora (tokens.PuedeEntrar); "" si deja
}

const (
	whoAuthor = "quien la propuso o alguien que pueda unir"
	whoLander = "alguien que pueda escribir en el proyecto"
)

// draftStop y pendingStop son dos de las negativas de mergeable.
func draftStop(pr Proposal) error {
	if pr.Draft {
		return fail("La propuesta #%d es un borrador: quien la subió tiene que marcarla «Lista para revisión» antes de unirla.", pr.Number)
	}
	return nil
}

func pendingStop(pr Proposal) error {
	if pr.PendingApproval != "" {
		return fail("La propuesta #%d ya está en jig esperando la aprobación de una zona protegida: entrará sola cuando se apruebe.", pr.Number)
	}
	return nil
}

// ToMerge dice lo que le falta a pr para unirse. checks son las comprobaciones que ya devolvió Checks (nil si no se pudieron
// calcular). No autoriza nada: quien llama ya comprobó que who puede leer el proyecto.
func (s *Service) ToMerge(ctx context.Context, p store.Project, pr Proposal, who Asker, checks []Check) (ToMerge, error) {
	out := ToMerge{Number: pr.Number, Version: pr.Rev, State: pr.Visible(), Items: []MergeNeed{}}
	add := func(n MergeNeed) { out.Items = append(out.Items, n) }
	switch pr.State {
	case StateMerged:
		add(MergeNeed{Key: "state", State: NeedDone, Title: fmt.Sprintf("Ya entró al tronco como @%d", pr.MergedTx)})
		return out, nil
	case StateClosed:
		n := MergeNeed{Key: "state", State: NeedBlocked, Title: "Está cerrada sin unir", Who: whoAuthor, Action: "Reábrela."}
		if s.TakesNew(ctx, p) != nil { // solo recibe: reabrirla se niega
			n.Detail, n.Who, n.Action = authz.ReceiveOnlyPhrase, "quien mantiene el origen", "Lleva el cambio al origen: aquí no se puede reabrir."
		}
		add(n)
		return out, nil
	}
	byName := map[string]Check{}
	for _, c := range checks {
		byName[c.Name] = c
	}

	if draftStop(pr) != nil {
		add(MergeNeed{Key: "draft", State: NeedMissing, Title: "Es un borrador", Who: "@" + pr.Author.Handle + " o alguien que pueda unir",
			Action: "Márcala «Lista para revisión»."})
	} else {
		add(MergeNeed{Key: "draft", State: NeedDone, Title: "Lista para revisión"})
	}

	if pr.Below != 0 {
		if err := s.needChain(ctx, p, pr, add); err != nil {
			return out, err
		}
	}

	if err := s.needDependencies(ctx, pr, add); err != nil {
		return out, err
	}

	needApplies(byName, pr, add)
	needVerification(byName, pr, add)

	if pendingStop(pr) != nil {
		add(MergeNeed{Key: "zone", State: NeedMissing, Title: "Espera la aprobación de una zona protegida",
			Detail: approvalDetail(authz.MembersOnly(who.Member, pr.PendingBy), authz.MembersOnly(who.Member, pr.PendingApproval)),
			Who:    "quien pueda aprobar la zona y no haya puesto nada en la propuesta",
			Action: "Se decide en «Aprobaciones»; si se aprueba, entra sola."})
	}

	if (who.CanLand || who.User.Kind != "" && s.ActsForAuthor(ctx, who.User.ID, pr)) && s.NeedsRunApproval(ctx, p, pr) {
		add(MergeNeed{Key: "run_approval", State: NeedMissing, Optional: true, Title: "Sus pruebas no se han aprobado", Who: whoLander,
			Action: "Lo hace una persona, no un agente: mira los cambios y aprueba correr las pruebas desde la página de la propuesta, o con «jh propuesta aprobar-pruebas». Unirla también las aprueba."})
	}

	if err := s.needReview(ctx, p, pr, who, add); err != nil {
		return out, err
	}

	need, open, err := s.openThreads(ctx, p, pr.Number)
	switch {
	case err != nil:
		return out, err
	case need && open > 0:
		add(MergeNeed{Key: "threads", State: NeedMissing, Title: "Conversaciones sin resolver", Detail: unresolvedText(open),
			Who: "quien abrió cada hilo o quien revisa", Action: "Atiende cada hilo, contéstalo y resuélvelo."})
	case need:
		add(MergeNeed{Key: "threads", State: NeedDone, Title: "Conversaciones resueltas"})
	}

	if err := s.needAnalysis(ctx, p, pr, who, add); err != nil {
		return out, err
	}

	if p.ArchivedAt.Valid {
		add(MergeNeed{Key: "archived", State: NeedBlocked, Title: "El proyecto está archivado", Detail: "Es de solo lectura.",
			Who: "quien administra el proyecto", Action: "Hay que sacarlo del archivo."})
	}
	s.needOpenDoor(ctx, p, who, add)
	s.needBlocked(ctx, p, who, add) // falta_puerta.go
	s.needZones(ctx, p, pr, who, add)
	if byName["aplica"].State == "ok" { // si no entra limpia, ya sale en «applies»
		s.needSpace(ctx, p, pr, who, add)
		s.needTrunkCopy(ctx, p, pr, who, add)
	}
	if !s.DelegatesAuthor(ctx, p) {
		add(MergeNeed{Key: "act_as", State: NeedBlocked, Title: "La instalación no puede unir", Detail: ActAsMessage,
			Who: "quien administra la instalación", Action: "Tiene que dar a jighub el permiso act_as en jig."})
	}
	if who.CanLand {
		// Sin `title`, unir se niega si el de ahora lo puso quien no puede unir (titleSeen).
		switch err := s.titleSeen(ctx, p, pr, ""); {
		case errors.Is(err, ErrTitleChanged):
			add(MergeNeed{Key: "title", State: NeedMissing, Optional: true, Title: "Revisa el título antes de unir", Detail: err.Error(),
				Who: "quien la una", Action: "Comprueba que sea el que quieres en la historia. La web ya lo manda al unir; en jh va en `--titulo` y en la API en `title`."})
		case err != nil:
			return out, err
		}
	}
	if err := s.needMerger(ctx, p, pr, who, add); err != nil {
		return out, err
	}

	out.Ready = true
	for _, n := range out.Items {
		if n.State != NeedDone && !n.Optional {
			out.Ready = false
		}
	}
	return out, nil
}

// needChain es el orden de la cadena: inOrder es la regla.
func (s *Service) needChain(ctx context.Context, p store.Project, pr Proposal, add func(MergeNeed)) error {
	why := s.inOrder(ctx, pr)
	if why != nil && !IsUserError(why) {
		slog.WarnContext(ctx, "propuestas: no se pudo comprobar la de debajo", "propuesta", pr.Number, "error", why)
		add(MergeNeed{Key: "chain", State: NeedMissing, Title: "No se pudo comprobar la de debajo",
			Detail: "No se pudo mirar si sigue en el tronco: hasta saberlo no se une.", Who: whoAuthor, Action: "Vuelve a mirar en unos segundos."})
		return nil
	}
	c, err := s.Chain(ctx, p, pr)
	if err != nil {
		return err
	}
	switch {
	case why != nil && c.Reverted != 0:
		add(MergeNeed{Key: "chain", State: NeedBlocked, Title: fmt.Sprintf("#%d, de debajo, se revirtió", c.Reverted), Detail: why.Error(), Who: whoAuthor,
			Action: fmt.Sprintf("Vuelve a meter lo de #%d o quita esta de la cadena.", c.Reverted)})
	case why != nil && c.Orphan:
		add(MergeNeed{Key: "chain", State: NeedBlocked, Title: "La de debajo se cerró sin entrar", Detail: why.Error(), Who: whoAuthor,
			Action: fmt.Sprintf("Reabre #%d o quita esta de la cadena.", pr.Below)})
	case why != nil:
		action := fmt.Sprintf("Primero hay que unir #%d.", pr.Below)
		switch {
		case c.Failed != "":
			action += " Esta no se pudo poner al día sola: ponla al día a mano."
		case c.Stale:
			action += " Esta se pone al día sola."
		}
		add(MergeNeed{Key: "chain", State: NeedMissing, Title: fmt.Sprintf("Va encima de #%d", pr.Below), Detail: why.Error(),
			Who: "quien pueda unir #" + fmt.Sprint(pr.Below), Action: action})
	case c.Updating:
		add(MergeNeed{Key: "chain", State: NeedMissing, Optional: true, Title: "Poniéndose al día", Detail: c.Status, Who: whoAuthor,
			Action: "Se pone al día sola: espera."})
	case c.Status != "":
		add(MergeNeed{Key: "chain", State: NeedMissing, Optional: true, Title: "Falta ponerla al día", Detail: c.Status, Who: whoAuthor,
			Action: "Ponla al día con la punta."})
	default:
		add(MergeNeed{Key: "chain", State: NeedDone, Title: "La de debajo ya entró"})
	}
	return nil
}

// needDependencies es aquello de lo que depende (depende.go): dependencyStop es la regla. Sin dependencias no sale.
func (s *Service) needDependencies(ctx context.Context, pr Proposal, add func(MergeNeed)) error {
	list, err := s.depRows(ctx, dependsOnQuery, pr.ID)
	if err != nil || len(list) == 0 {
		return err
	}
	if err := s.markReverted(ctx, list, s.jigReverts()); err != nil {
		slog.WarnContext(ctx, "propuestas: no se pudo leer de jig lo revertido", "propuesta", pr.Number, "error", err)
		add(MergeNeed{Key: "depends", State: NeedMissing, Title: "No se pudo comprobar aquello de lo que depende",
			Detail: "No se pudo mirar si sigue en el tronco: hasta saberlo no se une.", Who: whoAuthor, Action: "Vuelve a mirar en unos segundos."})
		return nil
	}
	unmet := Dependencies{DependsOn: list}.Unmet()
	why := dependencyStop(pr.Number, unmet)
	if why == nil {
		add(MergeNeed{Key: "depends", State: NeedDone, Title: "Ya entró aquello de lo que depende (" + depNumbers(list) + ")"})
		return nil
	}
	n := MergeNeed{Key: "depends", State: NeedMissing, Title: "Depende de " + depNumbers(unmet), Detail: why.Error(),
		Who: "quien pueda unir " + depNumbers(unmet), Action: "Primero hay que unir " + depNumbers(unmet) + "."}
	for _, d := range unmet {
		switch d.State {
		case StateClosed:
			n.Action = fmt.Sprintf("Reabre #%d o quita la dependencia.", d.Number)
		case StateReverted:
			n.Title = fmt.Sprintf("#%d, de la que depende, se revirtió", d.Number)
			n.Action = fmt.Sprintf("Vuelve a meter lo de #%d o quita la dependencia.", d.Number)
		default:
			continue
		}
		n.State, n.Who = NeedBlocked, whoAuthor
		if d.Protected { // quitarla no le toca a quien propuso (removalStop)
			n.Who = "quien pueda unir"
		}
		break
	}
	add(n)
	return nil
}

// needApplies sale de la comprobación «aplica», calculada con el mismo plan que la unión.
func needApplies(byName map[string]Check, pr Proposal, add func(MergeNeed)) {
	c := byName["aplica"]
	switch c.State {
	case "ok":
		add(MergeNeed{Key: "applies", State: NeedDone, Title: "Entra limpia en el tronco"})
	case "fail":
		var paths []string
		for _, x := range c.Clashes {
			paths = append(paths, x.Path)
		}
		detail := c.Detail
		if len(paths) > 0 {
			detail = "Choca en " + strings.Join(paths, ", ") + "."
		}
		add(MergeNeed{Key: "applies", State: NeedBlocked, Title: "Choca con el tronco", Detail: detail, Who: "@" + pr.Author.Handle, Action: NextStep})
	case "info":
		add(MergeNeed{Key: "applies", State: NeedBlocked, Title: "Nada que unir", Detail: c.Detail, Who: whoAuthor, Action: "Ciérrala."})
	default:
		add(MergeNeed{Key: "applies", State: NeedMissing, Optional: true, Title: "No se pudo comprobar si entra limpia", Detail: c.Detail,
			Action: "Vuelve a mirar en unos segundos."})
	}
}

// needVerification sale de la verificación previa del tronco corto. Mientras no falle, no impide unir a mano.
func needVerification(byName map[string]Check, pr Proposal, add func(MergeNeed)) {
	c, ok := byName["verde"]
	if !ok || strings.Contains(c.Detail, authz.ReceiveOnlyPhrase) { // solo recibe: no hay resultado que esperar ni nada que unir
		return
	}
	n := MergeNeed{Key: "verification", Title: c.Title, Detail: c.Detail}
	switch c.State {
	case "ok":
		n.State = NeedDone
	case "fail":
		n.State, n.Who, n.Action = NeedBlocked, "@"+pr.Author.Handle, "Arregla lo que falla y sube una versión nueva."
	case "info": // nadie la está probando: no hay resultado que esperar
		n.State, n.Optional, n.Action = NeedMissing, true, "Se puede unir sin él."
	default:
		n.State, n.Optional, n.Action = NeedMissing, true, "Espera el resultado; se puede unir sin él."
		// Nadie la prueba, o no correrá hasta que alguien lo apruebe (otro punto de la lista): no hay qué esperar.
		if strings.Contains(c.Detail, jigd.NadiePrueba) || strings.Contains(c.Detail, noTrunkRole) {
			n.Action = "Se puede unir sin él."
		}
	}
	add(n)
}

// needReview son los veredictos: lo que mira reviewGate.
func (s *Service) needReview(ctx context.Context, p store.Project, pr Proposal, who Asker, add func(MergeNeed)) error {
	st, err := s.ReviewState(ctx, p, pr)
	if err != nil {
		return err
	}
	if st.Required {
		if why := st.unapproved(); why != "" {
			add(MergeNeed{Key: "approval", State: NeedMissing, Title: "Falta el visto bueno", Detail: why,
				Who: "alguien que pueda escribir en el proyecto y no haya puesto nada en la propuesta", Action: "Pide una revisión."})
		} else {
			add(MergeNeed{Key: "approval", State: NeedDone, Title: "Tiene el visto bueno"})
		}
	}
	if len(st.Blocking) == 0 {
		add(MergeNeed{Key: "changes", State: NeedDone, Title: "Nadie pide cambios"})
		return nil
	}
	n := MergeNeed{Key: "changes", State: NeedBlocked, Title: "Cambios pedidos", Detail: "Hay cambios pedidos por " + handles(st.Blocking) + ".",
		Who: handles(st.Blocking), Action: "Atiende lo pedido, sube una versión y pide que vuelvan a opinar."}
	if st.vetoed(false) == "" { // sin visto bueno exigido: decide overridable
		var ask *ErrChangesRequested
		_, err := overridable(ctx, who.User, st)
		switch {
		case who.User.Kind == "agent":
			n.Detail += " Un agente no puede unir por encima de ellos, tampoco con motivo."
		case who.CanLand && errors.As(err, &ask):
			n.Action += " O únela igualmente diciendo por qué (en jh, `--motivo`; en la API, `override_reason`)."
		}
	}
	add(n)
	return nil
}

// needOpenDoor es si el tronco (y la cuenta) admiten cambios ahora: congelado u horario.
func (s *Service) needOpenDoor(ctx context.Context, p store.Project, who Asker, add func(MergeNeed)) {
	why := who.Gate
	if why == authz.ReceiveOnlyPhrase { // no es un freno que se levante: esperar o pedir que «abran» no sirve
		add(MergeNeed{Key: "frozen", State: NeedBlocked, Title: "Aquí no se puede unir: el proyecto solo recibe", Detail: why,
			Who: "quien mantiene el origen", Action: "Lleva el cambio al origen y cierra la propuesta."})
		return
	}
	if why == "" {
		err := s.thaw(ctx, p)
		var shut *jigd.ClosedGate
		switch {
		case err == nil:
			return
		case !errors.As(err, &shut):
			add(MergeNeed{Key: "frozen", State: NeedMissing, Optional: true, Title: "No se pudo comprobar si el tronco admite cambios",
				Action: "Vuelve a mirar en unos segundos."})
			return
		}
		if why = shut.Motivo; !who.CanLand { // el motivo es para quien puede entrar cambios
			why = ""
		}
	}
	add(MergeNeed{Key: "frozen", State: NeedBlocked, Title: "Ahora no se pueden meter cambios en el tronco", Detail: why,
		Who: "quien administra el proyecto", Action: "Espera a que se abra o pide que lo abran."})
}

// needMerger es quién la tiene que unir: el permiso de quien mira y la revisión exigida (ReviewVeto).
func (s *Service) needMerger(ctx context.Context, p store.Project, pr Proposal, who Asker, add func(MergeNeed)) error {
	need, err := s.reviewRequired(ctx, p)
	if err != nil {
		return err
	}
	other := "alguien que pueda escribir en el proyecto"
	if need {
		other = "una persona que pueda escribir en el proyecto y no haya puesto nada en la propuesta"
	}
	n := MergeNeed{Key: "merger", State: NeedMissing, Who: other}
	if !who.CanLand {
		n.Title, n.Detail, n.Action = "La tiene que unir otra persona", "Tú no puedes unirla.", "Pide que la revisen y la unan."
		add(n)
		return nil
	}
	veto, err := s.ReviewVeto(ctx, p, who.User, pr)
	if err != nil {
		return err
	}
	if veto == "" {
		add(MergeNeed{Key: "merger", State: NeedDone, Title: "Puedes unirla"})
		return nil
	}
	n.Title, n.Action = "La tiene que unir otra persona", "Pídele que la una."
	n.Detail = "El proyecto exige revisión y tú pusiste algo en la propuesta."
	if who.User.Kind == "agent" {
		n.Detail = "El proyecto exige revisión: la une una persona, no un agente."
	}
	add(n)
	return nil
}
