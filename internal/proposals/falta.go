package proposals

// Lo que le falta a una propuesta para unirse, en una sola lista: la que enseñan la página, la API, MCP y `jh propuesta falta`.
// Aquí no hay reglas propias: cada punto pregunta a la misma función que decide al unir (MergeSeen). Es solo para la vista de
// una propuesta: hace varias consultas y no se llama por fila de una lista.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	// Paths son los archivos que chocan, en el punto «applies».
	Paths []string  `json:"paths,omitempty"`
	say   [4]saying // título, detalle, quién y qué hacer, para quien lo lee en otro idioma (In)
}

// needOf arma un punto con sus frases (nil: sin ese campo). Los campos salen en español e In los cambia por los del idioma de
// quien los lee.
func needOf(key, state string, title, detail, who, action saying) MergeNeed {
	return MergeNeed{Key: key, State: state, Title: title.es(), Detail: detail.es(), Who: who.es(), Action: action.es(),
		say: [4]saying{title, detail, who, action}}
}

func (n MergeNeed) optional() MergeNeed {
	n.Optional = true
	return n
}

// lit es una frase que no cambia con el idioma: un nombre, o lo que dijo jig.
func lit(s string) saying { return func(context.Context) string { return s } }

// errSaid es el texto de un error en el idioma de quien lo lee.
func errSaid(err error) saying { return func(ctx context.Context) string { return Mensaje(ctx, err) } }

// ToMerge es la lista de una propuesta para quien la mira.
type ToMerge struct {
	Number  int    `json:"number"`
	Version int    `json:"version"`
	State   string `json:"state"` // open | draft | merged | closed
	// Ready: quien pregunta puede unirla ahora.
	Ready bool        `json:"ready"`
	Items []MergeNeed `json:"items"`
	// NewVersionCommand: solo para quien la propuso desde un derivado que puede leer: la orden de jh que sube otra versión.
	NewVersionCommand string `json:"new_version_command,omitempty"`
}

// In es la lista en el idioma de quien la lee (la web y la API). Solo cambia lo que nadie reescribió después.
func (t ToMerge) In(ctx context.Context) ToMerge {
	es := idioma.Con(context.Background(), "es")
	items := slices.Clone(t.Items)
	for i := range items {
		n := &items[i]
		for j, field := range []*string{&n.Title, &n.Detail, &n.Who, &n.Action} {
			switch say := n.say[j]; {
			case say != nil && *field == say(es):
				*field = say(ctx)
			case say == nil && *field == whoLander: // analisis_umbrales.go lo pone a mano
				*field = textos.RevisionUnionQuienEscribe.T(ctx)
			}
		}
	}
	t.Items = items
	return t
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
	whoAuthor = "quien la propuso o alguien que pueda unir" // idioma: no (In lo traduce)
	whoLander = "alguien que pueda escribir en el proyecto" // idioma: no (In lo traduce)
)

// draftStop y pendingStop son dos de las negativas de mergeable.
func draftStop(pr Proposal) error {
	if pr.Draft {
		return diTexto1(textos.RevisionUnionFaltaBorradorError, pr.Number)
	}
	return nil
}

