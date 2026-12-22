package proposals

// Cómo se dice que un cambio no entra: archivo por archivo, por qué y qué hacer después. Y lo demás que jig contesta a un `land` o
// un `graft` con el que se une una propuesta.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"jighub/internal/filtro"
	"jighub/internal/jigd"
)

// NextStep es lo que se le pide a quien propone cuando su propuesta choca.
const NextStep = "Sube una versión nueva («Subir una versión») que repita el cambio en esos archivos sobre principal como está ahora."

// Clash es un archivo que no entra limpio.
type Clash struct {
	Path string `json:"path"`
	Why  string `json:"why"`
	// Txs son los @N de principal que lo cambiaron desde que la propuesta se separó; vacío si no se sabe.
	Txs []uint64 `json:"txs,omitempty"`
}

// ChangedIn dice en qué @N cambió principal el archivo («@5, @7»); vacío si no se sabe.
func (c Clash) ChangedIn() string {
	refs := make([]string, len(c.Txs))
	for i, tx := range c.Txs {
		refs[i] = fmt.Sprintf("@%d", tx)
	}
	return strings.Join(refs, ", ")
}

// ErrNeedsUpdate dice que la propuesta no entra limpia sobre la punta: hay que actualizarla. No se guardó nada.
type ErrNeedsUpdate struct {
	Tip uint64
	// At es el cambio de la propuesta (`tronco@N`) en el que jig paró la unión; vacío si el choque lo vio jighub.
	At      string
	Clashes []Clash
}

// Paths son las rutas que chocan.
func (e *ErrNeedsUpdate) Paths() []string {
	out := make([]string, len(e.Clashes))
	for i, c := range e.Clashes {
		out[i] = c.Path
	}
	return out
}

func (e *ErrNeedsUpdate) Error() string {
	where := "con lo que entró después"
	if len(e.Clashes) > 0 {
		where = "en " + strings.Join(e.Paths(), ", ")
	}
	return fmt.Sprintf("La propuesta ya no entra limpia sobre @%d: choca %s. No se guardó nada. %s", e.Tip, where, NextStep)
}

// clashesOf traduce los choques de jig. «Mine» es la propuesta y «theirs», principal; un hash vacío es que ese lado no lo tiene.
func clashesOf(conflicts []jigd.Conflict) []Clash {
	out := make([]Clash, 0, len(conflicts))
	for _, c := range conflicts {
		why := "la propuesta y principal lo cambiaron a la vez y jig no puede combinarlo"
		switch {
		case c.TheirsHash == "":
			why = "principal lo borró o lo movió y la propuesta lo cambia"
		case c.MineHash == "":
			why = "la propuesta lo borra y principal lo cambió"
		case c.BaseHash == "":
			why = "la propuesta y principal crearon este archivo con contenido distinto"
		}
		out = append(out, Clash{Path: c.Path, Why: why, Txs: c.Txs})
	}
	return out
}

// needsSquash es lo que se dice si jig no deja entrar paso a paso un tramo que toca una zona protegida. jighub siempre une como un
// solo cambio, así que verlo quiere decir que jig y jighub no se entienden.
const needsSquash = "La propuesta toca una parte protegida del proyecto que necesita la aprobación de una persona, y solo se puede unir como un único cambio. No se guardó nada: pulsa «Unir» otra vez y, si sigue igual, avisa a quien administra la instalación."

// mapLandErr traduce los errores de `land` y `graft` a lo que se le dice a quien une. tip es la punta que se miró y seen, los
// choques que ya se conocían, por si jig no los nombra.
func mapLandErr(err error, tip uint64, seen []Clash) error {
	var shut *jigd.ClosedGate
	if errors.As(err, &shut) { // tal cual: su frase ya está escrita y «Unir cuando pase» la reconoce
		return shut
	}
	var je *jigd.Error
	if !errors.As(err, &je) {
		return err
	}
	var d struct {
		Reason string `json:"reason"`
		Tx     uint64 `json:"tx"`
	}
	_ = json.Unmarshal(je.Details, &d)
	if msg, ok := filtro.Refusal(err); ok {
		return fail("%s", msg)
	}
	switch {
	case je.Code == "Forbidden":
		return forbidden(je)
	case je.Code == "Conflict":
		out := &ErrNeedsUpdate{Tip: tip, Clashes: seen}
		if mc, ok := jigd.ConflictOf(err); ok {
			out.Clashes, out.At = clashesOf(mc.Conflicts), mc.ClashesAt
			if mc.Tip > 0 {
				out.Tip = mc.Tip
			}
		}
		return out
	case je.Code == "CheckFailed":
		return fail("No se unió. %s", jigd.Plain(err))
	case je.Code == "Closed":
		return fail("No se unió porque su copia de prueba está cerrada. Vuelve a pulsar «Unir»; si sigue igual, sube una versión nueva.")
	case je.Code == "Busy":
		return pasajero{fail("El proyecto está ocupado con otros cambios. Espera unos segundos y pulsa «Unir» otra vez.")}
	case je.Code == jigd.CodeOutdated:
		return fail("%s", jigd.Plain(err))
	case d.Reason == "needs_squash":
		return fail(needsSquash)
	case d.Reason == "already_grafted":
		as := ""
		if d.Tx > 0 {
			as = fmt.Sprintf(" como @%d", d.Tx)
		}
		return fail("La propuesta ya está en el proyecto%s. Ciérrala.", as)
	case je.Code == "InvalidArgument" || je.Code == "BlockedPath" || je.Code == "CaseCollision":
		return fail("No se unió. %s", jigd.Plain(err))
	}
	return err
}
