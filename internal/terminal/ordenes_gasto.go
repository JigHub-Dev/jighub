package terminal

func ordenesGasto() []orden {
	return append([]orden{
		{ruta: "gasto ver", args: "<org/proyecto>", opts: "[--dias N] [--cambio @N]", n: 1, valores: []string{"dias", "cambio"}, hacer: (*peticion).gastoVer,
			ayuda: "El gasto de tokens anotado en un proyecto, por quien lo envió y modelo. Sin --dias, los últimos 30.\nEl reparto y --cambio son de los miembros: quien no lo es ve solo el total del periodo. A los miembros les dice además cuánto\nrindió: tokens por cambio entrado, revertidos y cuánto no tiene @N."},
		{ruta: "gasto csv", args: "<org/proyecto>", opts: "[--dias N]", n: 1, valores: []string{"dias"}, sinJSON: true, hacer: (*peticion).gastoCSV,
			ayuda: "Cuánto rindió el gasto declarado, en CSV: total, por modelo y por quien lo envió (cambios entrados, mediana y total de tokens,\nrevertidos y lo que no tiene @N). Solo miembros. Sin --dias, los últimos 30. Se guarda redirigiendo: jh gasto csv org/proyecto > rinde.csv"},
		{ruta: "gasto importar", args: "<org/proyecto>", opts: "[--carpeta A,B] [--enviar]", n: 1, valores: []string{"carpeta"}, marcas: []string{"enviar"}, hacer: (*peticion).gastoImportar,
			ayuda: "Suma por día y modelo lo que dicen los registros de Claude Code de las sesiones hechas en esta carpeta (o en las de --carpeta)\ny lo enseña. No manda nada sin --enviar. Las rutas no salen de esta máquina; repetir con las mismas carpetas reemplaza, no suma.\nPone el @N solo cuando se sabe: lo gastado entre «jig start» (o el land anterior) y el «jig land» que entró en ese proyecto."},
		{ruta: "gasto anotar", args: "<org/proyecto>", opts: "--clave K --modelo M [--dia AAAA-MM-DD] [--entrada N] [--salida N] [--cache-leida N] [--cache-escrita N] [--cambio @N] [--propuesta N] [--tarea T]",
			n: 1, valores: []string{"clave", "modelo", "dia", "entrada", "salida", "cache-leida", "cache-escrita", "cambio", "propuesta", "tarea"}, hacer: (*peticion).gastoAnotar,
			ayuda: "Anota en un proyecto cuántos tokens se gastaron (solo cifras). Es voluntario y se borra con «gasto borrar». Repetir --clave\nreemplaza sus cifras, no las suma. Sin --dia, hoy. Tras «jig land», --cambio @N dice en qué se gastaron."},
		{ruta: "gasto borrar", args: "<org/proyecto>", opts: "[--clave K]", n: 1, valores: []string{"clave"}, hacer: (*peticion).gastoBorrar,
			ayuda: "Borra el gasto que enviaste tú o tus agentes a un proyecto: una clave, o todo sin --clave."},
	}, ordenesPresupuesto()...) // ordenes_presupuesto.go
}
