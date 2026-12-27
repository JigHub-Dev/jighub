package trunks

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Reservados son los marcadores que pone el servidor de jig: no se crean ni se mueven.
var Reservados = map[string]bool{"verde": true, "verde-completo": true, "punta": true}

var markerRE = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)

// ValidMarkerName comprueba el nombre de un marcador: empieza con letra (nunca solo números, para no confundirse con un @N) y
// no es uno de los reservados. Es la misma regla que aplica jig; se comprueba antes para decirlo con claridad.
func ValidMarkerName(n string) error {
	switch {
	case Reservados[n]:
		return fraseError{func(ctx context.Context) string { return textos.ProyectoBaseBMarcadorReservado.T(ctx, n) }}
	case !markerRE.MatchString(n):
		return fraseError{textos.ProyectoBaseBNombreMarcador.T}
	}
	return nil
}

// Marker es un marcador del tronco: uno de los del servidor (`@verde`, `@verde-completo`) o uno personalizado.
type Marker struct {
	Name      string
	Kind      string // auto (los del servidor) | fixed | moving
	Tx        uint64
	Reason    string
	By        string
	At        time.Time
	Protected bool
	Reverted  uint64 // @N de la reversión del cambio al que apunta (0 = no revertido)
	Warning   string
}

// Label es el nombre con la arroba, como se escribe en la CLI.
func (m Marker) Label() string { return "@" + m.Name }

// ReasonIn es Reason en el idioma de ctx: la de los marcadores del servidor la pone jighub; las demás, quien marcó.
func (m Marker) ReasonIn(ctx context.Context) string {
	if m.Kind == "auto" {
		return textos.ProyectoBaseBMarcadorServidor.T(ctx)
	}
	if tag, ok := strings.CutPrefix(m.Reason, "Versión "); ok && tag == m.Name { // idioma: no (lo guarda releases al publicar)
		return textos.RevisionTroncoMarcadorVersion.T(ctx, tag)
	}
	return m.Reason
}

// Markers lista los marcadores del tronco principal tal como los da jig (`markers`): `@verde-completo` y `@verde` si ya hay verde,
// y los personalizados. Los del servidor primero; dentro de cada grupo, el que apunta más arriba.
func (s *Service) Markers(ctx context.Context, p store.Project, pr PrincipalState) ([]Marker, error) {
	res, err := s.jig.Markers(ctx, p.JigdProject)
	if err != nil {
		return nil, err
	}
	var out []Marker
	for _, r := range res.Reserved {
		if r.Tx == nil || r.Name == "punta" {
			continue
		}
		out = append(out, Marker{Name: r.Name, Kind: "auto", Tx: *r.Tx, Reason: textos.ProyectoBaseBMarcadorServidor.En(idioma.ES)})
	}
	for _, m := range res.Markers {
		mk := Marker{Name: m.Name, Kind: m.Kind, Tx: m.Tx, Reason: m.Reason, By: m.CreatedBy, Protected: m.Protected, Warning: m.Warning}
		if m.CreatedMs > 0 {
			mk.At = time.UnixMilli(m.CreatedMs)
		}
		if m.RevertedBy != nil {
			mk.Reverted = *m.RevertedBy
		}
		out = append(out, mk)
	}
	for i := range out {
		if out[i].Reverted == 0 {
			out[i].Reverted = pr.Reverts[out[i].Tx]
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Kind == "auto") != (b.Kind == "auto") {
			return a.Kind == "auto"
		}
		return a.Tx > b.Tx
	})
	return out, nil
}

// jigError traslada un error de jig con texto para la persona (Conflict, Forbidden…) a un *Error que se muestra tal cual.
func jigError(err error) error {
	var je *jigd.Error
	if errors.As(err, &je) && (je.Code == "Conflict" || je.Code == "Forbidden" || je.Code == "InvalidArgument" || je.Code == "NotFound") {
		return &Error{Msg: jigd.Plain(err), Code: je.Code}
	}
	return trunkError(err, 0, 0) // `Closed`: un tronco cerrado solo se lee
}

