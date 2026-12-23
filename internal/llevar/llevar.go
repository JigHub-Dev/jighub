// Package llevar lleva un @N del tronco principal a otro tronco (el de una versión) desde jighub: web, API y MCP.
//
// Es `jig graft`: la unión la hace jig en tres vías sobre la punta del destino y, si choca, no entra nada. Si el destino ya lo tiene,
// si entraría limpio y si una zona protegida lo retendría lo dice jig; aquí no se compara ningún archivo.
package llevar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/deployments"
	"jighub/internal/filtro"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/trunks"
)

// MaxMotive es lo que admite el motivo, en caracteres.
const MaxMotive = 200

// maxWithout es cuántas versiones sin tronco se nombran: las más recientes que no traen el cambio.
const maxWithout = 5

// Error es un motivo para no llevar el cambio, con el texto que se le dice a quien lo pide.
type Error struct {
	Status int
	Code   string // código de la API
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func failf(status int, code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Msg: fmt.Sprintf(format, args...)}
}

// ClashError dice que el cambio choca con lo que tiene el destino: no entró nada.
type ClashError struct {
	Tx, Tip uint64
	Trunk   string
	Clashes []proposals.Clash
}

func (e *ClashError) Error() string {
	return fmt.Sprintf("@%d choca con el tronco %s. No entró nada.", e.Tx, e.Trunk)
}

// NextSteps son las órdenes para resolver un choque desde una máquina con jig. motive vacío deja un hueco que rellenar.
func NextSteps(project, trunk string, tx uint64, motive string) string {
	motive = strings.TrimSpace(motive)
	if motive == "" {
		motive = "por qué se lleva"
	}
	q := shellQuote(motive)
	return fmt.Sprintf("jig start %s --project %s --trunk %s\n# entra en la carpeta que imprime\njig graft principal@%d %s\n# edita los archivos que chocan\njig resolve <ruta>\njig land %s\njig release",
		shellQuote(fmt.Sprintf("Llevar @%d a %s", tx, trunk)), shellQuote(project), shellQuote(trunk), tx, q, q)
}

// shellQuote deja s como una sola palabra de la consola, sin que nada de dentro se ejecute.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Version es una versión de jighub que sale de un tronco.
type Version struct {
	Tag   string `json:"tag"`
	Tx    uint64 `json:"tx"` // el @N de principal en que se cortó
	Draft bool   `json:"draft,omitempty"`
}

// Target es un tronco abierto al que se puede llevar el cambio.
type Target struct {
	Trunk    string    `json:"trunk"`
	Purpose  string    `json:"purpose,omitempty"`
	Tip      uint64    `json:"tip"`
	Versions []Version `json:"versions,omitempty"`
	// As es el @K de este tronco con el que un `graft` trajo el cambio, directo o en cadena; 0 si no consta.
	As uint64 `json:"as,omitempty"`
	// BornFrom es el @M del que nació el tronco cuando ya incluía el cambio; BornTrunk, el tronco de ese @M si no es principal.
	BornFrom  uint64 `json:"born_from,omitempty"`
	BornTrunk string `json:"born_trunk,omitempty"`
	// CameFrom: el cambio llegó a principal desde este tronco.
	CameFrom bool `json:"came_from,omitempty"`
	// Undone: entró como As y allí se deshizo. jig solo lo repite con `graft --again`.
	Undone bool `json:"undone,omitempty"`
}

// Has dice si no hay nada que llevar desde jighub: el tronco ya lo trae, o lo trajo y lo deshizo (Undone).
func (t Target) Has() bool { return t.As > 0 || t.BornFrom > 0 || t.CameFrom }

// BornOn es el tronco del @N BornFrom.
func (t Target) BornOn() string {
	if t.BornTrunk != "" {
		return t.BornTrunk
	}
	return trunks.Principal
}

// Change es el cambio que se lleva.
type Change struct {
	Tx     uint64
	Motive string
	// RevertedBy es el @N de principal que lo deshizo, si lo hay.
	RevertedBy uint64
}

