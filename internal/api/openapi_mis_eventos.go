package api

import "jighub/internal/authz"

// La entrada de GET /api/v1/user/events (mis_eventos.go).

// pWait es «?wait=» de las dos listas de eventos (eventos_espera.go).
var pWait = Param{Name: "wait", In: "query", Type: "integer", Desc: "Segundos que se puede aguardar, de 0 (no aguarda) a 30; más se queda en 30. Si no hay nada tras el cursor, la petición no contesta hasta que lo haya o venza, y contesta como siempre (`data` vacío y su cursor). Cuenta como una sola petición. No aguarda con `start=now`, sin token, ni cuando hay demasiadas esperas a la vez (32 por cuenta, contando sus agentes): entonces contesta enseguida, así que ante una página vacía que llega al momento, deja pasar unos segundos."}

func init() {
	docs["GET /api/v1/user/events"] = opDoc{Tag: tCuenta, Summary: "Lo tuyo desde tu último cursor", Perm: authz.UserRead, List: true, Resp: notificationJSON{},
		Query: paged(Param{Name: "start", In: "query", Type: "string", Enum: []string{"now"}, Desc: "Sin `cursor`: `now` no devuelve nada y da el cursor de este momento, para recoger solo lo que pase después."}, pWait),
		Desc:  "Tus avisos y menciones en el orden en que cambiaron, del más viejo al más nuevo, para sondear sin webhooks. `next_cursor` **siempre** viene (aunque la página esté vacía): guárdalo y vuelve a llamar con él; `data` vacío es que estás al día. Trae también lo ya hecho o pospuesto. Marcar un aviso no lo hace volver a salir; uno que suma algo nuevo (un resumen, un hilo) sale otra vez con el mismo `id`. Lo de los últimos 10 segundos sale en la llamada siguiente. Se lee como la bandeja: un token limitado a proyectos solo recibe los que alcanza, y un agente, los suyos. Los eventos de un proyecto entero son `GET /projects/{org}/{project}/events`."}
}
