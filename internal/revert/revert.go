// Package revert deshace un @N del tronco principal desde jighub (web y API) con la operación `revert` de jig.
//
// La unión la hace jig en tres vías sobre la punta: lo que entró después se conserva y, si choca, no entra nada. El registro que
// queda es de clase `revert` y apunta al @N, que sigue en la historia.
package revert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxReason es lo que admite el motivo que escribe la persona, en caracteres.
const MaxReason = 200

// Error es un motivo para no revertir, con el texto que se le dice a quien lo pide.
type Error struct {
	Status int
	Code   string // código de la API
	Msg    string
	// said es Msg en el idioma de quien lo lee (MsgIn); nil si no hay traducción.
	said func(context.Context) string
	// person: jig lo negó porque hace falta una persona; ask es a quién pedírselo («» si no se sabe).
	person bool
	ask    string
}

func (e *Error) Error() string { return e.Msg }

func failf(status int, code, format string, a ...any) *Error {
	return &Error{Status: status, Code: code, Msg: fmt.Sprintf(format, a...)}
}

// says es failf de un texto que la web dice en el idioma de quien mira; Msg queda en español, que es lo que lee la API.
func says(status int, code string, say func(context.Context) string) *Error {
	return &Error{Status: status, Code: code, Msg: say(idioma.Con(context.Background(), "es")), said: say}
}

// MsgIn es Msg en el idioma de ctx.
func (e *Error) MsgIn(ctx context.Context) string {
	if e.said == nil || idioma.Actual(ctx) == idioma.ES {
		return e.Msg
	}
	return e.said(ctx)
}

// Mensaje es lo que la web le enseña a una persona de un fallo al revertir, en el idioma de ctx.
func Mensaje(ctx context.Context, err error) string {
	var own *Error
	if errors.As(err, &own) {
		return own.MsgIn(ctx)
	}
	return proposals.Mensaje(ctx, err)
}

// CodeNothing es el código de «no hay nada que revertir».
const CodeNothing = "nothing_to_revert"

// Nothing es el error de «ya está deshecho».
func Nothing(tx uint64) *Error {
	return says(http.StatusConflict, CodeNothing, func(ctx context.Context) string { return textos.RevisionPropuestasNadaQueRevertir.T(ctx, tx) })
}

// humanRequired dice que jig negó la operación porque el token no lleva una persona autenticada.
func humanRequired(err error) bool {
	var je *jigd.Error
	if !errors.As(err, &je) || je.Code != "Forbidden" {
		return false
	}
	var d struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(je.Details, &d)
	return d.Reason == "human_required"
}

// askPerson es lo que se le dice a un agente que quiere revertir txs: quién puede hacerlo y con qué pedírselo.
func askPerson(ask, project, trunk string, txs []uint64) *Error {
	who := "la persona que responde por ti" // idioma: no (solo API y jh)
	if ask != "" {
		who = "@" + ask + ", que responde por ti," // idioma: no (solo API y jh)
	}
	what, order := FormatSelection(txs), ""
	if trunk != "" {
		what, order = what+" del tronco "+trunk, " --tronco "+trunk // idioma: no (solo API y jh)
	}
	e := failf(http.StatusForbidden, "forbidden",
		"Revertir lo hace una persona y este token es de un agente: no se revirtió nada. Pídele a %s que revierta %s en el proyecto %s (en la web o con `jh revertir`%s).", // idioma: no (solo API y jh)
		who, what, project, order)
	e.person, e.ask = true, ask
	return e
}

// ClashError dice que lo que entró después choca con la reversión: no se guardó nada.
type ClashError struct {
	Tx, Tip uint64
	Clashes []proposals.Clash
}

func (e *ClashError) Error() string {
	paths := make([]string, len(e.Clashes))
	for i, c := range e.Clashes {
		paths[i] = c.Path
	}
	return fmt.Sprintf("@%d no se puede revertir solo sobre @%d: choca en %s. No se guardó nada. %s", e.Tx, e.Tip, strings.Join(paths, ", "), NextStep) // idioma: no (API; la web usa MessageIn)
}