// Overview es adónde puede ir un cambio.
type Overview struct {
	Change  Change
	Targets []Target
	// Without son las versiones que no traen el cambio y no tienen un tronco abierto donde llevárselo.
	Without []Version
}

// Target busca un destino por su nombre.
func (o Overview) Target(name string) (Target, bool) {
	for _, t := range o.Targets {
		if t.Trunk == name {
			return t, true
		}
	}
	return Target{}, false
}

// Preview es lo que pasaría al llevar el cambio a un tronco. Nada de esto escribe.
type Preview struct {
	Tip     uint64            // la punta del destino sobre la que jig ensayó
	Clashes []proposals.Clash // los Txs son del tronco de destino
	Zones   []string
	// As: el destino ya lo trajo como @K. BornFrom: nació con él (BornTrunk, de otro tronco). CameFrom y Undone: como en Target.
	// Nothing: ya tiene su contenido. Pending: ya espera aprobación.
	As, BornFrom     uint64
	BornTrunk        string
	CameFrom, Undone bool
	Nothing          bool
	Pending          string
}

// BornOn es el tronco del @N BornFrom.
func (p Preview) BornOn() string { return Target{BornTrunk: p.BornTrunk}.BornOn() }

// Ready dice si llevarlo entraría (o quedaría esperando una aprobación).
func (p Preview) Ready() bool {
	return p.As == 0 && p.BornFrom == 0 && !p.CameFrom && !p.Nothing && p.Pending == "" && len(p.Clashes) == 0
}

// Outcome es en qué quedó.
type Outcome struct {
	Tx uint64 // el @K del destino
	// Already: ya estaba; no se volvió a aplicar.
	Already  bool
	Pending  bool
	Approval string
}

// Service lleva cambios. Gate pregunta a los frenos de la puerta de entrada (tokens.Exchanger.PuedeEntrar); nil es sin frenos.
type Service struct {
	JD   *jigd.Client
	Q    store.Querier
	Gate func(context.Context, authz.Actor, store.Project) *tokens.Veto
	// Again pide repetir lo que entró en el destino y allí se deshizo (`jig graft --again`). No duplica lo que sigue estando.
	Again bool
}

// Frozen es el rechazo de la ventana de congelación que rige en el tronco de destino, o vacío. Solo pregunta: al llevar el cambio
// lo vuelve a mirar jigd.
func (s Service) Frozen(ctx context.Context, p store.Project, trunk string) (string, error) {
	err := s.JD.CheckThaw(ctx, p.JigdProject, trunk)
	var shut *jigd.ClosedGate
	if errors.As(err, &shut) {
		return shut.Motivo, nil
	}
	return "", err
}

// CheckMotive dice por qué no vale el motivo; vacío si vale.
func CheckMotive(motive string) string {
	motive = strings.TrimSpace(motive)
	switch {
	case motive == "":
		return "Escribe por qué se lleva: queda en la historia del tronco."
	case strings.ContainsAny(motive, "\r\n"):
		return "El motivo va en una sola línea."
	case utf8.RuneCountInString(motive) > MaxMotive:
		return fmt.Sprintf("El motivo admite %d caracteres.", MaxMotive)
	}
	return ""
}

