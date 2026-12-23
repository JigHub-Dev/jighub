package terminal

func ordenesBusquedas() []orden {
	return []orden{
		{ruta: "busquedas", hacer: (*peticion).busquedas,
			ayuda: "Tus búsquedas de código guardadas, que avisan cuando aparece algo nuevo. Solo de personas."},
		{ruta: "busqueda guardar", args: "<texto>", opts: "[--regex] [--mayusculas] [--palabra]", n: 1, marcas: []string{"regex", "mayusculas", "palabra"}, hacer: (*peticion).busquedaGuardar,
			ayuda: "Guarda una búsqueda de código (como «buscar»): te avisa cuando aparece una línea nueva que coincide en un proyecto\nque puedes leer. Lo que ya hay no avisa. Con «proyecto:org/nombre tronco:v1» vigila ese tronco."},
		{ruta: "busqueda quitar", args: "<id>", n: 1, hacer: (*peticion).busquedaQuitar,
			ayuda: "Quita una búsqueda guardada."},
		{ruta: "busqueda evolucion", args: "<id>", opts: "[--csv]", n: 1, marcas: []string{"csv"}, hacer: (*peticion).busquedaEvolucion,
			ayuda: "Cuántas coincidencias tiene una búsqueda guardada en cada proyecto a lo largo de sus @N, y su meta. Con --csv, el archivo. Solo de quien la guardó, no de agentes."},
		{ruta: "busqueda meta", args: "<id> <líneas|ninguna>", n: 2, hacer: (*peticion).busquedaMeta,
			ayuda: "A cuántas líneas quieres llegar con una búsqueda guardada (0, para eliminar algo). Con meta, te avisa cuando las coincidencias\nde un proyecto suben. «ninguna» la quita."},
		{ruta: "busqueda muestra", args: "<id>", opts: "[--desde N]", n: 1, valores: []string{"desde"}, hacer: (*peticion).busquedaMuestra,
			ayuda: "Pide contar unos pocos cambios anteriores de una búsqueda ceñida a un proyecto, desde el @N de --desde (sin él, 200 antes\ndel último mirado). Se cuentan en segundo plano."},
	}
}
