package proposals

// Repartir una propuesta grande en varias pequeñas, por grupos de archivos. Cada grupo es una propuesta nueva con los cambios que
// ya estaban guardados (no se recalcula nada), y lo que no entra en ningún grupo se queda en la original como versión nueva; si no
// queda nada, la original se cierra. Todo va en una transacción: o salen todas o ninguna.
//
// Repartir no puede servir para saltarse nada:
//   - la autora de las nuevas es la de la original, y quien puso algo en la original cuenta como que puso algo en cada una
//     (`contributors`), así que nadie aprueba lo suyo por repartirlo; quien reparte también cuenta, como quien sube una versión;
//   - los vistos buenos no pasan a las nuevas; un «pedir cambios» vigente sí, con la misma credencial con la que se dio;
//   - las nuevas no heredan la aprobación de correr pruebas y sí las marcas que la exigen (token limitado, código de fuera);
//   - las nuevas dependen de lo mismo que la original, y quien dependía de ella depende también de las nuevas, con quién puso
//     cada dependencia (depende_heredar.go);
//   - cuentan en los topes de propuestas abiertas, de versiones al día y de espacio como si se abrieran a mano.
//
// Si traía un rango de otro proyecto, las partes (y lo que quede) conservan ese origen y van en un mismo grupo (`split_group`):
// para «Al día» el rango no está traído hasta que entran todas.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// MaxSplit es en cuántos grupos se reparte de una vez.
const MaxSplit = 10

// Los eventos que enlazan la original con las que salen de ella.
const (
	eventSplit     = "proposal_split"      // en la original: {into, closed}
	eventSplitFrom = "proposal_split_from" // en cada nueva: {from, changes_requested_by}
)

// SplitGroup es un grupo: la propuesta que saldrá y sus archivos. Una ruta acabada en «/» se lleva toda esa carpeta.
type SplitGroup struct {
	Title, Body string
	Paths       []string
}

// SplitInput es cómo se reparte. Version es la que se miraba; Chained pone cada grupo encima del anterior, en su orden.
type SplitInput struct {
	Version int
	Groups  []SplitGroup
	Chained bool
}

// SplitResult es lo que queda: la original, las nuevas en el orden de los grupos, las rutas que se quedan en la original y si se
// cerró por quedar vacía.
type SplitResult struct {
	Original  Proposal
	Into      []Proposal
	Remaining []string
	Closed    bool
}

// SplitFile es un archivo que se puede repartir (un renombrado va entero), con lo que pesa: para proponer los grupos.
type SplitFile struct {
	Path, OldPath, Op string
	Binary            bool
	Added, Removed    int
	Size              int64
}

// splitUnit es lo que solo se reparte junto: un archivo, o las dos mitades de un renombrado.
type splitUnit struct {
	changes []int
	keys    []string
}

func (u splitUnit) matches(path string) bool {
	if strings.HasSuffix(path, "/") {
		return slices.ContainsFunc(u.keys, func(k string) bool { return strings.HasPrefix(k, path) })
	}
	return slices.Contains(u.keys, path)
}

func splitUnits(changes []Change) []splitUnit {
	at := map[string]int{}
	for i, c := range changes {
		at[norm.NFC.String(c.Path)] = i
	}
	pair, paired := map[int]int{}, map[int]bool{} // el borrado de la ruta de antes de cada renombrado
	for i, c := range changes {
		if c.Op != "rename" || c.OldPath == "" {
			continue
		}
		if j, ok := at[norm.NFC.String(c.OldPath)]; ok && j != i && changes[j].Op == "delete" {
			pair[i], paired[j] = j, true
		}
	}
	var out []splitUnit
	for i, c := range changes {
		if paired[i] {
			continue
		}
		u := splitUnit{changes: []int{i}, keys: []string{norm.NFC.String(c.Path)}}
		if c.OldPath != "" {
			u.keys = append(u.keys, norm.NFC.String(c.OldPath))
		}
		if j, ok := pair[i]; ok {
			u.changes = append(u.changes, j)
		}
		out = append(out, u)
	}
	return out
}

