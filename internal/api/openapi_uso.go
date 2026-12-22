package api

import "jighub/internal/authz"

const tUsage = "Uso de la API"

func init() {
	tagDescs = append(tagDescs, struct{ Tag, Desc string }{tUsage, "Cuántas peticiones hizo cada token y cada aplicación, para su dueño. Solo con un token personal o de agente sin límite de proyectos."})
	days := Param{Name: "days", In: "query", Type: "integer", Desc: "Cuántos días, contando hoy (1 a 30; por omisión 30)."}
	for k, v := range map[string]opDoc{
		"GET /api/v1/user/usage": {Tag: tUsage, Summary: "Uso de tus tokens y aplicaciones", Perm: authz.UserRead, Resp: accountUsageJSON{}, Query: []Param{days},
			Desc: "Cada token tuyo y cada aplicación que autorizaste, con sus errores, rechazos por límite y rutas más usadas (por patrón). Las cifras llegan con hasta 30 s de retraso."},
		"GET /api/v1/agents/{handle}/usage": {Tag: tUsage, Summary: "Uso de los tokens de un agente", Perm: authz.UserRead, Resp: accountUsageJSON{}, Query: []Param{days},
			Desc: "Para quien puede administrar el agente; el de una organización pide además org.read. A los demás, 404."},
		"GET /api/v1/apps/{client}/usage": {Tag: tUsage, Summary: "Uso total de una aplicación tuya", Perm: authz.UserRead, Resp: appUsageJSON{}, Query: []Param{days},
			Desc: "La suma de todas las personas que la usan, sin decir quiénes. Para su dueña o una dueña de la organización dueña (con org.read); a los demás, 404."},
	} {
		docs[k] = v
	}
}