// MessageIn es Error en el idioma de ctx, para la web.
func (e *ClashError) MessageIn(ctx context.Context) string {
	if idioma.Actual(ctx) == idioma.ES {
		return e.Error()
	}
	paths := make([]string, len(e.Clashes))
	for i, c := range e.Clashes {
		paths[i] = c.Path
	}
	return textos.RevisionPropuestasRevertChoca.T(ctx, e.Tx, e.Tip, strings.Join(paths, ", ")) + " " + textos.RevisionPropuestasRevertSiguientePaso.T(ctx)
}

// NextStep es lo que se puede hacer cuando la reversión choca.
const NextStep = "Revierte antes los cambios posteriores que tocaron esos archivos, del más nuevo al más viejo, o corrige los archivos a mano sobre la punta." // idioma: no (API; la web usa el texto del catálogo)

// Change es un archivo que tocó el @N que se revierte.
type Change struct {
	Path string
	From string // la ruta que tenía antes, si @N la renombró
	Op   string // lo que hizo @N: add | modify | delete | rename
}

// Plan es el @N que se revierte y lo que tocó.
type Plan struct {
	Tx, Parent uint64
	Motive     string
	Changes    []Change
}

// MassDelete son las cifras con que jig frena una reversión que borra mucho (`mass_delete`). El límite es el suyo.
type MassDelete struct {
	Deleted   int `json:"deleted"`
	Lost      int `json:"lost"`
	BaseFiles int `json:"base_files"`
	Limit     int `json:"limit"`
}

// massDelete saca las cifras de un «no» de jig por borrado masivo.
func massDelete(err error) (MassDelete, bool) {
	var je *jigd.Error
	if !errors.As(err, &je) {
		return MassDelete{}, false
	}
	var d struct {
		Reason string `json:"reason"`
		MassDelete
	}
	_ = json.Unmarshal(je.Details, &d)
	return d.MassDelete, d.Reason == "mass_delete"
}

// MassDeleteError dice que jig frenó la reversión porque borra mucho y nadie lo ha confirmado: no se guardó nada.
type MassDeleteError struct {
	Txs []uint64
	MassDelete
}

func (e *MassDeleteError) Error() string {
	files := "archivos" // idioma: no (API y jh; la web usa MessageIn)
	if e.Deleted == 1 {
		files = "archivo" // idioma: no (API y jh)
	}
	return fmt.Sprintf("Revertir %s borra %d %s y jig lo frena por grande: no se guardó nada. Si es a propósito, repite con allow_mass_delete: true (en `jh`, --borrado-masivo).", // idioma: no (API y jh)
		FormatSelection(e.Txs), e.Deleted, files)
}

// MessageIn es Error en el idioma de ctx, para la web.
func (e *MassDeleteError) MessageIn(ctx context.Context) string {
	if idioma.Actual(ctx) == idioma.ES {
		return e.Error()
	}
	return textos.RevisionPropuestasBorradoMasivo.T(ctx, FormatSelection(e.Txs), textos.RevisionPropuestasArchivosBorrados.T(ctx, e.Deleted))
}

// Preview es lo que haría la reversión sin escribir nada.
type Preview struct {
	Tip     uint64
	Clashes []proposals.Clash
	// Nothing dice que el tronco ya no tiene lo que @N puso.
	Nothing bool
	// Zones son las zonas protegidas que retendrían el cambio.
	Zones []string
	// Deletes son los archivos que la reversión quita; Mass, las cifras de jig si además lo frena por grande.
	Deletes []string
	Mass    *MassDelete
}

// Outcome es lo que pasó al revertir: entró como @Tx o una zona protegida lo retuvo.
type Outcome struct {
	Tx       uint64
	Pending  bool
	Approval string
}

// Service revierte cambios. Quien llama ya comprobó `project.land`.
type Service struct {
	JD *jigd.Client
	Q  store.Querier
	// Trunk es el tronco donde se revierte, como lo da VersionTrunk; "" es principal.
	Trunk string
}

// on apunta las lecturas de ctx al tronco del servicio.
func (s Service) on(ctx context.Context) context.Context { return jigd.WithTrunk(ctx, s.Trunk) }

