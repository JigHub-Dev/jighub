package api

import "jighub/internal/authz"

// Documentación OpenAPI del aviso de la pantalla de entrada (aviso_entrada.go).
func init() {
	const who = " Solo la persona que administra la instalación, con un token sin límite de proyectos ni de organizaciones, que lleve `instance.manage`."
	docs["GET /api/v1/instance/signin-notice"] = opDoc{Tag: tCuenta, Summary: "Aviso de la pantalla de entrada", Perm: authz.InstanceManage, Resp: signInNoticeJSON{},
		Desc: "El aviso de uso o las condiciones que se enseñan antes de entrar; `text` vacío si no hay." + who}
	docs["PUT /api/v1/instance/signin-notice"] = opDoc{Tag: tCuenta, Summary: "Poner o quitar el aviso de la pantalla de entrada", Perm: authz.InstanceManage, Body: signInNoticeIn{}, Resp: signInNoticeJSON{},
		Desc: "Texto plano, hasta 2000 caracteres, un párrafo por línea; vacío lo quita. Lo ve cualquiera que llegue a la entrada." + who}
}
