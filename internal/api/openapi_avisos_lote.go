package api

import "jighub/internal/authz"

// La entrada de POST /api/v1/user/notifications/bulk (notificaciones_lote.go).

func init() {
	docs["POST /api/v1/user/notifications/bulk"] = opDoc{Tag: tCuenta, Summary: "Marcar varios avisos a la vez", Perm: authz.UserNotifications, Body: notificationBulkIn{}, Resp: notificationBulkOut{},
		Desc: "Lo mismo que `PUT /user/notifications/{id}` en hasta 100 avisos o menciones (`ids`), con un solo cambio para todos (`state`, `saved`, `snooze` o `mute`). `done` trae cómo quedó cada uno y `failed`, los que no, con su `code` y su motivo; que uno falle no detiene a los demás. Los repetidos cuentan una vez. Cuenta como una sola petición."}
}