// Prepare lee del tronco qué hay que deshacer de @tx.
func (s Service) Prepare(ctx context.Context, project string, tx uint64) (Plan, error) {
	ctx = s.on(ctx)
	show, err := s.JD.Show(ctx, project, tx)
	if err != nil {
		return Plan{}, err
	}
	if show.Parent == 0 || show.Kind.Type == "import" || show.Kind.Type == "origin" {
		return Plan{}, says(http.StatusUnprocessableEntity, "no_parent", func(ctx context.Context) string { return textos.RevisionPropuestasPrimerCambio.T(ctx, tx) })
	}
	diff, err := s.JD.DiffStat(ctx, project, tx)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{Tx: tx, Parent: show.Parent, Motive: show.Motive}
	for _, f := range diff.Files {
		if f.NoteCode != jigd.NoteEmptyDir {
			plan.Changes = append(plan.Changes, Change{Path: f.Path, From: f.OldPath, Op: f.Op})
		}
	}
	return plan, nil
}

// CheckReason valida el motivo que escribe la persona; vacío si vale.
func CheckReason(reason string) string {
	return CheckReasonIn(idioma.Con(context.Background(), "es"), reason)
}

// CheckReasonIn es CheckReason en el idioma de ctx.
func CheckReasonIn(ctx context.Context, reason string) string {
	switch {
	case strings.TrimSpace(reason) == "":
		return textos.RevisionPropuestasEscribePorQue.T(ctx)
	case strings.ContainsAny(reason, "\n\r"):
		return textos.RevisionPropuestasMotivoUnaLinea.T(ctx)
	case len([]rune(reason)) > MaxReason:
		return textos.RevisionPropuestasMotivoLargo.T(ctx, MaxReason)
	}
	return ""
}

// input arma la petición a nombre de quien la hace.
func (s Service) input(ctx context.Context, project string, plan Plan, u store.User, reason string) jigd.RevertInput {
	human := u.Handle
	if u.Kind == "agent" {
		human = ""
		if u.ResponsibleUserID != nil {
			if r, err := s.Q.GetUser(ctx, *u.ResponsibleUserID); err == nil {
				human = r.Handle
			}
		}
	}
	ref := jigd.Ref(s.Trunk, plan.Tx)
	return jigd.RevertInput{
		Project: project, Trunk: s.Trunk, Tx: plan.Tx, Motive: reason,
		Task:  "Revertir " + ref,
		Agent: u.Handle, Human: human,
		Notes: fmt.Sprintf("Lo pidió %s desde jighub: revierte %s.", u.Handle, ref), // sin su motivo: puede llevar un título // idioma: no (se guarda en jig)
	}
}

// signed deja dicho que, por red, el `revert` lo firma quien lo pide.
func signed(ctx context.Context, u store.User) context.Context {
	return jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
}

// requestID es el `id` con que jig reconoce un envío repetido. Lleva quién, qué y la clave del envío resumidos, así que la clave
// de una persona nunca da con la respuesta de otra. Sin clave no hay nada que reconocer.
func requestID(ctx context.Context, p store.Project, u store.User, trunk string, tx uint64, key string) context.Context {
	if key == "" {
		return ctx
	}
	seed := fmt.Appendf(nil, "%s\x00%s\x00%d\x00%s", u.ID, p.ID, tx, key)
	if trunk != "" { // cada tronco numera lo suyo
		seed = fmt.Appendf(seed, "\x00%s", trunk)
	}
	sum := sha256.Sum256(seed)
	return jigd.WithRequestID(ctx, "jighub-revert-"+hex.EncodeToString(sum[:]))
}

// rehearse ensaya sin el permiso de borrar mucho, para que sea jig quien diga si lo frenaría; si lo frena, lo repite con él
// para saber el resto.
func (s Service) rehearse(ctx context.Context, project string, plan Plan, u store.User) (jigd.RevertRehearsal, *MassDelete, error) {
	in := s.input(ctx, project, plan, u, "vista previa")
	r, err := s.JD.RevertDryRun(ctx, in)
	if mass, braked := massDelete(err); braked {
		in.AllowMassDelete = true
		r, err = s.JD.RevertDryRun(ctx, in)
		return r, &mass, err
	}
	return r, nil, err
}