// assignGroups reparte changes entre los grupos, sin solaparse; rest es lo que nadie pidió. Las dos conservan el orden.
func assignGroups(changes []Change, groups []SplitGroup) (parts [][]Change, rest []Change, err error) {
	units := splitUnits(changes)
	owner := make([]int, len(units)) // 0: de nadie; g+1: del grupo g
	for g, group := range groups {
		if len(group.Paths) == 0 {
			return nil, nil, badField(campoerr.Dato{Field: "groups[].files", Min: 1}, "El grupo %d no dice qué archivos se lleva.", g+1)
		}
		for _, raw := range group.Paths {
			path, found := norm.NFC.String(raw), false
			for i := range units {
				if !units[i].matches(path) {
					continue
				}
				if owner[i] != 0 && owner[i] != g+1 {
					return nil, nil, fail("«%s» está en los grupos %d y %d: los grupos no se pueden solapar.", units[i].keys[0], owner[i], g+1)
				}
				owner[i], found = g+1, true
			}
			if !found {
				return nil, nil, badField(campoerr.Dato{Field: "groups[].files", Expected: "archivos de la propuesta"}, "«%s» (grupo %d) no está entre los archivos de la propuesta.", raw, g+1)
			}
		}
	}
	of := make([]int, len(changes))
	for i, u := range units {
		for _, c := range u.changes {
			of[c] = owner[i]
		}
	}
	parts = make([][]Change, len(groups))
	for i, c := range changes {
		if of[i] == 0 {
			rest = append(rest, c)
		} else {
			parts[of[i]-1] = append(parts[of[i]-1], c)
		}
	}
	return parts, rest, nil
}

// SplitFiles son los archivos de la versión actual de pr, para proponer los grupos. No autoriza nada: es lo mismo que se lee.
func (s *Service) SplitFiles(ctx context.Context, pr Proposal) ([]SplitFile, error) {
	ctx, release, err := s.ReserveView(ctx, pr)
	if err != nil {
		return nil, err
	}
	defer release()
	changes, err := s.Changes(ctx, pr, 0)
	if err != nil {
		return nil, err
	}
	out := []SplitFile{}
	for _, u := range splitUnits(changes) {
		c := changes[u.changes[0]]
		f := SplitFile{Path: c.Path, OldPath: c.OldPath, Op: c.Op, Binary: c.Binary, Size: c.Size}
		for _, i := range u.changes {
			f.Added += changes[i].Added
			f.Removed += changes[i].Removed
		}
		out = append(out, f)
	}
	return out, nil
}

