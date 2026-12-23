package trunks

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Reservados son los marcadores que pone el servidor de jig: no se crean ni se mueven.
var Reservados = map[string]bool{"verde": true, "verde-completo": true, "punta": true}

var markerRE = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)

// ValidMarkerName comprueba el nombre de un marcador: empieza con letra (nunca solo números, para no confundirse con un @N) y
// no es uno de los reservados. Es la misma regla que aplica jig; se comprueba antes para decirlo con claridad.
func ValidMarkerName(n string) error {
	switch {
	case Reservados[n]:
		return fmt.Errorf("«%s» es un marcador que pone el servidor de jig", n)
	case !markerRE.MatchString(n):
		return errors.New("el nombre del marcador empieza con una letra y usa minúsculas, números y . _ - (hasta 64 caracteres)")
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
		out = append(out, Marker{Name: r.Name, Kind: "auto", Tx: *r.Tx, Reason: "Lo pone el servidor, no se crea ni se mueve a mano."})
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
}

func (e *Error) Error() string { return e.Msg }

// IsUserError dice si el fallo se muestra tal cual.
func IsUserError(err error) bool {
	var e *Error
	return errors.As(err, &e)
}

// needReason rechaza un motivo vacío: jig lo exige y lo guarda en la historia del marcador.
func needReason(reason string) error {
	if strings.TrimSpace(reason) == "" {
		return bad(badMarkerReason, "di por qué: el motivo queda en la historia del marcador")
	}
	return nil
}

// CreateMarker crea un marcador fijo o móvil en jig (`mark_create`). Un nombre usado o ya borrado lo rechaza jig (Conflict).
func (s *Service) CreateMarker(ctx context.Context, p store.Project, who Actor, name, kind string, tx uint64, reason string) error {
	ctx = signedBy(ctx, who)
	if err := ValidMarkerName(name); err != nil {
		return bad(badMarkerName, err.Error())
	}
	if kind != "fixed" && kind != "moving" {
		return bad(badMarkerKind, "el marcador es fijo (no se mueve, sirve de versión) o móvil")
	}
	if tx < 1 {
		return bad(badMarkerTx, "falta el @N al que apunta")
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
	msg := "El nombre @%s ya se usó y no se puede repetir, aunque su marcador se haya borrado. Elige otro nombre."
	switch {
	case strings.Contains(je.Message, "protegido"):
		msg = "El marcador @%s está protegido y no tienes permiso para moverlo ni borrarlo. Pídeselo a quien administra el proyecto."
	case strings.Contains(je.Message, "ya existe"):
		msg = "Ya hay un marcador @%s. Uno móvil se mueve a otro @N; para uno nuevo elige otro nombre."
	case strings.Contains(je.Message, "no se mueve"):
		msg = "El marcador @%s es fijo y no se mueve. Crea otro con un nombre nuevo."
	}
	return &Error{Code: je.Code, Msg: fmt.Sprintf(msg, name)}
}

// MoveMarker mueve un marcador móvil a otro @N.
func (s *Service) MoveMarker(ctx context.Context, p store.Project, who Actor, name string, tx uint64, reason string) error {
	ctx = signedBy(ctx, who)
	if tx < 1 {
		return bad(badMarkerTx, "falta el @N al que se mueve")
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
		return &Error{Msg: "los marcadores del servidor no se borran"}
	}
	if err := needReason(reason); err != nil {
		return err
	}
	actor, err := s.account(ctx, who)
	if err != nil {
		return err
	}
	if actor.Kind == "agent" {
		return &Error{Code: "Forbidden", Msg: fmt.Sprintf("Un marcador borrado no vuelve y su nombre no se puede usar nunca más: @%s lo borra una persona. Pídeselo; si es móvil, puedes moverlo a otro @N. No se borró nada.", name)}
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
		return &Error{Msg: err.Error()}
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
			return &Error{Msg: fmt.Sprintf("«%s» ya existe y apunta a @%d: un marcador fijo no se mueve ni se reutiliza", name, m.Tx)}
		}
	}
	if err := s.jig.MarkCreate(ctx, p.JigdProject, name, "fixed", tx, reason, who.Name); err != nil {
		return markerError(err, name)
	}
	s.changed(ctx, p, who, Change{Type: MarkerCreated, Name: name, Trunk: jigd.TrunkOf(ctx), Kind: "fixed", Tx: tx, Reason: reason})
	return nil
}