// deletes son los archivos que quita revertir @tx: los que creó y siguen en la punta. later son los cambios posteriores, fuera
// de lo que se revierte, que tocan sus archivos: lo que ellos ya borraron o movieron no se cuenta.
func (s Service) deletes(ctx context.Context, project string, tx uint64, files []jigd.RevertFile, later []jigd.LaterChange) ([]string, error) {
	touched := map[string]bool{}
	for _, l := range later {
		for _, path := range l.Paths {
			touched[path] = true
		}
	}
	var out []string
	ask := false
	for _, f := range files {
		// Una carpeta que quedó vacía sale como alta junto a lo que se borró dentro: no es un archivo.
		dir := slices.ContainsFunc(files, func(o jigd.RevertFile) bool { return strings.HasPrefix(o.Path, f.Path+"/") })
		if f.Op == "add" && !dir {
			out = append(out, f.Path)
			ask = ask || touched[f.Path]
		}
	}
	if !ask {
		return out, nil
	}
	since, err := s.JD.DiffRange(s.on(ctx), project, tx, 0, "", true)
	if err != nil {
		return nil, err
	}
	gone := map[string]bool{}
	for _, f := range since.Files {
		switch f.Op {
		case "delete":
			gone[f.Path] = true
		case "rename":
			gone[f.OldPath] = true
		}
	}
	return slices.DeleteFunc(out, func(path string) bool { return gone[path] }), nil
}

// Rehearse pregunta a jig qué haría la reversión.
func (s Service) Rehearse(ctx context.Context, project string, plan Plan, u store.User) (Preview, error) {
	ctx = signed(ctx, u)
	r, mass, err := s.rehearse(ctx, project, plan, u)
	if err != nil {
		return Preview{}, err
	}
	out := Preview{Tip: r.Tip, Zones: r.Zones, Clashes: clashes(r.Conflicts), Nothing: r.NothingToLand, Mass: mass}
	if !out.Nothing {
		if out.Deletes, err = s.deletes(ctx, project, plan.Tx, r.Files, r.Later); err != nil {
			return Preview{}, err
		}
	}
	if !r.Clean && len(out.Clashes) == 0 {
		return out, errors.New("jigd dice que la reversión choca y no dice en qué archivos") // idioma: no (interno)
	}
	return out, nil
}

// Apply entra la reversión. key identifica el envío: repetido, jig contesta lo de la primera vez. allowMassDelete es la
// confirmación de quien revierte de que se borre mucho. Devuelve *ClashError si choca, *MassDeleteError si jig frena el borrado
// y un *Error con CodeNothing si ya no hay qué deshacer.
func (s Service) Apply(ctx context.Context, p store.Project, plan Plan, u store.User, reason, key string, allowMassDelete bool) (Outcome, error) {
	ctx = signed(ctx, u)
	in := s.input(ctx, p.JigdProject, plan, u, strings.TrimSpace(reason))
	in.AllowMassDelete = allowMassDelete
	ctx, cancel := jigd.Uncut(ctx) // desde aquí jig puede entrar la reversión aunque se corte la petición
	defer cancel()
	done, err := s.JD.Revert(requestID(ctx, p, u, s.Trunk, plan.Tx, key), in)
	if err != nil {
		if mc, ok := jigd.ConflictOf(err); ok {
			return Outcome{}, &ClashError{Tx: plan.Tx, Tip: mc.Tip, Clashes: clashes(mc.Conflicts)}
		}
		if mass, braked := massDelete(err); braked {
			return Outcome{}, &MassDeleteError{Txs: []uint64{plan.Tx}, MassDelete: mass}
		}
		if u.Kind == "agent" && humanRequired(err) {
			return Outcome{}, askPerson(in.Human, p.Slug, s.Trunk, []uint64{plan.Tx})
		}
		return Outcome{}, err
	}
	switch {
	case done.NothingToLand:
		return Outcome{}, Nothing(plan.Tx)
	case done.IsPending():
		return Outcome{Pending: true, Approval: done.Approval}, nil
	}
	// El cambio ya está en el tronco: si no se puede anotar de quién es, no se le pide a la persona que lo repita.
	if err := autoria.RegistrarEnTronco(context.WithoutCancel(ctx), s.Q, p.ID, s.Trunk, done.Tx, u.ID, u.ID); err != nil {
		slog.ErrorContext(ctx, "no se pudo registrar la autoría", "tx", done.Tx, "error", err)
	}
	return Outcome{Tx: done.Tx}, nil
}