// Splits dice de qué propuesta salió pr al repartirla (0: de ninguna) y en cuáles se repartió. No autoriza nada.
func (s *Service) Splits(ctx context.Context, p store.Project, pr Proposal) (from int, into []int, err error) {
	events, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: p.ID, SubjectKind: "proposal", SubjectKey: strconv.Itoa(pr.Number)})
	if err != nil {
		return 0, nil, err
	}
	for _, e := range events {
		if e.Kind != eventSplit && e.Kind != eventSplitFrom {
			continue
		}
		var d struct {
			From int   `json:"from"`
			Into []int `json:"into"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return 0, nil, err
		}
		if e.Kind == eventSplitFrom {
			from = d.From
		} else {
			into = append(into, d.Into...)
		}
	}
	return from, into, nil
}

// splitBody es la descripción de una nueva: la de su grupo y el enlace a la original.
func splitBody(body string, from int) string {
	note := fmt.Sprintf("Repartida de #%d.", from)
	if body = strings.TrimSpace(body); body == "" {
		return note
	}
	return body + "\n\n" + note
}

// splitContributors son todos los que pusieron algo en la original, en cualquiera de sus versiones.
func (s *Service) splitContributors(ctx context.Context, row store.Proposal) ([]string, error) {
	revs, err := s.q.ListProposalRevisions(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	names := slices.Clone(row.Contributors)
	for _, r := range revs {
		names = append(names, r.ByName, approvals.SuggestedBy(r.Note))
	}
	if row.AuthorID != nil {
		names = append(names, "user:"+row.AuthorID.String())
	}
	slices.Sort(names)
	return slices.DeleteFunc(slices.Compact(names), func(n string) bool { return n == "" }), nil
}

// maySplit: reparte quien puede editar la propuesta (quien la propuso o quien puede unir), mientras pueda escribir en ella.
func (s *Service) maySplit(ctx context.Context, p store.Project, u store.User, cur Proposal) error {
	act := authz.ProjectPropose
	if cur.Author.ID != u.ID {
		if !s.canLand(ctx, p, u) {
			return fail("Una propuesta la reparte quien puede editarla: quien la propuso o quien puede unir en este proyecto.")
		}
		act = authz.ProjectLand
	}
	if err := s.still(ctx, u.ID, act, authz.ProjectRes(p)); err != nil {
		return err
	}
	if p.ArchivedAt.Valid {
		return fail("El proyecto está archivado: es de solo lectura. No se cambió nada.")
	}
	if err := s.mayStillPropose(ctx, p, u); err != nil {
		return err
	}
	if err := s.braked(ctx, p, u.ID, u.Kind); err != nil { // un agente sin presupuesto tampoco reparte
		return err
	}
	return s.guard(ctx, Subject(s.cp(ctx, p), cur.Number), convActor(u), true) // conversación bloqueada (moderacion.go)
}

// Split reparte la propuesta number. version es obligatoria: si ya hay otra, no se toca nada.
func (s *Service) Split(ctx context.Context, p store.Project, u store.User, number int, in SplitInput) (SplitResult, error) {
	var none SplitResult
	switch {
	case len(in.Groups) == 0:
		return none, badField(campoerr.Dato{Field: "groups", Min: 1, Max: MaxSplit}, "Di al menos un grupo de archivos.")
	case len(in.Groups) > MaxSplit:
		return none, badField(campoerr.Dato{Field: "groups", Min: 1, Max: MaxSplit}, "De una vez se reparte en %d grupos como mucho.", MaxSplit)
	}
	ctx, release, err := s.reserveChangeOf(ctx, p, number)
	if err != nil {
		return none, err
	}
	defer release()
	cur, err := s.Get(ctx, p, number)
	if err != nil {
		return none, err
	}
	if err := s.TakesNew(ctx, p); err != nil { // repartir abre propuestas
		return none, err
	}
	if err := s.maySplit(ctx, p, u, cur); err != nil {
		return none, err
	}
	who, err := s.countRevision(ctx, p, u, cur) // abierta, sin aprobación pendiente, y la petición cuenta
	if err != nil {
		return none, err
	}
	// Ni otra versión, ni un veredicto, ni una unión mientras se reparte.
	ver := s.versionLock(cur.ID)
	if !ver.LockWithin(2 * time.Second) {
		return none, fail("La propuesta se está subiendo o uniendo ahora mismo. Espera unos segundos y prueba otra vez.")
	}
	locked := true
	unlock := func() {
		if locked {
			locked = false
			ver.Unlock()
		}
	}
	defer unlock()
	if cur, err = s.Get(ctx, p, number); err != nil {
		return none, err
	}
	if cur.Rev != in.Version {
		return none, s.versionChanged(ctx, cur, in.Version)
	}
	if err := revisable(cur); err != nil {
		return none, err
	}
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil {
		return none, err
	}

	// La cadena: con algo encima no se toca lo de debajo.
	above, err := s.q.ListProposalsAbove(ctx, store.ListProposalsAboveParams{ProjectID: p.ID, BelowNumber: int32(number)})
	if err != nil {
		return none, err
	}
	if len(above) > 0 {
		return none, fail("#%d tiene propuestas encima (la primera, #%d): repartirla cambiaría sobre qué están hechas. Espera a que entren o ciérralas.", number, above[0].Number)
	}
	under, err := s.under(ctx, p, cur)
	if err != nil {
		return none, err
	}
	for _, low := range under {
		if low.State == StateClosed {
			return none, fail("#%d va encima de #%d, que se cerró sin entrar: quítala de la cadena antes de repartirla.", number, low.Number)
		}
	}
	if in.Chained && len(under)+len(in.Groups) > MaxChain {
		return none, fail("Una cadena admite hasta %d propuestas: con %d sin entrar debajo, encadenadas caben %d grupos. Haz menos grupos o no las encadenes.",
			MaxChain, len(under), MaxChain-len(under))
	}
	if need, err := s.RequiresResolved(ctx, p); err != nil {
		return none, err
	} else if need {
		n, err := s.unresolved(ctx, p, number)
		if err != nil {
			return none, err
		}
		if n > 0 { // las nuevas nacerían sin esos hilos
			return none, fail("%s Este proyecto pide resolverlas antes de unir: resuélvelas antes de repartir.", unresolvedText(n))
		}
	}

	// De quién son las nuevas: de quien propuso, si hoy puede proponer.
	author := u
	switch {
	case row.AuthorID == nil:
		return none, fail("La cuenta que la propuso ya no existe: no se reparte.")
	case *row.AuthorID != u.ID:
		if author, err = s.authorNow(ctx, p, row); err != nil {
			return none, err
		}
	}

	changes, err := s.changesFull(ctx, cur)
	if err != nil {
		return none, err
	}
	parts, rest, err := assignGroups(changes, in.Groups)
	if err != nil {
		return none, err
	}
	closing := len(rest) == 0
	if closing && len(parts) == 1 {
		return none, fail("Ese grupo se lleva todos los archivos: así no se reparte nada. Haz al menos dos grupos o deja algo en la original.")
	}

	original, err := s.MergeText(ctx, p, cur) // lo que ya cumplió «exige issue aceptada»
	if err != nil {
		return none, err
	}
	titles, bodies := make([]string, len(parts)), make([]string, len(parts))
	var below []Change // encadenadas: lo de los grupos de antes
	for i, g := range in.Groups {
		titles[i], bodies[i] = cleanTitle(g.Title), splitBody(g.Body, number)
		if titles[i] == "" || len([]rune(titles[i])) > MaxTitle {
			return none, badField(campoerr.Dato{Field: "groups[].title", Min: 1, Max: MaxTitle}, "Grupo %d: el título es obligatorio y admite hasta %d caracteres.", i+1, MaxTitle)
		}
		if len(bodies[i]) > conv.MaxBody {
			return none, badField(campoerr.Dato{Field: "groups[].body", Expected: "bytes", Max: conv.MaxBody}, "Grupo %d: la descripción admite hasta %d KiB.", i+1, conv.MaxBody>>10)
		}
		if err := conv.CheckText(ctx, bodies[i]); err != nil {
			return none, err
		}
		if s.community != nil {
			if err := s.community.CheckProposalIssue(ctx, p, author, titles[i]+"\n"+bodies[i]+"\n"+original); err != nil {
				if community.IsUser(err) {
					return none, fail("%s", err.Error())
				}
				return none, err
			}
		}
		set := parts[i]
		if in.Chained {
			below = append(below, parts[i]...)
			set = below
		}
		if err := s.checkPaths(ctx, p.JigdProject, cur.BaseTx, set, changesLoaded(changes)); err != nil {
			if !IsUserError(err) {
				return none, err
			}
			return none, fail("El grupo %d no se puede proponer así (si depende de otro, pídelas encadenadas en ese orden). %s", i+1, err.Error())
		}
	}
	if !closing {
		if err := s.checkPaths(ctx, p.JigdProject, cur.BaseTx, rest, changesLoaded(changes)); err != nil {
			if !IsUserError(err) {
				return none, err
			}
			return none, fail("Lo que se quedaría en #%d no se puede proponer así. %s", number, err.Error())
		}
	}

	// Quién paga, contra quién cuentan los topes y qué marcas pasan: todo se pregunta antes de abrir la transacción.
	mine := payerOf(p, u)
	pay, err := s.payerOfResave(ctx, p, cur, mine)
	if err != nil {
		return none, err
	}
	counted := *who
	if !pay.same(mine) {
		if counted, err = s.uploaderOf(ctx, p, author); err != nil {
			return none, err
		}
	}
	if !closing {
		if err := s.markReused(ctx, cur.ID, pay, rest); err != nil {
			return none, err
		}
	}
	open := s.openCap(ctx, p, author)
	limited, err := s.limitedRun(ctx, p)
	if err != nil {
		return none, err
	}
	wasLimited, err := s.q.ProposalRunLimited(ctx, cur.ID)
	if err != nil {
		return none, err
	}
	var src revisionSource
	if src.outside, err = s.q.ProposalFromOutside(ctx, store.ProposalFromOutsideParams{ProposalID: cur.ID, OrgID: p.OrgID}); err != nil {
		return none, err
	}
	revs, err := s.q.ListProposalRevisions(ctx, cur.ID)
	if err != nil {
		return none, err
	}
	for _, r := range revs {
		if r.SourceProjectID != nil {
			src.project = r.SourceProjectID
		}
	}
	contributors, err := s.splitContributors(ctx, row)
	if err != nil {
		return none, err
	}
	verdicts, err := s.latestVerdicts(ctx, p, cur.ID)
	if err != nil {
		return none, err
	}
	verdicts = slices.DeleteFunc(verdicts, func(v store.ListLatestProposalVerdictsRow) bool {
		return v.ClosedAt.Valid || v.Verdict != VerdictChanges
	})
	blockers := []string{}
	for _, v := range verdicts {
		blockers = append(blockers, v.Handle)
	}
	reason := s.CloseReasonFor(ctx, u.ID, cur)
	cp, by := s.cp(ctx, p), convActor(u)
	held, heldBy := false, "" // las partes de un borrador que puso una persona no las suelta el agente que reparte
	if cur.Draft {
		if heldBy, held, err = s.draftByPerson(ctx, p, number); err != nil {
			return none, err
		}
	}

	all := []Change{}
	for _, part := range parts {
		all = append(all, part...)
	}
	all = append(all, rest...)

	var rows []store.Proposal
	var notices []func(context.Context)
	var numbers []int
	var heirs []heir
	err = s.keep(ctx, pay, "", all, func(ctx context.Context, q store.Querier) error {
		rows, notices, numbers, heirs = nil, nil, nil, nil
		if err := q.LockProposalLimit(ctx, counted.account); err != nil {
			return err
		}
		tx, ok := db.TxFrom(ctx)
		if !ok {
			return errors.New("proposals: se reparte dentro de una transacción")
		}
		if err := lockDependencies(ctx, tx, p.ID); err != nil { // antes que la fila, como writeDependency
			return err
		}
		now, err := q.GetProposalForUpdate(ctx, store.GetProposalForUpdateParams{ProjectID: p.ID, Number: int32(number)})
		if err != nil {
			return err
		}
		if now.State != StateOpen || now.PendingApproval != nil || int(now.Rev) != in.Version || now.Draft != cur.Draft {
			return fail("La propuesta cambió mientras la repartías. No se repartió nada.")
		}
		// El cupo de abiertas, con todas las nuevas a la vez (la original deja de contar si se cierra).
		root := author.ID
		if author.Kind == "agent" && author.ResponsibleUserID != nil {
			root = *author.ResponsibleUserID
		}
		have, err := q.CountOpenProposalsBy(ctx, store.CountOpenProposalsByParams{ProjectID: p.ID, AuthorID: &author.ID, ResponsibleID: &root})
		if err != nil {
			return err
		}
		after := int(have) + len(parts)
		if closing {
			after--
		}
		if after > open.most {
			return fail("Quedarían %d propuestas abiertas de @%s en este proyecto y el cupo es %d: haz menos grupos o cierra alguna.", after, author.Handle, open.most)
		}
		if open.orgMost > 0 {
			ofOrg, err := orgOpenCount(ctx, q, p, author)
			if err != nil {
				return err
			}
			total := int(ofOrg) + len(parts)
			if closing {
				total--
			}
			if total > open.orgMost {
				return fail("Quedarían %d propuestas abiertas de @%s entre los proyectos de la organización y su tope es %d: haz menos grupos o cierra alguna.", total, author.Handle, open.orgMost)
			}
		}
		note := func(n int, kind string, data map[string]any) error {
			notify, err := s.conv.RecordPaidEventIn(ctx, q, Subject(cp, n), by, kind, data, nil)
			if err == nil {
				notices = append(notices, notify)
			}
			return err
		}
		belowN, belowRev := now.BelowNumber, now.BelowRev
		// El grupo de las partes: solo importa si viene un rango de otro proyecto. Repartir una parte sigue en su grupo.
		group := now.SplitGroup
		if group == nil && now.SourceFromTx != nil {
			id := uuid.New()
			group = &id
		}
		for i, part := range parts {
			if err := s.fits(ctx, q, counted, true); err != nil {
				return err
			}
			n, err := issues.NextNumber(ctx, q, p.ID)
			if errors.Is(err, issues.ErrImporting) {
				return &Error{Msg: "Se están trayendo los issues de otra instalación a este proyecto: espera a que termine."}
			} else if err != nil {
				return err
			}
			made, err := q.InsertProposal(ctx, store.InsertProposalParams{
				ProjectID: p.ID, Number: int32(n), Title: titles[i], Trunk: trunks.Principal, BaseTx: now.BaseTx, AuthorKind: now.AuthorKind,
				AuthorID: now.AuthorID, AuthorName: now.AuthorName, AuthorDisplay: now.AuthorDisplay, ResponsibleID: now.ResponsibleID,
				Draft: now.Draft, BelowNumber: belowN, BelowRev: belowRev,
				SourceProjectID: now.SourceProjectID, SourceFromTx: now.SourceFromTx, SourceToTx: now.SourceToTx, SourceTrunk: now.SourceTrunk,
				SplitGroup: group,
			})
			if err != nil {
				return err
			}
			if err := noteContributors(ctx, q, made.ID, u, contributors); err != nil {
				return err
			}
			if err := s.insertRevision(ctx, q, made, 1, uint64(now.BaseTx), u.Handle, fmt.Sprintf("Repartida de #%d", number), part, pay,
				!counted.member, limited || wasLimited, src); err != nil {
				return err
			}
			for _, v := range verdicts {
				if _, err := q.InsertProposalVerdict(ctx, store.InsertProposalVerdictParams{ProjectID: p.ID, ProposalID: made.ID, ReviewerID: v.ReviewerID,
					Rev: 1, Verdict: VerdictChanges, TokenID: v.TokenID, Limited: v.Limited}); err != nil {
					return err
				}
			}
			if err := note(n, eventSplitFrom, map[string]any{"from": number, "changes_requested_by": blockers}); err != nil {
				return err
			}
			rows, numbers = append(rows, made), append(numbers, n)
			if in.Chained {
				num, first := made.Number, int32(1)
				belowN, belowRev = &num, &first
			}
		}
		if group != nil { // lo que queda en la original es una parte más; vacía y cerrada, no: nunca entraría
			kept := group
			if closing {
				kept = nil
			}
			if err := q.SetProposalSplitGroup(ctx, store.SetProposalSplitGroupParams{ID: now.ID, SplitGroup: kept}); err != nil {
				return err
			}
		}
		if closing {
			if _, err := q.CloseProposal(ctx, store.CloseProposalParams{ProjectID: p.ID, Number: int32(number), ClosedBy: &u.Handle, CloseReason: &reason}); err != nil {
				return err
			}
			if err := note(number, "proposal_closed", map[string]any{"reason": reason, "note": "Repartida entera"}); err != nil {
				return err
			}
		} else {
			if err := s.fits(ctx, q, counted, false); err != nil {
				return err
			}
			bumped, err := q.BumpProposalRev(ctx, store.BumpProposalRevParams{ProjectID: p.ID, Number: int32(number), BaseTx: now.BaseTx})
			if err != nil {
				return err
			}
			if err := noteContributors(ctx, q, bumped.ID, u, nil); err != nil {
				return err
			}
			if err := s.insertRevision(ctx, q, bumped, int(bumped.Rev), uint64(now.BaseTx), u.Handle, "Repartida en "+numberList(numbers), rest, pay,
				!counted.member, limited, revisionSource{}); err != nil {
				return err
			}
		}
		if heirs, err = inheritDependencies(ctx, tx, p.ID, now.ID, number, rows, closing); err != nil {
			return err
		}
		return note(number, eventSplit, map[string]any{"into": numbers, "closed": closing})
	})
	if err != nil {
		return none, err
	}
	if !closing {
		s.markRelatedVerdicts(ctx, p, number) // quien reparte ya puso algo
	}
	unlock() // lo que sigue puede tomar el cerrojo (kickTrunk)

	// Ya está repartida: lo que sigue no puede deshacerlo ni se corta con la petición.
	ctx = context.WithoutCancel(ctx)
	for _, notice := range notices {
		notice(ctx)
	}
	for i, made := range rows {
		n := int(made.Number)
		sub := Subject(cp, n)
		s.noteOrigin(ctx, made.ID, u)
		s.follow(ctx, p, n, author.ID, conv.ReasonAuthor)
		if u.ID != author.ID {
			s.follow(ctx, p, n, u.ID, conv.ReasonManual)
		}
		for _, v := range verdicts {
			s.follow(ctx, p, n, v.ReviewerID, conv.ReasonComment)
		}
		if err := s.conv.SetDescription(conv.Charged(ctx), sub, by, bodies[i]); err != nil {
			slog.Warn("propuestas: repartida sin su descripción", "proyecto", p.Slug, "propuesta", n, "error", err)
		}
		if made.Draft {
			_ = s.conv.RecordEvent(ctx, sub, by, "proposal_drafted", map[string]any{"base_tx": made.BaseTx, "files": len(parts[i]), "created": true, "by_person": held, "held_by": heldBy})
			continue
		}
		_ = s.conv.RecordEvent(ctx, sub, by, "proposal_opened", map[string]any{"base_tx": made.BaseTx, "files": len(parts[i])})
		s.notifyOpened(ctx, p, made, parts[i])
		s.kickTrunk(ctx, p, u, n, true)
	}
	s.autoOff(ctx, p, cur.ID, "se repartió", &u.ID)
	s.tellHeirs(ctx, p, u, heirs, numbers)
	told := s.notifyAuthorOfSplit(ctx, p, row, u, numbers)
	if closing {
		s.closeTrunkOf(ctx, p, cur.ID, "", "propuesta repartida")
		s.tellFollowers(ctx, p, number, by, FollowClosed, told...)
	} else {
		s.tellFollowers(ctx, p, number, by, FollowVersion, told...)
		s.kickTrunk(ctx, p, u, number, true)
	}
	s.changed(p, number)

	out := SplitResult{Closed: closing, Remaining: []string{}}
	for _, c := range rest {
		out.Remaining = append(out.Remaining, c.Path)
	}
	if out.Original, err = s.Get(ctx, p, number); err != nil {
		return none, err
	}
	for _, n := range numbers {
		pr, err := s.Get(ctx, p, n)
		if err != nil {
			return none, err
		}
		out.Into = append(out.Into, pr)
	}
	return out, nil
}

// notifyAuthorOfSplit avisa a quien propuso si repartió otra persona. Devuelve a quién avisó.
func (s *Service) notifyAuthorOfSplit(ctx context.Context, p store.Project, row store.Proposal, by store.User, into []int) []uuid.UUID {
	if row.AuthorID == nil || *row.AuthorID == by.ID {
		return nil
	}
	return s.notifyAuthor(ctx, p, row, &by.ID, "@"+by.Handle, "repartió en "+numberList(into)+" tu propuesta", "reparto")
}

// numberList es «#4, #5».
func numberList(ns []int) string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = "#" + strconv.Itoa(n)
	}
	return strings.Join(out, ", ")
}