// Targets lee el cambio y los troncos abiertos, y dice cuáles ya lo traen. drafts incluye las versiones en preparación.
func (s Service) Targets(ctx context.Context, p store.Project, tx uint64, drafts bool) (Overview, error) {
	ctx = jigd.WithTrunk(ctx, "")
	if tx <= 1 {
		return Overview{}, failf(http.StatusUnprocessableEntity, "invalid", "El primer cambio de un proyecto no se puede llevar a otro tronco.")
	}
	sh, err := s.JD.Show(ctx, p.JigdProject, tx)
	if err != nil {
		return Overview{}, err
	}
	list, err := s.JD.Trunks(ctx, p.JigdProject)
	if err != nil {
		return Overview{}, err
	}
	releases, err := s.Q.ListReleaseHeads(ctx, store.ListReleaseHeadsParams{ProjectID: p.ID, Column2: drafts})
	if err != nil {
		return Overview{}, err
	}
	out := Overview{Change: Change{Tx: tx, Motive: sh.Motive}}
	reverts, err := s.Q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(tx)})
	if err != nil {
		return Overview{}, err
	}
	var said uint64
	if sh.RevertedBy != nil {
		said = *sh.RevertedBy
	}
	out.Change.RevertedBy = deployments.Current(reverts, tx, said)
	// La misma función que «qué le falta» y «dónde está» (trunks.Chain.In).
	graph := trunks.FromInfos(list.Trunks)
	into, away := trunks.GraftsOfShow(trunks.Principal, tx, sh)
	trunks.AddGrafts(graph, append(into, away...))
	chain := trunks.NewChain(graph, trunks.ProjectReverts(s.JD, s.Q, p))
	matched := map[string]bool{}
	for _, t := range list.Trunks {
		if t.Name == trunks.Principal || trunks.ProposalOf(t.Name) > 0 || t.IsClosed() {
			continue
		}
		target := Target{Trunk: t.Name, Purpose: t.Purpose, Tip: t.Tip}
		in, err := chain.In(ctx, t.Name, tx)
		if err != nil {
			return Overview{}, err
		}
		target.As, target.BornFrom, target.BornTrunk, target.CameFrom, target.Undone = in.As, in.BornFrom, in.BornTrunk, in.CameFrom, in.Undone
		// Las versiones se cortan en principal: la de un tronco es la del @N en que nació, o la que se llama como él.
		for _, r := range releases {
			born := r.Trunk == trunks.Principal && t.Origin != nil && t.Origin.Trunk == trunks.Principal && t.Origin.Tx == uint64(r.Tx)
			if born || r.Trunk == t.Name || r.Tag == t.Name || "v"+r.Tag == t.Name {
				target.Versions = append(target.Versions, Version{Tag: r.Tag, Tx: uint64(r.Tx), Draft: r.State == "draft"})
				matched[r.Tag] = true
			}
		}
		out.Targets = append(out.Targets, target)
	}
	slices.SortStableFunc(out.Targets, func(a, b Target) int { return min(len(b.Versions), 1) - min(len(a.Versions), 1) })
	for _, r := range releases {
		if len(out.Without) == maxWithout {
			break
		}
		if !matched[r.Tag] && uint64(r.Tx) < tx && r.Trunk == trunks.Principal {
			out.Without = append(out.Without, Version{Tag: r.Tag, Tx: uint64(r.Tx), Draft: r.State == "draft"})
		}
	}
	return out, nil
}

// pending es la aprobación que ya retiene este cambio en el destino; "" si no hay. jig no la busca al repetir un `graft`, así que sin
// esto cada envío dejaría otra esperando.
func (s Service) pending(ctx context.Context, project, trunk string, tx uint64) (string, error) {
	list, err := s.JD.Approvals(jigd.WithTrunk(ctx, trunk), project)
	if err != nil {
		return "", err
	}
	mark := fmt.Sprintf("(injerto de @%d)", tx) // lo que jig añade al motivo de un `graft` desde principal
	for _, a := range list {
		if a.Pending() && strings.HasSuffix(a.Motive, mark) {
			return a.ID, nil
		}
	}
	return "", nil
}

// retry deja llevar otra vez lo que el destino deshizo, si se pidió con Again.
func (s Service) retry(t Target) Target {
	if s.Again && t.Undone {
		t.As, t.Undone = 0, false
	}
	return t
}

// input arma la petición a nombre de quien la hace.
func (s Service) input(ctx context.Context, project, trunk string, tx uint64, u store.User, motive string) jigd.GraftInput {
	human := u.Handle
	if u.Kind == "agent" {
		human = ""
		if u.ResponsibleUserID != nil {
			if r, err := s.Q.GetUser(ctx, *u.ResponsibleUserID); err == nil {
				human = r.Handle
			}
		}
	}
	return jigd.GraftInput{
		Project: project, Trunk: trunk, Source: fmt.Sprintf("principal@%d", tx), Motive: motive,
		Agent: u.Handle, Human: human, Task: fmt.Sprintf("Llevar @%d a %s", tx, trunk), Again: s.Again,
		Notes: fmt.Sprintf("Lo pidió %s desde jighub: lleva principal@%d a %s.", u.Handle, tx, trunk),
	}
}