// ClashesIn son los choques con Why en el idioma de ctx, para la web; in no se toca.
func ClashesIn(ctx context.Context, in []proposals.Clash) []proposals.Clash {
	out := slices.Clone(in)
	for i := range out {
		for _, why := range []idioma.Texto{textos.RevisionPropuestasChoqueMismo, textos.RevisionPropuestasChoqueBorradoOMovido, textos.RevisionPropuestasChoqueModificado, textos.RevisionPropuestasChoqueRutaOcupada} {
			if out[i].Why == why.En(idioma.ES) {
				out[i].Why = why.T(ctx)
			}
		}
	}
	return out
}

// clashes traduce los choques de jig. «base» es lo que dejó @N, «mine» lo que había antes y «theirs» la punta.
func clashes(in []jigd.Conflict) []proposals.Clash {
	var out []proposals.Clash
	for _, c := range in {
		why := textos.RevisionPropuestasChoqueMismo
		switch {
		case c.TheirsHash == "":
			why = textos.RevisionPropuestasChoqueBorradoOMovido
		case c.MineHash == "":
			why = textos.RevisionPropuestasChoqueModificado
		case c.BaseHash == "":
			why = textos.RevisionPropuestasChoqueRutaOcupada
		}
		out = append(out, proposals.Clash{Path: c.Path, Why: why.En(idioma.ES), Txs: c.Txs})
	}
	return out
}

// Explain traduce lo que jighub o jig contestan al revertir; nil si no es un caso conocido.
func Explain(err error) *Error {
	var own *Error
	if errors.As(err, &own) {
		return own
	}
	var clash *ClashError
	if errors.As(err, &clash) {
		return says(http.StatusConflict, "conflict", clash.MessageIn)
	}
	var mass *MassDeleteError
	if errors.As(err, &mass) {
		return says(http.StatusConflict, "mass_delete", mass.MessageIn)
	}
	var review *jigd.ReviewError
	if errors.As(err, &review) {
		return failf(http.StatusForbidden, "forbidden", "%s", review.UserMessage())
	}
	var shut *jigd.ClosedGate
	if errors.As(err, &shut) {
		if shut.Motivo == authz.ReceiveOnlyPhrase { // proyecto enlazado: no es un freno que se levante solo
			return failf(http.StatusForbidden, authz.ReceiveOnlyCode, "%s", shut.Motivo)
		}
		return failf(http.StatusForbidden, "cannot_land_now", "%s", shut.Motivo)
	}
	var je *jigd.Error
	if !errors.As(err, &je) {
		return nil
	}
	switch je.Code {
	case "Closed":
		return says(http.StatusConflict, "conflict", textos.RevisionPropuestasTroncoCerrado.T)
	case jigd.CodeOutdated:
		return failf(http.StatusConflict, "outdated", "%s", motivo.Limpio(je.Message))
	case "Conflict":
		return says(http.StatusConflict, "conflict", textos.RevisionPropuestasTroncoCambioAlRevertir.T)
	case "CheckFailed":
		return says(http.StatusUnprocessableEntity, "check_failed", func(ctx context.Context) string { return textos.RevisionPropuestasFalloComprobacion.T(ctx, je.Message) })
	case "Forbidden":
		return says(http.StatusForbidden, "forbidden", func(ctx context.Context) string {
			return textos.RevisionPropuestasNoDejaEntrar.T(ctx, motivo.Limpio(je.Message))
		})
	case "Busy":
		return says(http.StatusServiceUnavailable, "busy", textos.RevisionPropuestasJigOcupado.T)
	case "InvalidArgument", "BlockedPath", "CaseCollision":
		return says(http.StatusUnprocessableEntity, "invalid", func(ctx context.Context) string {
			return textos.RevisionPropuestasJigRechazo.T(ctx, motivo.Limpio(je.Message))
		})
	}
	return nil
}