func pendingStop(pr Proposal) error {
	if pr.PendingApproval != "" {
		return diTexto1(textos.RevisionUnionFaltaZonaError, pr.Number)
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
		add(needOf("state", NeedDone, says1(textos.RevisionUnionYaEntroComo, pr.MergedTx), nil, nil, nil))
		return out, nil
	case StateClosed:
		n := needOf("state", NeedBlocked, says(textos.RevisionUnionCerradaSinUnir), nil, says(textos.RevisionUnionQuienAutor), says(textos.RevisionUnionReabrela))
		if s.TakesNew(ctx, p) != nil { // solo recibe: reabrirla se niega
			n = needOf("state", NeedBlocked, says(textos.RevisionUnionCerradaSinUnir), says(textos.RevisionUnionSoloRecibe), says(textos.RevisionUnionQuienOrigen), says(textos.RevisionUnionLlevaSinReabrir))
		}
		add(n)
		return out, nil
	}
	byName := map[string]Check{}
	for _, c := range checks {
		byName[c.Name] = c
	}

	if draftStop(pr) != nil {
		add(needOf("draft", NeedMissing, says(textos.RevisionUnionEsBorrador), nil, says1(textos.RevisionUnionAutorOQuienUne, pr.Author.Handle), says(textos.RevisionUnionMarcaLista)))
	} else {
		add(needOf("draft", NeedDone, says(textos.RevisionUnionListaParaRevision), nil, nil, nil))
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
	if c, ok := byName[checkUndoes]; ok {
		n := needOf("reverts", NeedMissing, says(textos.RevisionUnionDeshaceTitulo), func(ctx context.Context) string { return c.In(ctx).Detail }, authorResolves(pr), nil)
		add(n.optional())
	}
	needVerification(byName, pr, add)

	if pendingStop(pr) != nil {
		add(needOf("zone", NeedMissing, says(textos.RevisionUnionEsperaZona), approvalSaid(authz.MembersOnly(who.Member, pr.PendingBy), authz.MembersOnly(who.Member, pr.PendingApproval)), says(textos.RevisionUnionQuienZona), says(textos.RevisionUnionSeDecideEntra)))
	}

	// Donde nadie prueba no hay pruebas que aprobar: pedirlo manda a hacer algo que no cambia nada.
	nadie := slices.ContainsFunc(checks, func(c Check) bool { return strings.Contains(c.Detail, jigd.NadiePrueba) })
	if !nadie && (who.CanLand || who.User.Kind != "" && s.ActsForAuthor(ctx, who.User.ID, pr)) && s.NeedsRunApproval(ctx, p, pr) {
		n := needOf("run_approval", NeedMissing, says(textos.RevisionUnionPruebasSinAprobar), nil, says(textos.RevisionUnionQuienEscribe), says(textos.RevisionUnionAprobarPruebas))
		add(n.optional())
	}

	if err := s.needReview(ctx, p, pr, who, add); err != nil {
		return out, err
	}

	need, open, err := s.openThreads(ctx, p, pr.Number)
	switch {
	case err != nil:
		return out, err
	case need && open > 0:
		said := func(c context.Context) string { return unresolvedSaid(c, open) }
		add(needOf("threads", NeedMissing, says(textos.RevisionUnionHilosSin), said, says(textos.RevisionUnionHilosQuien), says(textos.RevisionUnionHilosAtiende)))
	case need:
		add(needOf("threads", NeedDone, says(textos.RevisionUnionHilosResueltos), nil, nil, nil))
	}

	if err := s.needAnalysis(ctx, p, pr, who, add); err != nil {
		return out, err
	}

	if p.ArchivedAt.Valid {
		add(needOf("archived", NeedBlocked, says(textos.RevisionUnionProyectoArchivado), says(textos.RevisionUnionSoloLectura), says(textos.RevisionUnionQuienAdministra), says(textos.RevisionUnionSacarDelArchivo)))
	}
	s.needOpenDoor(ctx, p, who, add)
	s.needBlocked(ctx, p, who, add) // falta_puerta.go
	s.needZones(ctx, p, pr, who, add)
	if byName["aplica"].State == "ok" { // si no entra limpia, ya sale en «applies»
		s.needSpace(ctx, p, pr, who, add)
		s.needTrunkCopy(ctx, p, pr, who, add)
	}
	if !s.DelegatesAuthor(ctx, p) {
		add(needOf("act_as", NeedBlocked, says(textos.RevisionUnionNoPuedeInstalacion), says(textos.RevisionUnionActAs), says(textos.RevisionUnionQuienInstalacion), says(textos.RevisionUnionDarActAs)))
	}
	if who.CanLand {
		// Sin `title`, unir se niega si el de ahora lo puso quien no puede unir (titleSeen).
		switch err := s.titleSeen(ctx, p, pr, ""); {
		case errors.Is(err, ErrTitleChanged):
			n := needOf("title", NeedMissing, says(textos.RevisionUnionRevisaTitulo), errSaid(err), says(textos.RevisionUnionQuienLaUna), says(textos.RevisionUnionCompruebaTitulo))
			add(n.optional())
		case err != nil:
			return out, err
		}
	}
	if err := s.needMerger(ctx, p, pr, who, add); err != nil {
		return out, err
	}
	if !who.CanLand {
		acts := who.User.Kind != "" && s.ActsForAuthor(ctx, who.User.ID, pr)
		out.onlyWhatTheyCan(acts, acts && who.Member && who.User.ID == pr.Author.ID)
	}

	out.Ready = true
	for _, n := range out.Items {
		if n.State != NeedDone && !n.Optional {
			out.Ready = false
		}
	}
	return out, nil
}

// onlyWhatTheyCan quita de la lista de quien no puede unir las órdenes que no puede cumplir: se le dice qué falta y quién lo
// resuelve. acts: la propuso o responde por el agente que la propuso. asks: además puede pedir revisión.
func (t *ToMerge) onlyWhatTheyCan(acts, asks bool) {
	drop := func(n *MergeNeed) { n.Action, n.say[3] = "", nil }
	for i := range t.Items {
		n := &t.Items[i]
		switch {
		case !acts && n.Key == "verification" && n.Optional: // sin decirlo, parecería que hace falta
			*n = needOf(n.Key, n.State, n.say[0], n.say[1], n.say[2], says(textos.RevisionUnionNoImpide)).optional()
		case !acts:
			drop(n)
			if n.Key == "merger" && n.State != NeedDone {
				other := n.say[2]
				*n = needOf("merger", NeedMissing, says(textos.RevisionUnionFaltaUnirla), nil, other, nil)
			}
		case n.Key == "run_approval" || n.Key == "act_as": // lo hace quien escribe o administra
			drop(n)
		case asks:
		case n.Key == "approval":
			drop(n)
		case n.Key == "merger" && n.State != NeedDone:
			*n = needOf("merger", NeedMissing, n.say[0], n.say[1], n.say[2], says(textos.RevisionUnionEsperaRevision))
		}
	}
}

// needChain es el orden de la cadena: inOrder es la regla.
func (s *Service) needChain(ctx context.Context, p store.Project, pr Proposal, add func(MergeNeed)) error {
	why := s.inOrder(ctx, pr)
	if why != nil && !IsUserError(why) {
		slog.WarnContext(ctx, "propuestas: no se pudo comprobar la de debajo", "propuesta", pr.Number, "error", why)
		add(needOf("chain", NeedMissing, says(textos.RevisionUnionDebajoNoComprobada), says(textos.RevisionUnionNoSeMiroTronco), says(textos.RevisionUnionQuienAutor), says(textos.RevisionUnionVuelveAMirar)))
		return nil
	}
	c, err := s.Chain(ctx, p, pr)
	if err != nil {
		return err
	}
	switch {
	case why != nil && c.Reverted != 0:
		add(needOf("chain", NeedBlocked, says1(textos.RevisionUnionDebajoRevertida, c.Reverted), errSaid(why), says(textos.RevisionUnionQuienAutor), says1(textos.RevisionUnionMeteOQuita, c.Reverted)))
	case why != nil && c.Orphan:
		add(needOf("chain", NeedBlocked, says(textos.RevisionUnionDebajoCerrada), errSaid(why), says(textos.RevisionUnionQuienAutor), says1(textos.RevisionUnionReabreOQuita, pr.Below)))
	case why != nil:
		action := says1(textos.RevisionUnionPrimeroUnir, pr.Below)
		switch {
		case c.Failed != "":
			action = followedBy(action, says(textos.RevisionUnionNoSePusoAlDia))
		case c.Stale:
			action = followedBy(action, says(textos.RevisionUnionSePoneSola))
		}
		add(needOf("chain", NeedMissing, says1(textos.RevisionUnionVaEncima, pr.Below), errSaid(why), says1(textos.RevisionUnionQuienPuedaUnirN, pr.Below), action))
	case c.Updating:
		add(needOf("chain", NeedMissing, says(textos.RevisionUnionPoniendose), c.StatusIn, says(textos.RevisionUnionQuienAutor), says(textos.RevisionUnionEsperaSola)).optional())
	case c.Status != "":
		add(needOf("chain", NeedMissing, says(textos.RevisionUnionFaltaAlDia), c.StatusIn, says(textos.RevisionUnionQuienAutor), says(textos.RevisionUnionPonlaAlDia)).optional())
	default:
		add(needOf("chain", NeedDone, says(textos.RevisionUnionDebajoEntro), nil, nil, nil))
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
		add(needOf("depends", NeedMissing, says(textos.RevisionUnionDepNoComprobada), says(textos.RevisionUnionNoSeMiroTronco), says(textos.RevisionUnionQuienAutor), says(textos.RevisionUnionVuelveAMirar)))
		return nil
	}
	unmet := Dependencies{DependsOn: list}.Unmet()
	why := dependencyStop(pr.Number, unmet)
	if why == nil {
		add(needOf("depends", NeedDone, says1(textos.RevisionUnionDepEntro, depNumbers(list)), nil, nil, nil))
		return nil
	}
	state := NeedMissing
	title, who := says1(textos.RevisionUnionDependeDe, depNumbers(unmet)), says1(textos.RevisionUnionQuienPuedaUnirLas, depNumbers(unmet))
	action := says1(textos.RevisionUnionPrimeroUnirLas, depNumbers(unmet))
	for _, d := range unmet {
		switch d.State {
		case StateClosed:
			action = says1(textos.RevisionUnionDepReabre, d.Number)
		case StateReverted:
			title = says1(textos.RevisionUnionDepRevertida, d.Number)
			action = says1(textos.RevisionUnionDepVuelve, d.Number)
		default:
			continue
		}
		state, who = NeedBlocked, says(textos.RevisionUnionQuienAutor)
		if d.Protected { // quitarla no le toca a quien propuso (removalStop)
			who = says(textos.RevisionUnionQuienPuedaUnir)
		}
		break
	}
	n := needOf("depends", state, title, errSaid(why), who, action)
	add(n)
	return nil
}

// needApplies sale de la comprobación «aplica», calculada con el mismo plan que la unión.
func needApplies(byName map[string]Check, pr Proposal, add func(MergeNeed)) {
	c := byName["aplica"]
	said := func(ctx context.Context) string { return c.In(ctx).Detail }
	switch c.State {
	case "ok":
		add(needOf("applies", NeedDone, says(textos.RevisionUnionEntraLimpia), nil, nil, nil))
	case "fail":
		var paths []string
		for _, x := range c.Clashes {
			paths = append(paths, x.Path)
		}
		detail := saying(said)
		if len(paths) > 0 {
			detail = says1(textos.RevisionUnionChocaEn, strings.Join(paths, ", "))
		}
		n := needOf("applies", NeedBlocked, says(textos.RevisionUnionChocaConTronco), detail, authorResolves(pr), says(textos.RevisionUnionSubeQueRepita))
		n.Paths = paths
		add(n)
	case "info":
		add(needOf("applies", NeedBlocked, says(textos.RevisionUnionNadaQueUnir), said, says(textos.RevisionUnionQuienAutor), says(textos.RevisionUnionCierrala)))
	default:
		add(needOf("applies", NeedMissing, says(textos.RevisionUnionNoComprobadoEntra), said, nil, says(textos.RevisionUnionVuelveAMirar)).optional())
	}
}

// needVerification sale de la verificación previa del tronco corto. Mientras no falle, no impide unir a mano.
func needVerification(byName map[string]Check, pr Proposal, add func(MergeNeed)) {
	c, ok := byName["verde"]
	if !ok || strings.Contains(c.Detail, authz.ReceiveOnlyPhrase) { // solo recibe: no hay resultado que esperar ni nada que unir
		return
	}
	title := func(ctx context.Context) string { return c.In(ctx).Title }
	detail := func(ctx context.Context) string { return c.In(ctx).Detail }
	var state string
	var who, action saying
	optional := false
	switch c.State {
	case "ok":
		state = NeedDone
	case "fail":
		state, who, action = NeedBlocked, authorResolves(pr), says(textos.RevisionUnionArreglaYSube)
	case "info": // nadie la está probando: no hay resultado que esperar
		state, optional, action = NeedMissing, true, says(textos.RevisionUnionUnirSinEl)
	default:
		state, optional, action = NeedMissing, true, says(textos.RevisionUnionEsperaResultado)
		// Nadie la prueba, o no correrá hasta que alguien lo apruebe (otro punto de la lista): no hay qué esperar.
		if strings.Contains(c.Detail, jigd.NadiePrueba) || strings.Contains(c.Detail, noTrunkRole) {
			action = says(textos.RevisionUnionUnirSinEl)
		}
	}
	n := needOf("verification", state, title, detail, who, action)
	n.Optional = optional
	add(n)
}

// needReview son los veredictos: lo que mira reviewGate.
func (s *Service) needReview(ctx context.Context, p store.Project, pr Proposal, who Asker, add func(MergeNeed)) error {
	st, err := s.ReviewState(ctx, p, pr)
	if err != nil {
		return err
	}
	if st.Required {
		if st.unapproved(ctx) != "" {
			add(needOf("approval", NeedMissing, says(textos.RevisionUnionFaltaElVisto), st.unapproved, says(textos.RevisionUnionQuienDaVisto), says(textos.RevisionUnionPideRevision)))
		} else {
			add(needOf("approval", NeedDone, says(textos.RevisionUnionTieneVisto), nil, nil, nil))
		}
	}
	if len(st.Blocking) == 0 {
		add(needOf("changes", NeedDone, says(textos.RevisionUnionNadiePide), nil, nil, nil))
		return nil
	}
	blocking := handles(st.Blocking)
	detail, action := says1(textos.RevisionUnionCambiosPor, blocking), says(textos.RevisionUnionLeeYCorrige)
	if pr.Source != nil {
		action = says(textos.RevisionUnionLeeYCorrigeDerivado)
	}
	if asked := st.changesAskedOn(); asked > 0 && asked < pr.Rev {
		detail = followedBy(detail, says2(textos.RevisionUnionPedidosSobre, asked, pr.Rev))
		action = says1(textos.RevisionUnionFaltaQueMire, blocking)
	}
	if st.vetoed(ctx, false) == "" { // sin visto bueno exigido: decide overridable
		var ask *ErrChangesRequested
		_, err := overridable(ctx, who.User, st)
		switch {
		case who.User.Kind == "agent":
			detail = followedBy(detail, says(textos.RevisionUnionAgenteNoPasa))
		case who.CanLand && errors.As(err, &ask):
			action = followedBy(action, says(textos.RevisionUnionUnelaConMotivo))
		}
	}
	n := needOf("changes", NeedBlocked, says(textos.RevisionUnionCambiosPedidos), detail, lit(blocking), action)
	add(n)
	return nil
}

// needOpenDoor es si el tronco (y la cuenta) admiten cambios ahora: congelado u horario.
func (s *Service) needOpenDoor(ctx context.Context, p store.Project, who Asker, add func(MergeNeed)) {
	why := who.Gate
	if why == authz.ReceiveOnlyPhrase { // no es un freno que se levante: esperar o pedir que «abran» no sirve
		add(needOf("frozen", NeedBlocked, says(textos.RevisionUnionAquiSoloRecibe), says(textos.RevisionUnionSoloRecibe), says(textos.RevisionUnionQuienOrigen), says(textos.RevisionUnionLlevaYCierra)))
		return
	}
	if why == "" {
		err := s.thaw(ctx, p)
		var shut *jigd.ClosedGate
		switch {
		case err == nil:
			return
		case !errors.As(err, &shut):
			add(needOf("frozen", NeedMissing, says(textos.RevisionUnionNoComprobadoAdmite), nil, nil, says(textos.RevisionUnionVuelveAMirar)).optional())
			return
		}
		if why = shut.Motivo; !who.CanLand { // el motivo es para quien puede entrar cambios
			why = ""
		}
	}
	add(needOf("frozen", NeedBlocked, says(textos.RevisionUnionTroncoNoAdmite), lit(why), says(textos.RevisionUnionQuienAdministra), says(textos.RevisionUnionEsperaAbran)))
}

// needMerger es quién la tiene que unir: el permiso de quien mira y la revisión exigida (ReviewVeto).
func (s *Service) needMerger(ctx context.Context, p store.Project, pr Proposal, who Asker, add func(MergeNeed)) error {
	need, err := s.reviewRequired(ctx, p)
	if err != nil {
		return err
	}
	other := says(textos.RevisionUnionQuienEscribe)
	if need {
		other = says(textos.RevisionUnionPersonaNoPuso)
	}
	if !who.CanLand {
		add(needOf("merger", NeedMissing, says(textos.RevisionUnionOtraPersona), says(textos.RevisionUnionTuNoPuedes), other, says(textos.RevisionUnionPideRevisenUnan)))
		return nil
	}
	veto, err := s.ReviewVeto(ctx, p, who.User, pr)
	if err != nil {
		return err
	}
	if veto == "" {
		add(needOf("merger", NeedDone, says(textos.RevisionUnionPuedesUnirla), nil, nil, nil))
		return nil
	}
	detail := says(textos.RevisionUnionExigeYPusiste)
	if who.User.Kind == "agent" {
		detail = says(textos.RevisionUnionExigeAgente)
	}
	add(needOf("merger", NeedMissing, says(textos.RevisionUnionOtraPersona), detail, other, says(textos.RevisionUnionPideleUnir)))
	return nil
}