// Error es un fallo con un texto para la persona. Code es el código de jig (Conflict, Forbidden, NotFound…) cuando el fallo viene de él.
type Error struct {
	Msg  string
	Code string
	// En TrunkLimit, qué tope se pasó, su cifra y cuántos hay (Resource vacío: no se sabe).
	Resource    string
	Limit, Used int
	dice        func(context.Context) string // Msg en el idioma que se pida; nil: Msg ya venía escrito
}

func (e *Error) Error() string { return e.Msg }

// Mensaje es Msg en el idioma de ctx.
func (e *Error) Mensaje(ctx context.Context) string {
	if e.dice == nil {
		return e.Msg
	}
	return e.dice(ctx)
}

// fallo es un *Error con un texto de jighub.
func fallo(code string, dice func(context.Context) string) *Error {
	return &Error{Msg: dice(textos.ProyectoBaseBEnEspanol), Code: code, dice: dice}
}

// fraseError es un fallo con texto en los dos idiomas que no es un *Error: IsUserError no lo cuenta.
type fraseError struct{ dice func(context.Context) string }

func (e fraseError) Error() string { return e.dice(textos.ProyectoBaseBEnEspanol) }

// Mensaje es Error en el idioma de ctx.
func (e fraseError) Mensaje(ctx context.Context) string { return e.dice(ctx) }

// dicho es el texto de err en el idioma que se pida.
func dicho(err error) func(context.Context) string {
	return func(ctx context.Context) string {
		var m interface{ Mensaje(context.Context) string }
		if errors.As(err, &m) {
			return m.Mensaje(ctx)
		}
		return err.Error()
	}
}

// IsUserError dice si el fallo se muestra tal cual.
func IsUserError(err error) bool {
	var e *Error
	return errors.As(err, &e)
}

// needReason rechaza un motivo vacío: jig lo exige y lo guarda en la historia del marcador.
func needReason(reason string) error {
	if strings.TrimSpace(reason) == "" {
		return bad(badMarkerReason, textos.ProyectoBaseBDiPorQue.T)
	}
	return nil
}

// CreateMarker crea un marcador fijo o móvil en jig (`mark_create`). Un nombre usado o ya borrado lo rechaza jig (Conflict).
func (s *Service) CreateMarker(ctx context.Context, p store.Project, who Actor, name, kind string, tx uint64, reason string) error {
	ctx = signedBy(ctx, who)
	if err := ValidMarkerName(name); err != nil {
		return bad(badMarkerName, dicho(err))
	}
	if kind != "fixed" && kind != "moving" {
		return bad(badMarkerKind, textos.ProyectoBaseBFijoOMovil.T)
	}
	if tx < 1 {
		return bad(badMarkerTx, textos.ProyectoBaseBFaltaNApunta.T)
	}
	if err := needReason(reason); err != nil {
		return err
	}
	if err := s.GuardName(ctx, p, who, name); err != nil {
		return err
	}
	if err := s.jig.MarkCreate(ctx, p.JigdProject, name, kind, tx, reason, who.Name); err != nil {
		return taken(markerError(err, name), badMarkerTaken)
	}
	s.changed(ctx, p, who, Change{Type: MarkerCreated, Name: name, Trunk: jigd.TrunkOf(ctx), Kind: kind, Tx: tx, Reason: reason})
	return nil
}