// signed deja dicho que, por red, el `graft` lo firma quien lo pide.
func signed(ctx context.Context, u store.User) context.Context {
	return jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
}

// alreadyAt lee el @K del rechazo de jig a repetir un `graft`.
func alreadyAt(err error) (uint64, bool) {
	var je *jigd.Error
	var d struct {
		Reason string `json:"reason"`
		Tx     uint64 `json:"tx"`
	}
	if !errors.As(err, &je) || json.Unmarshal(je.Details, &d) != nil || d.Reason != "already_grafted" {
		return 0, false
	}
	return d.Tx, true
}

// Rehearse pregunta a jig qué pasaría al llevar @tx a t.
func (s Service) Rehearse(ctx context.Context, p store.Project, tx uint64, t Target, u store.User) (Preview, error) {
	t = s.retry(t)
	if t.Has() {
		return Preview{As: t.As, BornFrom: t.BornFrom, BornTrunk: t.BornTrunk, CameFrom: t.CameFrom, Undone: t.Undone, Tip: t.Tip}, nil
	}
	id, err := s.pending(ctx, p.JigdProject, t.Trunk, tx)
	if err != nil {
		return Preview{}, err
	}
	if id != "" {
		return Preview{Pending: id, Tip: t.Tip}, nil
	}
	r, err := s.JD.GraftRehearsal(signed(ctx, u), s.input(ctx, p.JigdProject, t.Trunk, tx, u, "vista previa"))
	// Si el tronco no lo tiene y jig dice que ya se injertó, allí se deshizo.
	if at, ok := alreadyAt(err); ok {
		return Preview{As: at, Undone: true, Tip: t.Tip}, nil
	}
	if err != nil {
		return Preview{}, err
	}
	out := Preview{Tip: r.Tip, Zones: r.Zones, Nothing: r.NothingToLand, Clashes: clashes(r.Conflicts)}
	if !r.Clean && !out.Nothing && len(out.Clashes) == 0 {
		return out, errors.New("jigd dice que el injerto choca y no dice en qué archivos")
	}
	return out, nil
}

// turns pone en fila los envíos del mismo cambio al mismo tronco: sin esto dos a la vez dejarían dos aprobaciones esperando.
var (
	turns    [64]sync.Mutex
	turnSeed = maphash.MakeSeed()
)

func turn(key string) (unlock func()) {
	mu := &turns[maphash.String(turnSeed, key)%uint64(len(turns))]
	mu.Lock()
	return mu.Unlock
}

