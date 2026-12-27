package textos

import "jighub/internal/idioma"

// Los avisos de la unión automática (internal/proposals/automerge.go), en el idioma de quien los recibe. El motivo en español es
// además el que se guarda en la conversación.
var (
	UnionAutoAvisoNoSola    = idioma.Nuevo2[int, string]("#%d didn’t merge on its own: %s", "#%d no se unió sola: %s")
	UnionAutoAvisoSola      = idioma.Nuevo2[int, uint64]("#%d merged on its own as @%d", "#%d se unió sola como @%d")
	UnionAutoAvisoCancelo   = idioma.Nuevo2[string, int]("@%s canceled the auto-merge of #%d", "@%s canceló la unión automática de #%d")
	UnionAutoAvisoSeCancelo = idioma.Nuevo1[int]("The auto-merge of #%d was canceled", "Se canceló la unión automática de #%d")

	UnionAutoMotivoDependeDe       = idioma.Nuevo1[string]("it now depends on %s", "ahora depende de %s")
	UnionAutoMotivoVersionNueva    = t("there is a new version", "hay una versión nueva")
	UnionAutoMotivoVersionNuevaN   = idioma.Nuevo1[int]("there is a new version, %d", "hay una versión nueva, la %d")
	UnionAutoMotivoSeCerro         = t("it was closed", "se cerró")
	UnionAutoMotivoSinMovimiento   = t("it was closed for lack of activity", "se cerró por falta de movimiento")
	UnionAutoMotivoBorrador        = t("it became a draft", "pasó a borrador")
	UnionAutoMotivoSeRepartio      = t("it was split up", "se repartió")
	UnionAutoMotivoPideCambios     = idioma.Nuevo1[string]("@%s requested changes", "@%s pide cambios")
	UnionAutoMotivoIntentos        = t("it couldn’t be checked or merged after several attempts", "no se pudo comprobar o unir después de varios intentos")
	UnionAutoMotivoChoca           = t("it clashes with changes already on the trunk: it has to be brought up to date", "choca con cambios que ya están en el tronco: hay que ponerla al día")
	UnionAutoMotivoSinVerificacion = idioma.Nuevo1[string]("this version has no pre-merge check. %s", "esta versión no tiene verificación previa. %s")
	UnionAutoMotivoFallo           = t("the pre-merge check failed", "la verificación previa falló")
	UnionAutoMotivoYaEsperaZona    = t("it is already in jig waiting for a protected zone approval: it will land once approved", "ya está en jig esperando la aprobación de una zona protegida: entrará al aprobarse")
	UnionAutoMotivoArchivado       = t("the project is archived", "el proyecto está archivado")
	UnionAutoMotivoTitulo          = t("the title changed after it was requested", "el título cambió desde que se pidió")
	UnionAutoMotivoZonaRetuvo      = t("a protected zone held the merge: it will land once approved", "una zona protegida retuvo la unión: entrará cuando se apruebe")
	UnionAutoMotivoSinRespuesta    = t("jig didn’t answer and it is unknown whether it landed: look at the trunk before merging it", "jig no contestó y no se sabe si llegó a entrar: míralo en el tronco antes de unirla")
)