// markerError es jigError para un marcador. Sus `Conflict` se dicen aquí: el texto de jig habla de su CLI y el general de
// jigd.Plain habla de unir cambios.
func markerError(err error, name string) error {
	var je *jigd.Error
	if !errors.As(err, &je) || je.Code != "Conflict" {
		return jigError(err)
	}
	msg := textos.ProyectoBaseBNombreUsado
	switch je.Reason() {
	case jigd.ReasonProtected:
		msg = textos.ProyectoBaseBMarcadorProtegido
	case jigd.ReasonExists:
		msg = textos.ProyectoBaseBMarcadorYaHay
	case jigd.ReasonFixed:
		msg = textos.ProyectoBaseBMarcadorEsFijo
	}
	return fallo(je.Code, func(ctx context.Context) string { return msg.T(ctx, name) })
}

// MoveMarker mueve un marcador móvil a otro @N.
func (s *Service) MoveMarker(ctx context.Context, p store.Project, who Actor, name string, tx uint64, reason string) error {
	ctx = signedBy(ctx, who)
	if tx < 1 {
		return bad(badMarkerTx, textos.ProyectoBaseBFaltaNMueve.T)
	}
	if err := needReason(reason); err != nil {
		return err
	}
	if err := s.GuardName(ctx, p, who, name); err != nil {
		return err
	}
	if err := s.jig.MarkMove(ctx, p.JigdProject, name, tx, reason, who.Name); err != nil {
		return markerError(err, name)
	}
	s.changed(ctx, p, who, Change{Type: MarkerMoved, Name: name, Trunk: jigd.TrunkOf(ctx), Tx: tx, Reason: reason})
	return nil
}

// DeleteMarker borra un marcador. La historia queda en jig y el nombre no se reutiliza: no vuelve ni con una papelera, así que
// un agente no borra ninguno. La regla vale para todas las rutas.
func (s *Service) DeleteMarker(ctx context.Context, p store.Project, who Actor, name, reason string) error {
	ctx = signedBy(ctx, who)
	if Reservados[name] {
		return fallo("", textos.ProyectoBaseBServidorNoSeBorra.T)
	}
	if err := needReason(reason); err != nil {
		return err
	}
	actor, err := s.account(ctx, who)
	if err != nil {
		return err
	}
	if actor.Kind == "agent" {
		return fallo("Forbidden", func(ctx context.Context) string { return textos.ProyectoBaseBAgenteNoBorra.T(ctx, name) })
	}
	if err := s.GuardName(ctx, p, who, name); err != nil {
		return err
	}
	if err := s.jig.MarkDelete(ctx, p.JigdProject, name, reason, who.Name); err != nil {
		return markerError(err, name)
	}
	s.changed(ctx, p, who, Change{Type: MarkerDeleted, Name: name, Trunk: jigd.TrunkOf(ctx), Reason: reason})
	return nil
}

// EnsureFixedTag crea el marcador fijo de una versión en jig. Si ya existe, fijo y en el mismo @N, no hace nada; en otro @N es un error:
// un marcador fijo no se mueve ni se reutiliza.
func (s *Service) EnsureFixedTag(ctx context.Context, p store.Project, who Actor, name string, tx uint64, reason string) error {
	ctx = signedBy(ctx, who)
	if err := ValidMarkerName(name); err != nil {
		return fallo("", dicho(err))
	}
	// Antes de mirar si ya existe: publicar sobre un marcador protegido puesto por otro también pide mantener.
	if err := s.GuardName(ctx, p, who, name); err != nil {
		return err
	}
	res, err := s.jig.Markers(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	for _, m := range res.Markers {
		if strings.EqualFold(m.Name, name) {
			if m.Kind == "fixed" && m.Tx == tx {
				return nil
			}
			return fallo("", func(ctx context.Context) string { return textos.ProyectoBaseBMarcadorApunta.T(ctx, name, m.Tx) })
		}
	}
	if err := s.jig.MarkCreate(ctx, p.JigdProject, name, "fixed", tx, reason, who.Name); err != nil {
		return markerError(err, name)
	}
	s.changed(ctx, p, who, Change{Type: MarkerCreated, Name: name, Trunk: jigd.TrunkOf(ctx), Kind: "fixed", Tx: tx, Reason: reason})
	return nil
}
