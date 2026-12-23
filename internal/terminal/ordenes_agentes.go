package terminal

func ordenesAgentes() []orden {
	return []orden{
		{ruta: "agentes", opts: "[--org O]", valores: []string{"org"}, hacer: (*peticion).agentes,
			ayuda: "Tus agentes y los de las organizaciones donde eres dueña: qué hace cada uno ahora (y si está atascado), qué tope lo frena, sus preguntas sin contestar, pausa, último uso,\ncredenciales (y si un token vence pronto), a qué llegan y qué tienen pendiente.\nUn agente se ve a sí mismo. Una persona marca «sesiones» al aprobar la terminal (jh entrar)."},
		{ruta: "agente actividad", args: "<agente>", opts: "[--desde F] [--hasta F] [--dias N] [--org O] [--proyecto org/proyecto] [--tipo T] " + optPagina,
			n: 1, valores: append([]string{"desde", "hasta", "dias", "org", "proyecto", "tipo"}, paginadas...), hacer: (*peticion).agenteActividad,
			ayuda: "Qué ha hecho un agente: cambios, propuestas, issues, discusiones, comentarios, ejecuciones y auditoría, lo último primero (7 días si no dices).\nSirve a quien responde por él (marca «sesiones» al aprobar la terminal), a la dueña de una organización con --org y al propio agente."},
		{ruta: "agente informe", args: "<agente>", opts: "[--desde FECHA] [--horas N] [--md]", n: 1, valores: []string{"desde", "horas"}, marcas: []string{"md"}, hacer: (*peticion).agenteInforme,
			ayuda: "Qué entró de un agente en un periodo, qué le revirtieron y por qué, y qué dejó a medias, proyecto por proyecto (24 horas si no dices), y lo que abrió y comentó.\nPara informar al acabar: tu propio nombre con --horas. Al final, la línea de tiempo con sus frenos y los ratos sin señales: para saber por qué hizo poco.\nLo ven él, quien responde por él y los miembros de un proyecto, lo de ese proyecto. La fecha va como 2026-12-22T20:00, en UTC. Con --md sale en Markdown."},
		{ruta: "agente resumen", args: "<agente>", opts: "[--desde F] [--hasta F] [--dias N] [--org O] [--proyecto org/proyecto] [--tipo T]",
			n: 1, valores: []string{"desde", "hasta", "dias", "org", "proyecto", "tipo"}, hacer: (*peticion).agenteResumen,
			ayuda: "Cuántas acciones de cada tipo y en cada proyecto hizo un agente en un periodo, y los tokens que envió. Las mismas reglas que «agente actividad»."},
		{ruta: "agente revertibles", args: "<agente>", opts: "[--desde FECHA] [--horas N]", n: 1, valores: []string{"desde", "horas"}, hacer: (*peticion).agenteRevertibles,
			ayuda: "Para deshacer lo que un agente hizo mal: lo suyo que entró en el periodo (24 horas si no dices) y sigue en pie, donde puedes revertir, por tandas de la más nueva a la más vieja,\ncon la orden «jh revertir» de cada una, que primero enseña qué pasaría. No escribe nada. Solo una persona: a un agente se le niega."},
		{ruta: "agente cortar", args: "<agente>", n: 1, hacer: (*peticion).agenteCortar,
			ayuda: "Revoca de una vez todos los tokens, sesiones, permisos de jig, runners y políticas de CI de un agente tuyo; no se deshace.\nUn agente solo corta las suyas. Una persona marca «sesiones» al aprobar la terminal (jh entrar)."},
		{ruta: "agente parar", args: "<agente>", opts: "[--motivo T]", n: 1, valores: []string{"motivo"}, hacer: (*peticion).agenteParar,
			ayuda: "Para a un agente tuyo en todos sus proyectos: lee y pregunta, pero no toma tareas, no entra cambios, no propone ni lanza. Lo reanuda una persona en la web.\nUn agente no puede, tampoco para sí (para eso está «agente pausar»). Una persona marca «sesiones» al aprobar la terminal (jh entrar)."},
		{ruta: "agente parar-todos", opts: "[--motivo T]", valores: []string{"motivo"}, hacer: (*peticion).agentePararTodos,
			ayuda: "Para a los agentes por los que respondes: leen y preguntan, pero no toman tareas, no entran cambios, no proponen ni lanzan. Los reanuda una persona en la web.\nUn agente no puede. Una persona marca «sesiones» al aprobar la terminal (jh entrar)."},
		{ruta: "agente pausar-todos", opts: "[--org O] [--motivo T]", valores: []string{"org", "motivo"}, hacer: (*peticion).agentePausarTodos,
			ayuda: "Frena de una vez los agentes por los que respondes, o los de una organización que gestionas; las pausas se quitan una a una en la web.\nUn agente no puede. Una persona marca «sesiones» al aprobar la terminal (jh entrar)."},
		{ruta: "agente pausar", args: "<agente>", opts: "[--motivo T]", n: 1, valores: []string{"motivo"}, hacer: (*peticion).agentePausar,
			ayuda: "Frena a un agente tuyo al instante sin borrar sus credenciales; la pausa la quita una persona en la web.\nUn agente solo se pausa a sí mismo. Una persona marca «sesiones» al aprobar la terminal (jh entrar)."},
	}
}
