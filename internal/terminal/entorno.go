package terminal

// Sin nadie delante (una CI, un despliegue, un agente): con JH_TOKEN (o JH_TOKEN_FILE) y JH_SERVIDOR cada orden usa ese
// token contra ese servidor, sin «entrar» y sin escribir nada en disco. Manda sobre las sesiones guardadas, que ni se leen,
// y se quita del entorno antes de arrancar ningún otro programa. El servidor lo dice siempre el entorno: un --servidor
// distinto no se lo lleva. «jh subir --ci» sigue su propio camino (subir_ci.go).

import "jighub/internal/terminalid"

// ordenesDeLoGuardado administran las sesiones de este disco: el token del entorno no pinta nada en ellas.
var ordenesDeLoGuardado = []string{"alias lista", "alias poner", "alias quitar", "entrar", "salir", "servidor usar", "servidor soltar"}

// sesionGuardadaODelEntorno es la del entorno o la de la orden tal como está guardada, sin renovarla.
func (p *peticion) sesionGuardadaODelEntorno() (sesion, error) {
	if p.fija != nil {
		return *p.fija, nil
	}
	alm, err := p.ranura()
	if err != nil {
		return sesion{}, err
	}
	return alm.leerPropia()
}

// sesionDelEntorno deja en p.fija la sesión del entorno, si hay token en él.
func (p *peticion) sesionDelEntorno() error {
	if p.e.Var(variableToken) == "" && p.e.Var(variableTokenArchivo) == "" {
		return nil
	}
	direccion := p.e.Var(variableServidor)
	token, err := p.tokenDelEntorno()
	if err != nil {
		return err
	}
	if direccion == "" {
		return uso("Hay un token en el entorno y falta decir de qué servidor es: " + variableServidor + "=https://... (o quita " +
			variableToken + " para usar la sesión guardada de " + terminalid.Nombre + ").")
	}
	base, err := servidor(direccion)
	if err != nil {
		return err
	}
	if v, ok := p.valores["servidor"]; ok {
		pedido, err := servidor(v)
		if err != nil {
			return err
		}
		if pedido != base {
			return uso("El token del entorno es para " + base + " (" + variableServidor + "): no se manda a otro servidor.")
		}
	}
	p.fija, p.destino = &sesion{Servidor: base, Clase: claseToken, Token: token}, base
	return nil
}
