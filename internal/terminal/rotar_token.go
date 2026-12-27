package terminal

// «jh token rotar»: el token con el que entraste cambia su secreto y jh guarda el nuevo (internal/api/token_propio.go).

import (
	"encoding/json"
	"net/http"
	"time"

	"jighub/internal/terminalid"
)

func ordenesTokenPropio() []orden {
	return []orden{
		{ruta: "token rotar", hacer: (*peticion).tokenRotar,
			ayuda: "Cambia el secreto del token con el que entraste (--con-token) y guarda el nuevo aquí: mismos permisos, proyectos y vencimiento.\nEl anterior deja de valer al instante, también donde lo tengas copiado. Las sesiones con código se renuevan solas."},
	}
}

func (p *peticion) tokenRotar() error {
	if p.fija != nil {
		// El secreto nuevo no habría dónde guardarlo y el del CI dejaría de valer.
		return uso("El token viene de " + variableToken + " y aquí no se puede guardar el nuevo: rótalo en la web y cambia el secreto.")
	}
	alm, err := p.ranura()
	if err != nil {
		return err
	}
	// Antes de pedir nada: el token viejo muere al contestar, así que hay que poder guardar el nuevo.
	if err := alm.preparar(); err != nil {
		return err
	}
	soltar, err := alm.cerrojo()
	if err != nil {
		return err
	}
	defer soltar()
	s, err := alm.leerPropia()
	if err != nil {
		return err
	}
	if s.Clase != claseToken {
		return uso("Entraste con un código, no con un token: tu sesión cambia su secreto sola.")
	}
	datos, err := p.api(http.MethodPost, "/api/v1/user/token/rotate", nil, nil)
	if err != nil {
		return err
	}
	var r struct {
		Token string `json:"token"`
		Info  struct {
			Name      string    `json:"name"`
			ExpiresAt time.Time `json:"expires_at"`
		} `json:"info"`
	}
	if json.Unmarshal(datos, &r) != nil || !reTokenLargo.MatchString(r.Token) {
		return fallo(salidaServidor, "El servidor no dio un token nuevo. Comprueba con «"+terminalid.Nombre+" quien» si el de antes sigue valiendo.")
	}
	s.Token = r.Token
	p.leida = nil
	if err := alm.guardar(s); err != nil {
		// Es la única copia: si no se enseña, se pierde.
		if p.json() { // en JSON también: es la única copia
			copia, mal := json.Marshal(map[string]any{"ok": false, "token": r.Token})
			if mal == nil {
				mal = escribeJSON(p.e.Salida, p.ocultos, copia)
			}
			if mal == nil {
				return err
			}
		}
		p.di("No se pudo guardar. El token anterior ya no vale; guarda tú el nuevo:\n%s", r.Token)
		return err
	}
	p.ocultos.anota(r.Token)
	p.avisarSinLlavero(alm)
	if p.json() {
		limpio, _ := json.Marshal(map[string]any{"ok": true, "name": r.Info.Name, "expires_at": r.Info.ExpiresAt})
		return escribeJSON(p.e.Salida, p.ocultos, limpio)
	}
	p.di("El token «%s» tiene secreto nuevo, guardado aquí. Vence %s, como antes.", linea(r.Info.Name), fecha(r.Info.ExpiresAt))
	return nil
}
