package terminal

func ordenesAparatos() []orden {
	return []orden{
		{ruta: "sesiones", hacer: (*peticion).sesiones,
			ayuda: "Lo que puede actuar con tu cuenta sin volver a entrar: navegadores, jh, jig, aplicaciones y tokens, tuyos y de tus agentes,\ncon su último uso y desde dónde. Un agente ve lo suyo. Una persona marca «sesiones» al aprobar la terminal (jh entrar)."},
		{ruta: "sesion cerrar", args: "<clase> <id>", n: 2, hacer: (*peticion).sesionCerrar,
			ayuda: "Cierra una de las que enseña «sesiones». Si es la de esta orden, después hay que volver a entrar."},
		{ruta: "sesion cerrar-todas", opts: "[--cuenta AGENTE]", valores: []string{"cuenta"}, hacer: (*peticion).sesionCerrarTodas,
			ayuda: "Cierra todo lo de tu cuenta, o del agente de --cuenta, menos la credencial con la que se pide. Los ejecutores no."},
	}
}