// requestID es el `id` con que jig reconoce un envío repetido. Lleva quién, qué y la clave del envío resumidos, así que la clave de
// una persona nunca da con la respuesta de otra. Sin clave no hay nada que reconocer.
func requestID(ctx context.Context, p store.Project, u store.User, trunk string, tx uint64, key string) context.Context {
	if key == "" {
		return ctx
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%d\x00%s", u.ID, p.ID, trunk, tx, key))
	return jigd.WithRequestID(ctx, "jighub-llevar-"+hex.EncodeToString(sum[:]))
}

// Apply lleva @tx al tronco trunk a nombre de u. Quien llama ya comprobó que puede entrar cambios en el proyecto. Repetirlo no lo
// aplica dos veces: devuelve el @K que ya está, o la aprobación que ya espera. key identifica el envío.
func (s Service) Apply(ctx context.Context, actor authz.Actor, p store.Project, tx uint64, trunk string, u store.User, motive, key string) (Outcome, error) {
	motive = strings.TrimSpace(motive)
	if msg := CheckMotive(motive); msg != "" {
		return Outcome{}, failf(http.StatusUnprocessableEntity, "invalid", "%s", msg)
	}
	defer turn(p.ID.String() + "\x00" + trunk + "\x00" + fmt.Sprint(tx))()
	ov, err := s.Targets(ctx, p, tx, false)
	if err != nil {
		return Outcome{}, err
	}
	t, ok := ov.Target(trunk)
	if !ok {
		return Outcome{}, NoTarget(trunk)
	}
	t = s.retry(t)
	switch {
	case t.Undone:
		return Outcome{}, failf(http.StatusConflict, "conflict", "%s", UndoneThere(trunk, t.As, tx))
	case t.As > 0:
		return Outcome{Tx: t.As, Already: true}, nil
	case t.CameFrom:
		return Outcome{}, failf(http.StatusConflict, "nothing_to_graft", "@%d llegó a principal desde %s. No hay nada que llevar.", tx, trunk)
	case t.BornFrom > 0:
		return Outcome{}, failf(http.StatusConflict, "nothing_to_graft", "%s nació de %s@%d, que ya incluye @%d. No hay nada que llevar.", trunk, t.BornOn(), t.BornFrom, tx)
	}
	id, err := s.pending(ctx, p.JigdProject, trunk, tx)
	if err != nil {
		return Outcome{}, err
	}
	if id != "" {
		return Outcome{Already: true, Pending: true, Approval: id}, nil
	}
	if s.Gate != nil {
		if v := s.Gate(ctx, actor, p); v != nil {
			return Outcome{}, failf(http.StatusForbidden, "cannot_land_now", "%s", v.Motivo)
		}
	}
	in := s.input(ctx, p.JigdProject, trunk, tx, u, motive)
	ctx = signed(ctx, u)
	ctx, cancel := jigd.Uncut(ctx) // desde aquí jig puede entrar el cambio aunque se corte la petición
	defer cancel()
	done, err := s.JD.Graft(requestID(ctx, p, u, trunk, tx, key), in)
	if err != nil {
		// Arriba se vio que el tronco no lo tiene: si jig dice que ya se injertó, allí se deshizo.
		if at, ok := alreadyAt(err); ok {
			return Outcome{}, failf(http.StatusConflict, "conflict", "%s", UndoneThere(trunk, at, tx))
		}
		if mc, ok := jigd.ConflictOf(err); ok {
			return Outcome{}, &ClashError{Tx: tx, Tip: mc.Tip, Trunk: trunk, Clashes: clashes(mc.Conflicts)}
		}
		return Outcome{}, err
	}
	switch {
	case done.IsPending():
		return Outcome{Pending: true, Approval: done.Approval}, nil
	case !done.Landed:
		return Outcome{}, Nothing(trunk, tx)
	}
	// El cambio ya está en el tronco: si no se puede anotar de quién es, no se le pide a la persona que lo repita.
	keep := context.WithoutCancel(ctx)
	author := uuid.Nil // sin prueba de quién lo escribió, no se le apunta a quien lo lleva
	if c, err := autoria.DeCambio(keep, s.Q, p.ID, tx); err != nil {
		slog.ErrorContext(ctx, "no se pudo leer la autoría", "tx", tx, "error", err)
	} else if c.Autor != nil {
		author = *c.Autor
	}
	if err := autoria.RegistrarEnTronco(keep, s.Q, p.ID, trunk, done.Tx, author, u.ID); err != nil {
		slog.ErrorContext(ctx, "no se pudo registrar la autoría", "tronco", trunk, "tx", done.Tx, "error", err)
	}
	return Outcome{Tx: done.Tx}, nil
}

// UndoneThere dice que el cambio entró en el destino como @as y allí se deshizo: repetirlo hay que pedirlo (Again).
func UndoneThere(trunk string, as, tx uint64) string {
	return fmt.Sprintf("En %s entró como @%d y allí se deshizo. Si lo quieres de nuevo, pídelo: `again` en la API, --otra-vez en «cambio llevar», o desde una máquina con jig: jig graft principal@%d \"por qué\" --again.", trunk, as, tx)
}

// NoTarget es el error de un destino que no está entre los troncos abiertos del proyecto.
func NoTarget(trunk string) *Error {
	return failf(http.StatusNotFound, "not_found", "No hay un tronco abierto llamado %q al que llevar cambios. GET …/changes/{tx}/graft (en jh, «cambio llevar» sin --a) dice a cuáles puede ir.", trunk)
}

// Nothing es el error de «el destino ya tiene ese contenido».
func Nothing(trunk string, tx uint64) *Error {
	return failf(http.StatusConflict, "nothing_to_graft", "El tronco %s ya tiene lo que hace @%d. No hay nada que llevar.", trunk, tx)
}

// clashes traduce los choques de jig. «base» es lo que había antes de @N, «mine» lo que deja @N y «theirs» el destino.
func clashes(in []jigd.Conflict) []proposals.Clash {
	var out []proposals.Clash
	for _, c := range in {
		why := "el destino tiene otra cosa en las mismas líneas y jig no puede combinarlo"
		switch {
		case c.TheirsHash == "":
			why = "en el destino no existe (se borró, se movió o nunca estuvo)"
		case c.MineHash == "":
			why = "este cambio lo borra y el destino lo tiene distinto"
		case c.BaseHash == "":
			why = "este cambio lo crea y el destino ya tiene otro en esa ruta"
		}
		out = append(out, proposals.Clash{Path: c.Path, Why: why, Txs: c.Txs})
	}
	return out
}

// Explain traduce lo que jighub o jig contestan al llevar un cambio; nil si no es un caso conocido.
func Explain(err error) *Error {
	var own *Error
	if errors.As(err, &own) {
		return own
	}
	var clash *ClashError
	if errors.As(err, &clash) {
		return failf(http.StatusConflict, "conflict", "%s", clash.Error())
	}
	if msg, ok := filtro.Refusal(err); ok {
		return failf(http.StatusUnprocessableEntity, "invalid", "%s", msg)
	}
	var closed *jigd.ClosedGate // lo cerró jighub, no jig
	if errors.As(err, &closed) {
		return failf(http.StatusForbidden, "cannot_land_now", "%s", closed.Motivo)
	}
	var je *jigd.Error
	if !errors.As(err, &je) {
		return nil
	}
	var d struct {
		Reason string `json:"reason"`
	}
	// jig no repite sin carpeta lo que se revirtió si el proyecto tiene pruebas: allí no las puede correr.
	if json.Unmarshal(je.Details, &d) == nil && d.Reason == "reverted_content_needs_test" {
		return failf(http.StatusUnprocessableEntity, "check_failed", "jig no entró el cambio: vuelve a poner contenido que se revirtió y sin una carpeta de trabajo no lo puede probar. Desde una máquina con jig: jig start en ese tronco y allí jig graft. %s", je.Message)
	}
	switch je.Code {
	case jigd.CodeOutdated:
		return failf(http.StatusConflict, "outdated", "%s", motivo.Limpio(je.Message))
	case "Closed":
		return failf(http.StatusConflict, "conflict", "Ese tronco está cerrado y no admite cambios, ni se reabre. GET …/changes/{tx}/graft (en jh, «cambio llevar» sin --a) dice a cuáles puede ir.")
	case "Conflict":
		return failf(http.StatusConflict, "conflict", "El tronco de destino cambió mientras se llevaba y jig no pudo unirlo. No se guardó nada: vuelve a intentarlo.")
	case "CheckFailed":
		return failf(http.StatusUnprocessableEntity, "check_failed", "jig no entró el cambio: el comando de comprobación del proyecto falló en el tronco de destino. Llévalo desde una carpeta (jig start \"tarea\" --trunk <tronco>, jig graft), arregla allí lo que dice y entra con jig land. %s", je.Message)
	case "Forbidden":
		return failf(http.StatusForbidden, "forbidden", "jig no deja entrar este cambio: %s", motivo.Limpio(je.Message))
	case "Busy":
		return failf(http.StatusServiceUnavailable, "busy", "jig está ocupado con otros cambios. Espera unos segundos e inténtalo otra vez.")
	case "InvalidArgument", "BlockedPath", "CaseCollision":
		return failf(http.StatusUnprocessableEntity, "invalid", "jig rechazó el injerto: %s", motivo.Limpio(je.Message))
	}
	return nil
}
