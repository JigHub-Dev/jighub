package terminal

func ordenesFragmentos() []orden {
	return []orden{
		{ruta: "fragmentos", opts: "[--papelera | --de USUARIO] [--buscar TEXTO] " + optPagina, marcas: []string{"papelera"}, valores: append([]string{"de", "buscar"}, paginadas...), hacer: (*peticion).fragmentos,
			ayuda: "Tus fragmentos (archivos sueltos que se comparten con un enlace); un agente ve los que él creó. --papelera, los borrados que\nse pueden recuperar; --de, los públicos de una persona. --buscar, solo los que llevan ese texto en la descripción, los nombres o el contenido."},
		{ruta: "fragmento ver", args: "<fragmento>", opts: "[--version N] [--archivo NOMBRE] [--a RUTA]", n: 1, valores: []string{"version", "archivo", "a"}, hacer: (*peticion).fragmentoVer,
			ayuda: "Un fragmento con sus archivos, por su enlace. --version, como estaba entonces; --a guarda un archivo tal cual en uno nuevo."},
		{ruta: "fragmento historia", args: "<fragmento>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).fragmentoHistoria,
			ayuda: "Las versiones de un fragmento."},
		{ruta: "fragmento crear", opts: "--poner [NOMBRE=]ARCHIVO,... [--descripcion T] [--visibilidad secreto|privado|publico]", valores: []string{"poner", "descripcion", "visibilidad"}, hacer: (*peticion).fragmentoCrear,
			ayuda: "Guarda archivos de texto y devuelve el enlace. Nace secreto (lo lee quien tenga el enlace: no guardes claves).\nCon nombre=- lee ese archivo de la entrada. Publicar en un perfil no lo puede un agente."},
		{ruta: "fragmento editar", args: "<fragmento>", opts: "[--poner [NOMBRE=]ARCHIVO,...] [--quitar NOMBRE,...] [--descripcion T] [--visibilidad V] [--version N]", n: 1,
			valores: []string{"poner", "quitar", "descripcion", "visibilidad", "version"}, hacer: (*peticion).fragmentoEditar,
			ayuda: "Cambia un fragmento. --poner añade o reemplaza archivos y --quitar los saca; lo demás se queda. Con --version, la que leíste:\nsi ya hay otra, no se cambia nada."},
		{ruta: "fragmento borrar", args: "<fragmento>", n: 1, hacer: (*peticion).fragmentoBorrar,
			ayuda: "Manda un fragmento a la papelera: deja de verse y se puede recuperar. Eliminarlo de verdad es de una persona."},
		{ruta: "fragmento restaurar", args: "<fragmento>", n: 1, hacer: (*peticion).fragmentoRestaurar,
			ayuda: "Saca un fragmento de la papelera. Un agente solo recupera lo que mandó él."},
		{ruta: "fragmento copiar", args: "<fragmento>", n: 1, hacer: (*peticion).fragmentoCopiar,
			ayuda: "Guarda como propios los archivos de un fragmento que puedes ver."},
		{ruta: "fragmento comentarios", args: "<fragmento>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).fragmentoComentarios,
			ayuda: "Los comentarios de un fragmento."},
		{ruta: "fragmento comentar", args: "<fragmento>", opts: optTexto, n: 1, valores: conTexto, hacer: (*peticion).fragmentoComentar,
			ayuda: "Comenta en un fragmento."},
	}
}