// Los avisos de una unión que retuvo una zona protegida, a quien la unió y a quien la propuso (merge.go y aprobar.go).
var (
	UnionZonaAvisoPropuesta  = idioma.Nuevo2[int32, string]("Proposal #%d %s", "La propuesta #%d %s")
	UnionZonaAvisoNoEntro    = idioma.Nuevo2[int32, string]("Proposal #%d didn’t land when approved: %s", "La propuesta #%d no entró al aprobarse: %s")
	UnionZonaRechazada       = t("was rejected in the protected zone approval", "se rechazó en la aprobación de zona")
	UnionZonaRetirada        = t("is no longer waiting for the protected zone: the version was withdrawn and another one can be uploaded", "ya no espera la zona: retiraron la versión y se puede subir otra")
	UnionZonaNoPudoEntrar    = t("was approved but couldn’t land", "estaba aprobada pero no pudo entrar")
	UnionZonaYaEstaba        = t("couldn’t land: the trunk already had this content", "no pudo entrar: el tronco ya tenía este contenido")
	UnionZonaNoEntroPorque   = idioma.Nuevo1[string]("didn’t land when approved: %s", "no entró al aprobarse: %s")
	UnionZonaSinApunte       = idioma.Nuevo1[int]("jighub has no record that proposal #%d is waiting for this change, so it can’t check again whether it can land", "jighub no tiene anotado que la propuesta #%d espere por este cambio, así que no puede volver a comprobar si puede entrar")
	UnionZonaArchivado       = t("the project is archived: it is read-only", "el proyecto está archivado: es de solo lectura")
	UnionZonaSinQuien        = t("there is no record of who pressed “Merge”", "no consta quién pulsó «Unir»")
	UnionZonaYaNoPuede       = idioma.Nuevo1[string]("whoever pressed “Merge” can no longer merge it: %s", "quien pulsó «Unir» ya no puede unirla: %s")
	UnionZonaAppSinAcceso    = t("the connected app it was requested with no longer has access", "la aplicación conectada con la que se pidió ya no tiene acceso")
	UnionZonaPoliticaCI      = t("the CI policy it was requested with is no longer active", "la política de CI con la que se pidió ya no está activa")
	UnionZonaPidenCambios    = idioma.Nuevo1[string]("%s requested changes after “Merge” was pressed", "hay cambios pedidos por %s desde que se pulsó «Unir»")
	UnionZonaPidenCambiosMas = idioma.Nuevo1[string]("%s requested changes after “Merge” was pressed: the reason given only covers the requests there were then", "hay cambios pedidos por %s después de que se pulsara «Unir»: el motivo que se dio solo cubre los que había entonces")
	UnionZonaYaNoEstaEnVerde = t("the pre-merge check is no longer green", "la verificación previa ya no está en verde")
	UnionZonaLlevarEspera    = idioma.Nuevo2[int, string]("Taking #%d to %s is waiting for a protected zone approval", "Llevar #%d a %s espera la aprobación de una zona")
	UnionZonaLlevarNo        = idioma.Nuevo2[int, string]("#%d was not taken to %s", "#%d no se llevó a %s")
	UnionZonaLlevarPendiente = idioma.Nuevo2[int, string]("#%d is waiting to be taken to %s", "#%d espera para llevarse a %s")
)

// El aviso de «espera aprobación» de una zona, a quien puede aprobar, y el de lo que se decidió (internal/live). Los de la
// decisión van por pares, de cambio y de propuesta.
var (
	ZonaAvisoEspera       = idioma.Nuevo2[string, string]("%s is waiting for approval in %s", "%s espera aprobación en %s")
	ZonaAvisoEsperaTronco = idioma.Nuevo3[string, string, string]("%s is waiting for approval in %s (trunk %s)", "%s espera aprobación en %s (tronco %s)")
	ZonaAvisoEnTronco     = idioma.Nuevo2[string, string]("%s on %s", "%s en %s")

	ZonaDecisionCambio             = t("Change", "Cambio")
	ZonaDecisionCambioTarea        = idioma.Nuevo1[string]("Change “%s”", "Cambio «%s»")
	ZonaDecisionPropuesta          = idioma.Nuevo1[string]("Proposal #%s", "Propuesta #%s")
	ZonaDecisionCambioEntroComo    = idioma.Nuevo2[string, string]("%s approved: it landed as %s", "%s aprobado: ya entró como %s")
	ZonaDecisionPropuestaEntroComo = idioma.Nuevo2[string, string]("%s approved: it landed as %s", "%s aprobada: ya entró como %s")
	ZonaDecisionCambioEntro        = idioma.Nuevo1[string]("%s approved: it landed", "%s aprobado: ya entró")
	ZonaDecisionPropuestaEntro     = idioma.Nuevo1[string]("%s approved: it landed", "%s aprobada: ya entró")
	ZonaDecisionCambioRetirado     = idioma.Nuevo1[string]("%s withdrawn without review", "%s retirado sin revisar")
	ZonaDecisionPropuestaRetirada  = idioma.Nuevo1[string]("%s withdrawn without review", "%s retirada sin revisar")
	ZonaDecisionCambioRechazado    = idioma.Nuevo1[string]("%s rejected", "%s rechazado")
	ZonaDecisionPropuestaRechazada = idioma.Nuevo1[string]("%s rejected", "%s rechazada")
	ZonaDecisionCambioNoPudo       = idioma.Nuevo1[string]("%s approved, but it couldn’t land", "%s aprobado, pero no pudo entrar")
	ZonaDecisionPropuestaNoPudo    = idioma.Nuevo1[string]("%s approved, but it couldn’t land", "%s aprobada, pero no pudo entrar")
	ZonaDecisionCambioDecidido     = idioma.Nuevo1[string]("%s decided", "%s decidido")
	ZonaDecisionPropuestaDecidida  = idioma.Nuevo1[string]("%s decided", "%s decidida")
)
