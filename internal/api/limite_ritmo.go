package api

// El cupo por minuto de quien lleva un token, que comparten la API y /mcp. Cada token de una persona y cada agente suyo tienen
// el suyo (TokenPerMinute) y todos juntos no pasan del techo de la cuenta (AccountPerMinute): crear más tokens no lo sube.
// Los agentes de una organización gastan de un cupo común (JIGHUB_ORG_AGENTS_PER_MINUTE) y cada uno puede llevarse como mucho
// la mitad: así uno solo no deja sin cupo a los demás.

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"jighub/internal/tokens"
)

// rate es lo que resultó de contar una petición.
type rate struct {
	limit, rem int // limit 0: sin tope
	reset      time.Time
	ok         bool
	over       string // con ok falso: qué tope se pasó y quién puede subirlo
	account    bool   // el que se pasó es el techo de la cuenta
}

// SetOrgAgentsLimit fija las peticiones por minuto que comparten los agentes de cada organización; 0: sin tope. Sin llamarlo,
// valen las de un token.
func (a *API) SetOrgAgentsLimit(perMinute int) { a.orgAgentsPerMinute = perMinute }

// count cuenta una petición en el cubo key. over lleva un %d para el tope.
func (a *API) count(key string, limit int, over string) rate {
	r := rate{limit: limit}
	r.rem, r.reset, r.ok = a.lim.take(key, limit)
	if !r.ok {
		r.over = fmt.Sprintf(over, limit)
	}
	return r
}

// ownKey es el cubo propio: el del agente, con los tokens que tenga, o el de cada token de la persona.
func ownKey(pr tokens.Principal, payer uuid.UUID) string {
	if pr.Actor.ID != payer {
		return "agente:" + pr.Actor.ID.String()
	}
	return "token:" + payer.String() + ":" + pr.Token.ID.String()
}

// spend gasta una petición del cupo de pr. payer es contra quién cuenta y org dice si es una organización.
func (a *API) spend(pr tokens.Principal, payer uuid.UUID, org bool) rate {
	if !org {
		// Lo suyo se mira antes: lo que se le niega no gasta del techo de la cuenta.
		own := a.count(ownKey(pr, payer), a.tokenLimit(), "Pasaste el límite de %d peticiones por minuto de este token o agente; "+
			"los demás de la cuenta tienen el suyo. Lo puede subir la administración de esta instalación.")
		if !own.ok {
			return own
		}
		all := a.count(rateKey(payer), a.accountLimit(), "Tu cuenta pasó las %d peticiones por minuto que suman tus tokens y los de tus "+
			"agentes. Ese techo lo puede subir la administración de esta instalación.")
		all.account = !all.ok
		if all.ok && own.rem < all.rem {
			return own // las cabeceras enseñan el que antes se va a acabar
		}
		return all
	}
	limit := a.orgAgentsLimit()
	if limit <= 0 {
		return rate{ok: true}
	}
	// La parte del agente se mira antes: lo que se le niega no gasta del cupo común.
	own := a.count("agente:"+pr.Actor.ID.String(), max(limit/2, 1), "Este agente pasó su parte: %d peticiones por minuto, la mitad de las que comparten "+
		"los agentes de la organización (la otra mitad queda para los demás). Sube si la administración de esta instalación sube el cupo común.")
	if !own.ok {
		return own
	}
	all := a.count(rateKey(payer), limit, "Los agentes de la organización pasaron las %d peticiones por minuto que comparten. "+
		"Ese cupo lo puede subir la administración de esta instalación.")
	if all.ok && own.rem < all.rem {
		return own // las cabeceras enseñan el que antes se va a acabar
	}
	return all
}
