package terminal

// «jh token revocar-filtrado»: anula un secreto de jighub que se quedó a la vista, presentándolo (internal/api/
// credenciales_filtradas.go). No usa la sesión: no hace falta haber entrado ni que el secreto sea de quien lo escribe.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"jighub/internal/terminalid"
)

var reSecretoPresentable = regexp.MustCompile(`^jh_(pat|agt|oat|ort|scim|ocs|inv)_[A-Za-z0-9]{20,100}$`)

func ordenesRevocarFiltrado() []orden {
	return []orden{
		{ruta: "token revocar-filtrado", hacer: (*peticion).tokenRevocarFiltrado,
			ayuda: "Anula un token, secreto o enlace de jighub que encontraste a la vista, presentándolo. Se lee de una tubería, nunca como\nargumento (" +
				terminalid.Nombre + " token revocar-filtrado --servidor <dirección> < archivo). No hace falta haber entrado ni que sea tuyo. Contesta lo mismo\nvaliera o no; quien responde por él recibe el aviso. No se deshace."},
	}
}

func (p *peticion) tokenRevocarFiltrado() error {
	if p.e.EntradaEsTerminal {
		return uso("El secreto se pasa por una tubería (" + terminalid.Nombre + " token revocar-filtrado < archivo): tecleado quedaría a la vista.")
	}
	raw, err := io.ReadAll(io.LimitReader(p.e.Entrada, 4<<10))
	if err != nil {
		return fallo(salidaOtro, "No se pudo leer la entrada.")
	}
	token := strings.TrimSpace(string(raw))
	p.ocultos.anota(token)
	if !reSecretoPresentable.MatchString(token) {
		return uso("Lo que llegó por la entrada no es un token de jighub (empieza por jh_).")
	}
	base, err := p.servidorSinEntrar()
	if err != nil {
		return err
	}
	cuerpo, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		return err
	}
	r, err := pedir(p.ctx, p.e.Transporte, base, http.MethodPost, "/api/v1/credentials/revoke", nil, cuerpo, map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return err
	}
	if r.estado != http.StatusOK {
		return errorAPI(r)
	}
	if p.json() {
		return escribeJSON(p.e.Salida, p.ocultos, r.datos)
	}
	var res struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(r.datos, &res) != nil || res.Message == "" {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	p.di("%s", linea(res.Message))
	return nil
}

// servidorSinEntrar es a qué servidor mandar algo que no necesita sesión: --servidor, el del entorno o el de la sesión que haya.
func (p *peticion) servidorSinEntrar() (string, error) {
	if v, ok := p.valores["servidor"]; ok {
		return servidor(v)
	}
	if v := p.e.Var(variableServidor); v != "" {
		return servidor(v)
	}
	falta := uso("Di de qué servidor es: --servidor <dirección>.")
	alm, err := p.ranura()
	if errors.Is(err, errSinSesion) {
		return "", falta
	} else if err != nil {
		return "", err
	}
	s, err := alm.leerPropia()
	if errors.Is(err, errSinSesion) {
		return "", falta
	} else if err != nil {
		return "", err
	}
	return s.Servidor, nil
}
