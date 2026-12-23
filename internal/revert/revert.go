// Package revert deshace un @N del tronco principal desde jighub (web y API) con la operación `revert` de jig.
//
// La unión la hace jig en tres vías sobre la punta: lo que entró después se conserva y, si choca, no entra nada. El registro que
// queda es de clase `revert` y apunta al @N, que sigue en la historia.
package revert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// MaxReason es lo que admite el motivo que escribe la persona, en caracteres.
const MaxReason = 200

// Error es un motivo para no revertir, con el texto que se le dice a quien lo pide.
type Error struct {
	Status int
	Code   string // código de la API
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func failf(status int, code, format string, a ...any) *Error {
	return &Error{Status: status, Code: code, Msg: fmt.Sprintf(format, a...)}
}

// CodeNothing es el código de «no hay nada que revertir».
const CodeNothing = "nothing_to_revert"

// Nothing es el error de «ya está deshecho».
func Nothing(tx uint64) *Error {
	return failf(http.StatusConflict, CodeNothing, "No hay nada que revertir: el tronco ya no tiene lo que puso @%d.", tx)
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
	return fmt.Sprintf("@%d no se puede revertir solo sobre @%d: choca en %s. No se guardó nada. %s", e.Tx, e.Tip, strings.Join(paths, ", "), NextStep)
}

// NextStep es lo que se puede hacer cuando la reversión choca.
const NextStep = "Revierte antes los cambios posteriores que tocaron esos archivos, del más nuevo al más viejo, o corrige los archivos a mano sobre la punta."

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

// Preview es lo que haría la reversión sin escribir nada.
type Preview struct {
	Tip     uint64
	Clashes []proposals.Clash
	// Nothing dice que el tronco ya no tiene lo que @N puso.
	Nothing bool
	// Zones son las zonas protegidas que retendrían el cambio.
	Zones []string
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
		return Plan{}, failf(http.StatusUnprocessableEntity, "no_parent", "@%d es el primer cambio del proyecto: no hay un estado anterior al que volver.", tx)
	}
	diff, err := s.JD.DiffStat(ctx, project, tx)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{Tx: tx, Parent: show.Parent, Motive: show.Motive}
	for _, f := range diff.Files {
		if f.Note != "carpeta vacía" {
			plan.Changes = append(plan.Changes, Change{Path: f.Path, From: f.OldPath, Op: f.Op})
		}
	}
	return plan, nil
}

// CheckReason valida el motivo que escribe la persona; vacío si vale.
func CheckReason(reason string) string {
	switch {
	case strings.TrimSpace(reason) == "":
		return "Escribe por qué se revierte: es el «por qué» que jig guarda con el cambio."
	case strings.ContainsAny(reason, "\n\r"):
		return "El motivo es una sola línea."
	case len([]rune(reason)) > MaxReason:
		return fmt.Sprintf("El motivo admite hasta %d caracteres.", MaxReason)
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
		Notes: fmt.Sprintf("Lo pidió %s desde jighub: revierte %s.", u.Handle, ref), // sin su motivo: puede llevar un título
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

// Rehearse pregunta a jig qué haría la reversión.
func (s Service) Rehearse(ctx context.Context, project string, plan Plan, u store.User) (Preview, error) {
	ctx = signed(ctx, u)
	r, err := s.JD.RevertDryRun(ctx, s.input(ctx, project, plan, u, "vista previa"))
	if err != nil {
		return Preview{}, err
	}
	out := Preview{Tip: r.Tip, Zones: r.Zones, Clashes: clashes(r.Conflicts), Nothing: r.NothingToLand}
	if !r.Clean && len(out.Clashes) == 0 {
		return out, errors.New("jigd dice que la reversión choca y no dice en qué archivos")
	}
	return out, nil
}

// Apply entra la reversión. key identifica el envío: repetido, jig contesta lo de la primera vez. Devuelve *ClashError si choca y
// un *Error con CodeNothing si ya no hay qué deshacer.
func (s Service) Apply(ctx context.Context, p store.Project, plan Plan, u store.User, reason, key string) (Outcome, error) {
	ctx = signed(ctx, u)
	in := s.input(ctx, p.JigdProject, plan, u, strings.TrimSpace(reason))
	ctx, cancel := jigd.Uncut(ctx) // desde aquí jig puede entrar la reversión aunque se corte la petición
	defer cancel()
	done, err := s.JD.Revert(requestID(ctx, p, u, s.Trunk, plan.Tx, key), in)
	if err != nil {
		if mc, ok := jigd.ConflictOf(err); ok {
			return Outcome{}, &ClashError{Tx: plan.Tx, Tip: mc.Tip, Clashes: clashes(mc.Conflicts)}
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

// clashes traduce los choques de jig. «base» es lo que dejó @N, «mine» lo que había antes y «theirs» la punta.
func clashes(in []jigd.Conflict) []proposals.Clash {
	var out []proposals.Clash
	for _, c := range in {
		why := "un cambio posterior tocó lo mismo y jig no puede combinarlo con la reversión"
		switch {
		case c.TheirsHash == "":
			why = "un cambio posterior lo borró o lo movió"
		case c.MineHash == "":
			why = "revertir lo borra, porque lo creó este cambio, y un cambio posterior lo modificó"
		case c.BaseHash == "":
			why = "este cambio lo borró y uno posterior creó otro archivo en la misma ruta"
		}
		out = append(out, proposals.Clash{Path: c.Path, Why: why, Txs: c.Txs})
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
		return failf(http.StatusConflict, "conflict", "%s", clash.Error())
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
		return failf(http.StatusConflict, "conflict", "Ese tronco está cerrado y no admite cambios, ni se reabre. El arreglo va a principal y, si hace falta, se lleva desde allí a un tronco de versión abierto.")
	case jigd.CodeOutdated:
		return failf(http.StatusConflict, "outdated", "%s", motivo.Limpio(je.Message))
	case "Conflict":
		return failf(http.StatusConflict, "conflict", "El tronco cambió mientras se revertía y jig no pudo unirlo. No se guardó nada: vuelve a intentarlo.")
	case "CheckFailed":
		return failf(http.StatusUnprocessableEntity, "check_failed", "jig no entró la reversión: el comando de comprobación del proyecto falló. Arregla a mano sobre la punta lo que dice (o revierte antes lo que depende de ese cambio) y súbelo como un cambio normal o una propuesta. %s", je.Message)
	case "Forbidden":
		return failf(http.StatusForbidden, "forbidden", "jig no deja entrar este cambio: %s", motivo.Limpio(je.Message))
	case "Busy":
		return failf(http.StatusServiceUnavailable, "busy", "jig está ocupado con otros cambios. Espera unos segundos e inténtalo otra vez.")
	case "InvalidArgument", "BlockedPath", "CaseCollision":
		return failf(http.StatusUnprocessableEntity, "invalid", "jig rechazó la reversión: %s", motivo.Limpio(je.Message))
	}
	return nil
}
