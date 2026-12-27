package proposals

// Cómo se dice que un cambio no entra: archivo por archivo, por qué y qué hacer después. Y lo demás que jig contesta a un `land` o
// un `graft` con el que se une una propuesta.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"jighub/internal/filtro"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
)

// NextStep es lo que se le pide a quien propone cuando su propuesta choca.
const NextStep = "Sube una versión nueva con tu cambio hecho sobre principal como está ahora («Subir una versión»; con jh, «jh propuesta version»)." // idioma: no (API; la web usa RevisionPropuestasSiguientePaso)

// Clash es un archivo que no entra limpio.
type Clash struct {
	Path string `json:"path"`
	Why  string `json:"why"`
	// Txs son los @N de principal que lo cambiaron desde que la propuesta se separó; vacío si no se sabe.
	Txs []uint64 `json:"txs,omitempty"`
	say saying   // Why en otro idioma, cuando lo vio el plan de jighub (merge.go)
}

// Said es c con su porqué en los dos idiomas: Why queda en español y WhyIn lo dice en el de quien mira.
func (c Clash) Said(why func(context.Context) string) Clash {
	c.Why, c.say = why(idioma.Con(context.Background(), "es")), why
	return c
}

// ChangedIn dice en qué @N cambió principal el archivo («@5, @7»); vacío si no se sabe.
func (c Clash) ChangedIn() string {
	refs := make([]string, len(c.Txs))
	for i, tx := range c.Txs {
		refs[i] = fmt.Sprintf("@%d", tx)
	}
	return strings.Join(refs, ", ")
}

// WhyIn es Why en el idioma de ctx. Why va en español: se guarda con la comprobación y lo lee la API.
func (c Clash) WhyIn(ctx context.Context) string {
	if c.say != nil && c.Why == c.say.es() {
		return c.say(ctx)
	}
	for _, t := range []idioma.Texto{textos.RevisionAgentesChoqueAmbos, textos.RevisionAgentesChoqueBorradoTronco, textos.RevisionAgentesChoqueBorradoPropuesta, textos.RevisionAgentesChoqueDosNuevos} {
		if c.Why == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	// El de restaurar una carpeta (internal/escritura/carpeta.go) lleva el @N.
	if at, ok := strings.CutPrefix(c.Why, textos.RevisionAgentesChoqueCambioDespues.T(idioma.Con(ctx, "es"), "")); ok {
		return textos.RevisionAgentesChoqueCambioDespues.T(ctx, at)
	}
	return c.Why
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

// Error va en español, que es lo que leen la API, MCP y jh; la web usa Say.
func (e *ErrNeedsUpdate) Error() string { return e.Say(idioma.Con(context.Background(), "es")) }

// Say es Error en el idioma de ctx.
func (e *ErrNeedsUpdate) Say(ctx context.Context) string {
	where := textos.RevisionAgentesChoqueDespues.T(ctx)
	if len(e.Clashes) > 0 {
		where = textos.RevisionAgentesChoqueEn.T(ctx, strings.Join(e.Paths(), ", "))
	}
	return textos.RevisionAgentesChoqueYaNoEntra.T(ctx, e.Tip, where, textos.RevisionPropuestasSiguientePaso.T(ctx))
}

// clashesOf traduce los choques de jig. «Mine» es la propuesta y «theirs», principal; un hash vacío es que ese lado no lo tiene.
func clashesOf(conflicts []jigd.Conflict) []Clash {
	out := make([]Clash, 0, len(conflicts))
	for _, c := range conflicts {
		why := textos.RevisionAgentesChoqueAmbos.En(idioma.ES)
		switch said := c.Reason(); {
		case said != "":
			why = said
		case c.TheirsHash == "":
			why = textos.RevisionAgentesChoqueBorradoTronco.En(idioma.ES)
		case c.MineHash == "":
			why = textos.RevisionAgentesChoqueBorradoPropuesta.En(idioma.ES)
		case c.BaseHash == "":
			why = textos.RevisionAgentesChoqueDosNuevos.En(idioma.ES)
		}
		out = append(out, Clash{Path: c.Path, Why: why, Txs: c.Txs})
	}
	return out
}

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
		return diTexto1(textos.RevisionAgentesChoqueNoSeUnio, jigd.Plain(err))
	case je.Code == "Closed":
		return diTexto(textos.RevisionAgentesChoqueCopiaCerrada)
	case je.Code == "Busy":
		return pasajero{diTexto(textos.RevisionAgentesChoqueOcupado)}
	case je.Code == jigd.CodeOutdated:
		return fail("%s", jigd.Plain(err))
	case d.Reason == "needs_squash":
		// jighub siempre une como un solo cambio: ver esto quiere decir que jig y jighub no se entienden.
		return diTexto(textos.RevisionAgentesChoqueNecesitaUnSolo)
	case d.Reason == "already_grafted":
		if d.Tx > 0 {
			return diTexto1(textos.RevisionAgentesChoqueYaEstaComo, d.Tx)
		}
		return diTexto(textos.RevisionAgentesChoqueYaEsta)
	case je.Code == "InvalidArgument" || je.Code == "BlockedPath" || je.Code == "CaseCollision":
		return diTexto1(textos.RevisionAgentesChoqueNoSeUnio, jigd.Plain(err))
	}
	return err
}
