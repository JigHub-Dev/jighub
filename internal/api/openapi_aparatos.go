package api

import "jighub/internal/authz"

// Documentación OpenAPI de las sesiones y aparatos (aparatos.go).
func init() {
	const who = "Una persona ve lo suyo, lo de sus agentes y, si es dueña de una organización, lo de los agentes de esa organización; su token " +
		"necesita `account.sessions`. El token de un agente no necesita permiso y solo alcanza lo del propio agente. Lo ajeno contesta " +
		"404, como lo que no existe. Nunca sale el valor de una credencial."
	for k, v := range map[string]opDoc{
		"GET " + sessionsRoute: {Tag: tCuenta, Summary: "Sesiones, aparatos y credenciales abiertas", Perm: authz.AccountSessions,
			Resp: accountSessionListJSON{}, Desc: who},
		"DELETE " + sessionsRoute + "/{kind}/{id}": {Tag: tCuenta, Summary: "Cerrar una sesión o credencial", Perm: authz.AccountSessions,
			NoContent: true, Desc: who + " Cerrar la de la propia petición la deja sin acceso."},
		"POST " + sessionsRoute + "/close-all": {Tag: tCuenta, Summary: "Cerrar todo lo de una cuenta", Perm: authz.AccountSessions,
			Body: accountCloseAllIn{}, Resp: accountClosedJSON{},
			Desc: who + " Cierra sesiones, aplicaciones y tokens de tu cuenta, o del agente que digas en `account`, menos la credencial de esta petición. Los ejecutores no. Cerrar lo de tu cuenta no para a tus agentes: ellos y sus tokens siguen activos (se paran en /ajustes/agentes)."},
	} {
		docs[k] = v
	}
}
