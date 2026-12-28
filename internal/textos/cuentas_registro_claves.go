package textos

import "jighub/internal/idioma"

// Los nombres de los datos que acompañan a cada hecho del registro de seguridad y de la auditoría, por la clave con que se
// guardan. Una que no está se escribe como se guarda.
var CuentasRegistroClaves = map[string]idioma.Texto{
	"a":                                  t("to", "a"),                                                            // idioma: no, clave guardada
	"a_cuantas":                          t("to how many", "a cuantas"),                                           // idioma: no, clave guardada
	"abierto":                            t("open", "abierto"),                                                    // idioma: no, clave guardada
	"acceso_id":                          t("access ID", "acceso id"),                                             // idioma: no, clave guardada
	"accion":                             t("action", "accion"),                                                   // idioma: no, clave guardada
	"aceptado":                           t("accepted", "aceptado"),                                               // idioma: no, clave guardada
	"activa":                             t("active", "activa"),                                                   // idioma: no, clave guardada
	"activo":                             t("active", "activo"),                                                   // idioma: no, clave guardada
	"actualizados":                       t("updated", "actualizados"),                                            // idioma: no, clave guardada
	"agente":                             t("agent", "agente"),                                                    // idioma: no, clave guardada
	"agentes":                            t("agents", "agentes"),                                                  // idioma: no, clave guardada
	"ahora":                              t("now", "ahora"),                                                       // idioma: no, clave guardada
	"ahora_mb":                           t("now (MB)", "ahora mb"),                                               // idioma: no, clave guardada
	"alta_automatica":                    t("automatic sign-up", "alta automatica"),                               // idioma: no, clave guardada
	"ambito":                             t("scope", "ambito"),                                                    // idioma: no, clave guardada
	"antes_mb":                           t("before (MB)", "antes mb"),                                            // idioma: no, clave guardada
	"anuncio":                            t("announcement", "anuncio"),                                            // idioma: no, clave guardada
	"apelacion":                          t("appeal", "apelacion"),                                                // idioma: no, clave guardada
	"aplicaciones":                       t("applications", "aplicaciones"),                                       // idioma: no, clave guardada
	"aplicación":                         t("application", "aplicación"),                                          // idioma: no, clave guardada
	"aprobacion":                         t("approval", "aprobacion"),                                             // idioma: no, clave guardada
	"archivo":                            t("file", "archivo"),                                                    // idioma: no, clave guardada
	"archivos":                           t("files", "archivos"),                                                  // idioma: no, clave guardada
	"archivos_por_cambio":                t("files per change", "archivos por cambio"),                            // idioma: no, clave guardada
	"autorizaciones_de_sus_aplicaciones": t("grants of their applications", "autorizaciones de sus aplicaciones"), // idioma: no, clave guardada
	"autorizaciones_recortadas":          t("grants narrowed", "autorizaciones recortadas"),                       // idioma: no, clave guardada
	"autorizaciones_revocadas":           t("grants revoked", "autorizaciones revocadas"),                         // idioma: no, clave guardada
	"aviso":                              t("notice", "aviso"),                                                    // idioma: no, clave guardada
	"base":                               t("base", "base"),                                                       // idioma: no, clave guardada
	"bloqueados":                         t("blocked", "bloqueados"),                                              // idioma: no, clave guardada
	"buscar":                             t("search for", "buscar"),                                               // idioma: no, clave guardada
	"caducar":                            t("expire", "caducar"),                                                  // idioma: no, clave guardada
	"cambio":                             t("change", "cambio"),                                                   // idioma: no, clave guardada
	"cambios":                            t("changes", "cambios"),                                                 // idioma: no, clave guardada
	"cambios_por_hora":                   t("changes per hour", "cambios por hora"),                               // idioma: no, clave guardada
	"campos":                             t("fields", "campos"),                                                   // idioma: no, clave guardada
	"cargo":                              t("role", "cargo"),                                                      // idioma: no, clave guardada
	"carpeta":                            t("folder", "carpeta"),                                                  // idioma: no, clave guardada
	"carpetas":                           t("folders", "carpetas"),                                                // idioma: no, clave guardada
	"casan":                              t("matching", "casan"),                                                  // idioma: no, clave guardada
	"categoria":                          t("category", "categoria"),                                              // idioma: no, clave guardada
	"cierre":                             t("closing", "cierre"),                                                  // idioma: no, clave guardada
	"clase":                              t("class", "clase"),                                                     // idioma: no, clave guardada
	"clave":                              t("key", "clave"),                                                       // idioma: no, clave guardada
	"cliente":                            t("client", "cliente"),                                                  // idioma: no, clave guardada
	"cliente_cambiado":                   t("client changed", "cliente cambiado"),                                 // idioma: no, clave guardada
	"cobertura":                          t("coverage", "cobertura"),                                              // idioma: no, clave guardada
	"comentarios":                        t("comments", "comentarios"),                                            // idioma: no, clave guardada
	"comentarios_de_fuera":               t("outside comments", "comentarios de fuera"),                           // idioma: no, clave guardada
	"como":                               t("as", "como"),                                                         // idioma: no, clave guardada
	"con":                                t("with", "con"),                                                        // idioma: no, clave guardada
	"con_dos_del_grupo":                  t("with two from the group", "con dos del grupo"),                       // idioma: no, clave guardada
	"con_jig":                            t("with jig", "con jig"),                                                // idioma: no, clave guardada
	"con_llave":                          t("with a key", "con llave"),                                            // idioma: no, clave guardada
	"con_token":                          t("with token", "con token"),                                            // idioma: no, clave guardada
	"con_token_nuevo":                    t("with a new token", "con token nuevo"),                                // idioma: no, clave guardada
	"conexión":                           t("connection", "conexión"),                                             // idioma: no, clave guardada
	"confidencial":                       t("confidential", "confidencial"),                                       // idioma: no, clave guardada
	"configuracion_cambiada":             t("settings changed", "configuracion cambiada"),                         // idioma: no, clave guardada
	"copia_en_discusion":                 t("copy in discussion", "copia en discusion"),                           // idioma: no, clave guardada
	"copia_en_issue":                     t("copy in issue", "copia en issue"),                                    // idioma: no, clave guardada
	"correo":                             t("email", "correo"),                                                    // idioma: no, clave guardada
	"creado_en_jig_ms":                   t("created in jig (ms)", "creado en jig ms"),                            // idioma: no, clave guardada
	"cuenta":                             t("account", "cuenta"),                                                  // idioma: no, clave guardada
	"cuenta_nueva":                       t("new account", "cuenta nueva"),                                        // idioma: no, clave guardada
	"código":                             t("code", "código"),                                                     // idioma: no, clave guardada
	"de":                                 t("from", "de"),                                                         // idioma: no, clave guardada
	"desactivado":                        t("turned off", "desactivado"),                                          // idioma: no, clave guardada
	"desaparecen":                        t("disappear", "desaparecen"),                                           // idioma: no, clave guardada
	"desde":                              t("since", "desde"),                                                     // idioma: no, clave guardada
	"destinatarios":                      t("recipients", "destinatarios"),                                        // idioma: no, clave guardada
	"destino":                            t("destination", "destino"),                                             // idioma: no, clave guardada
	"dias":                               t("days", "dias"),                                                       // idioma: no, clave guardada
	"dias_cuenta_nueva":                  t("days as a new account", "dias cuenta nueva"),                         // idioma: no, clave guardada
	"dirección":                          t("address", "dirección"),                                               // idioma: no, clave guardada
	"discusion":                          t("discussion", "discusion"),                                            // idioma: no, clave guardada
	"discusiones":                        t("discussions", "discusiones"),                                         // idioma: no, clave guardada
	"discusiones_de_fuera":               t("outside discussions", "discusiones de fuera"),                        // idioma: no, clave guardada
	"discusiones_solo_lectura":           t("read-only discussions", "discusiones solo lectura"),                  // idioma: no, clave guardada
	"diseño":                             t("design", "diseño"),                                                   // idioma: no, clave guardada
	"dispositivo":                        t("device", "dispositivo"),                                              // idioma: no, clave guardada
	"dominio":                            t("domain", "dominio"),                                                  // idioma: no, clave guardada
	"dominios":                           t("domains", "dominios"),                                                // idioma: no, clave guardada
	"donde":                              t("where", "donde"),                                                     // idioma: no, clave guardada
	"días":                               t("days", "días"),                                                       // idioma: no, clave guardada
	"días_de_token":                      t("token days", "días de token"),                                        // idioma: no, clave guardada
	"ejecutores":                         t("runners", "ejecutores"),                                              // idioma: no, clave guardada
	"emisor":                             t("issuer", "emisor"),                                                   // idioma: no, clave guardada
	"en":                                 t("in", "en"),                                                           // idioma: no, clave guardada
	"en_cola":                            t("queued", "en cola"),                                                  // idioma: no, clave guardada
	"en_proyecto":                        t("in project", "en proyecto"),                                          // idioma: no, clave guardada
	"encendido":                          t("on", "encendido"),                                                    // idioma: no, clave guardada
	"enlace":                             t("link", "enlace"),                                                     // idioma: no, clave guardada
	"entornos":                           t("environments", "entornos"),                                           // idioma: no, clave guardada
	"envío_externo_prohibido":            t("external delivery forbidden", "envío externo prohibido"),             // idioma: no, clave guardada
	"errores":                            t("errors", "errores"),                                                  // idioma: no, clave guardada
	"esperar_por_choque":                 t("wait on conflict", "esperar por choque"),                             // idioma: no, clave guardada
	"estaba_verificado":                  t("was verified", "estaba verificado"),                                  // idioma: no, clave guardada
	"estado":                             t("state", "estado"),                                                    // idioma: no, clave guardada
	"estimaciones":                       t("estimates", "estimaciones"),                                          // idioma: no, clave guardada
	"etapa":                              t("stage", "etapa"),                                                     // idioma: no, clave guardada
	"etiquetas":                          t("labels", "etiquetas"),                                                // idioma: no, clave guardada
	"etiquetas_por_ruta":                 t("labels by path", "etiquetas por ruta"),                               // idioma: no, clave guardada
	"excepciones":                        t("exceptions", "excepciones"),                                          // idioma: no, clave guardada
	"excluidos":                          t("excluded", "excluidos"),                                              // idioma: no, clave guardada
	"exige_issue_aceptada":               t("requires an accepted issue", "exige issue aceptada"),                 // idioma: no, clave guardada
	"exigida":                            t("required", "exigida"),                                                // idioma: no, clave guardada
	"exigir":                             t("require", "exigir"),                                                  // idioma: no, clave guardada
	"exigir_aprobación":                  t("require approval", "exigir aprobación"),                              // idioma: no, clave guardada
	"externo":                            t("external", "externo"),                                                // idioma: no, clave guardada
	"factura":                            t("invoice", "factura"),                                                 // idioma: no, clave guardada
	"fallidos":                           t("failed", "fallidos"),                                                 // idioma: no, clave guardada
	"fallo":                              t("failure", "fallo"),                                                   // idioma: no, clave guardada
	"familia":                            t("family", "familia"),                                                  // idioma: no, clave guardada
	"fase":                               t("phase", "fase"),                                                      // idioma: no, clave guardada
	"filas":                              t("rows", "filas"),                                                      // idioma: no, clave guardada
	"filtros":                            t("filters", "filtros"),                                                 // idioma: no, clave guardada
	"firma":                              t("signature", "firma"),                                                 // idioma: no, clave guardada
	"firma_peticiones":                   t("request signing", "firma peticiones"),                                // idioma: no, clave guardada
	"formato":                            t("format", "formato"),                                                  // idioma: no, clave guardada
	"from_tx":                            t("from change", "from tx"),                                             // idioma: no, clave guardada
	"fuera":                              t("outside", "fuera"),                                                   // idioma: no, clave guardada
	"gravedad":                           t("severity", "gravedad"),                                               // idioma: no, clave guardada
	"grupo":                              t("group", "grupo"),                                                     // idioma: no, clave guardada
	"hasta":                              t("until", "hasta"),                                                     // idioma: no, clave guardada
	"hechas":                             t("done", "hechas"),                                                     // idioma: no, clave guardada
	"hecho":                              t("done", "hecho"),                                                      // idioma: no, clave guardada
	"herramienta":                        t("tool", "herramienta"),                                                // idioma: no, clave guardada
	"hito_cerrado":                       t("milestone closed", "hito cerrado"),                                   // idioma: no, clave guardada
	"horario":                            t("schedule", "horario"),                                                // idioma: no, clave guardada
	"horas":                              t("hours", "horas"),                                                     // idioma: no, clave guardada
	"host_destino":                       t("destination host", "host destino"),                                   // idioma: no, clave guardada
	"huella":                             t("fingerprint", "huella"),                                              // idioma: no, clave guardada
	"huella_anterior":                    t("previous fingerprint", "huella anterior"),                            // idioma: no, clave guardada
	"huella_nueva":                       t("new fingerprint", "huella nueva"),                                    // idioma: no, clave guardada
	"huellas":                            t("fingerprints", "huellas"),                                            // idioma: no, clave guardada
	"identidades_borradas":               t("identities deleted", "identidades borradas"),                         // idioma: no, clave guardada
	"imagen":                             t("image", "imagen"),                                                    // idioma: no, clave guardada
	"imagenes":                           t("images", "imagenes"),                                                 // idioma: no, clave guardada
	"importados":                         t("imported", "importados"),                                             // idioma: no, clave guardada
	"importe_centavos":                   t("amount (cents)", "importe centavos"),                                 // idioma: no, clave guardada
	"incidente":                          t("incident", "incidente"),                                              // idioma: no, clave guardada
	"incluye_cerrados":                   t("includes closed", "incluye cerrados"),                                // idioma: no, clave guardada
	"iniciada_por_el_proveedor":          t("started by the provider", "iniciada por el proveedor"),               // idioma: no, clave guardada
	"instalacion":                        t("installation", "instalacion"),                                        // idioma: no, clave guardada
	"instalacion_mb":                     t("installation (MB)", "instalacion mb"),                                // idioma: no, clave guardada
	"intento":                            t("attempt", "intento"),                                                 // idioma: no, clave guardada
	"intentos":                           t("attempts", "intentos"),                                               // idioma: no, clave guardada
	"invitada":                           t("invited", "invitada"),                                                // idioma: no, clave guardada
	"ip_máquina":                         t("machine IP", "ip máquina"),                                           // idioma: no, clave guardada
	"ip_sesion":                          t("session IP", "ip sesion"),                                            // idioma: no, clave guardada
	"jig_público_ahora":                  t("public in jig now", "jig público ahora"),                             // idioma: no, clave guardada
	"jig_público_antes":                  t("public in jig before", "jig público antes"),                          // idioma: no, clave guardada
	"jigd_ya_no_lo_tenia":                t("jigd no longer had it", "jigd ya no lo tenia"),                       // idioma: no, clave guardada
	"limitado":                           t("limited", "limitado"),                                                // idioma: no, clave guardada
	"limite":                             t("limit", "limite"),                                                    // idioma: no, clave guardada
	"lista":                              t("list", "lista"),                                                      // idioma: no, clave guardada
	"lote":                               t("batch", "lote"),                                                      // idioma: no, clave guardada
	"líneas":                             t("lines", "líneas"),                                                    // idioma: no, clave guardada
	"maquina":                            t("machine", "maquina"),                                                 // idioma: no, clave guardada
	"marcada":                            t("marked", "marcada"),                                                  // idioma: no, clave guardada
	"marcador":                           t("badge", "marcador"),                                                  // idioma: no, clave guardada
	"mes":                                t("month", "mes"),                                                       // idioma: no, clave guardada
	"motivo_pase":                        t("pass reason", "motivo pase"),                                         // idioma: no, clave guardada
	"motivo_ventana":                     t("window reason", "motivo ventana"),                                    // idioma: no, clave guardada
	"máquina":                            t("machine", "máquina"),                                                 // idioma: no, clave guardada
	"máquinas":                           t("machines", "máquinas"),                                               // idioma: no, clave guardada
	"nivel":                              t("level", "nivel"),                                                     // idioma: no, clave guardada
	"nombre":                             t("name", "nombre"),                                                     // idioma: no, clave guardada
	"nombre_antes":                       t("previous name", "nombre antes"),                                      // idioma: no, clave guardada
	"nota":                               t("note", "nota"),                                                       // idioma: no, clave guardada
	"nueva":                              t("new", "nueva"),                                                       // idioma: no, clave guardada
	"obligatorio":                        t("required", "obligatorio"),                                            // idioma: no, clave guardada
	"operacion":                          t("operation", "operacion"),                                             // idioma: no, clave guardada
	"organizaciones_vaciadas":            t("organizations emptied", "organizaciones vaciadas"),                   // idioma: no, clave guardada
	"organización":                       t("organization", "organización"),                                       // idioma: no, clave guardada
	"padre":                              t("parent", "padre"),                                                    // idioma: no, clave guardada
	"padre_antes":                        t("previous parent", "padre antes"),                                     // idioma: no, clave guardada
	"pases":                              t("passes", "pases"),                                                    // idioma: no, clave guardada
	"pasos":                              t("steps", "pasos"),                                                     // idioma: no, clave guardada
	"patron":                             t("pattern", "patron"),                                                  // idioma: no, clave guardada
	"pedido":                             t("request", "pedido"),                                                  // idioma: no, clave guardada
	"pedido_por":                         t("requested by", "pedido por"),                                         // idioma: no, clave guardada
	"periodicidad":                       t("frequency", "periodicidad"),                                          // idioma: no, clave guardada
	"permiso":                            t("permission", "permiso"),                                              // idioma: no, clave guardada
	"permisos":                           t("permissions", "permisos"),                                            // idioma: no, clave guardada
	"permisos_revocados":                 t("permissions revoked", "permisos revocados"),                          // idioma: no, clave guardada
	"personas":                           t("people", "personas"),                                                 // idioma: no, clave guardada
	"peticion":                           t("request", "peticion"),                                                // idioma: no, clave guardada
	"piezas":                             t("pieces", "piezas"),                                                   // idioma: no, clave guardada
	"politica":                           t("policy", "politica"),                                                 // idioma: no, clave guardada
	"politicas":                          t("policies", "politicas"),                                              // idioma: no, clave guardada
	"por":                                t("by", "por"),                                                          // idioma: no, clave guardada
	"por_agente":                         t("per agent", "por agente"),                                            // idioma: no, clave guardada
	"por_dia":                            t("per day", "por dia"),                                                 // idioma: no, clave guardada
	"por_minuto":                         t("per minute", "por minuto"),                                           // idioma: no, clave guardada
	"por_responsable":                    t("per responsible person", "por responsable"),                          // idioma: no, clave guardada
	"porque":                             t("because", "porque"),                                                  // idioma: no, clave guardada
	"prefijo":                            t("prefix", "prefijo"),                                                  // idioma: no, clave guardada
	"pregunta":                           t("question", "pregunta"),                                               // idioma: no, clave guardada
	"primer_acceso":                      t("first access", "primer acceso"),                                      // idioma: no, clave guardada
	"privacidad":                         t("privacy", "privacidad"),                                              // idioma: no, clave guardada
	"programada":                         t("scheduled", "programada"),                                            // idioma: no, clave guardada
	"propia":                             t("own", "propia"),                                                      // idioma: no, clave guardada
	"propiedades":                        t("properties", "propiedades"),                                          // idioma: no, clave guardada
	"propuesta":                          t("proposal", "propuesta"),                                              // idioma: no, clave guardada
	"propuesta_rechazada":                t("proposal rejected", "propuesta rechazada"),                           // idioma: no, clave guardada
	"propuestas":                         t("proposals", "propuestas"),                                            // idioma: no, clave guardada
	"protocolo":                          t("protocol", "protocolo"),                                              // idioma: no, clave guardada
	"proyecto_en_jig":                    t("project in jig", "proyecto en jig"),                                  // idioma: no, clave guardada
	"proyecto_jig":                       t("jig project", "proyecto jig"),                                        // idioma: no, clave guardada
	"proyectos":                          t("projects", "proyectos"),                                              // idioma: no, clave guardada
	"proyectos_borrados":                 t("projects deleted", "proyectos borrados"),                             // idioma: no, clave guardada
	"proyectos_fuera":                    t("projects left out", "proyectos fuera"),                               // idioma: no, clave guardada
	"prueba":                             t("test", "prueba"),                                                     // idioma: no, clave guardada
	"publicada":                          t("published", "publicada"),                                             // idioma: no, clave guardada
	"publicar":                           t("publish", "publicar"),                                                // idioma: no, clave guardada
	"puesto":                             t("slot", "puesto"),                                                     // idioma: no, clave guardada
	"punta":                              t("tip", "punta"),                                                       // idioma: no, clave guardada
	"quedan":                             t("remaining", "quedan"),                                                // idioma: no, clave guardada
	"quitado":                            t("removed", "quitado"),                                                 // idioma: no, clave guardada
	"rama":                               t("branch", "rama"),                                                     // idioma: no, clave guardada
	"recordar_revision_dias":             t("review reminder (days)", "recordar revision dias"),                   // idioma: no, clave guardada
	"red":                                t("network", "red"),                                                     // idioma: no, clave guardada
	"registro":                           t("log", "registro"),                                                    // idioma: no, clave guardada
	"registros_scim_sin_efecto":          t("SCIM records without effect", "registros scim sin efecto"),           // idioma: no, clave guardada
	"regla_de_grupo":                     t("group rule", "regla de grupo"),                                       // idioma: no, clave guardada
	"reglas":                             t("rules", "reglas"),                                                    // idioma: no, clave guardada
	"reintentados":                       t("retried", "reintentados"),                                            // idioma: no, clave guardada
	"relaciones":                         t("relations", "relaciones"),                                            // idioma: no, clave guardada
	"relevo_de":                          t("takes over from", "relevo de"),                                       // idioma: no, clave guardada
	"reparto_de_revisiones":              t("review assignment", "reparto de revisiones"),                         // idioma: no, clave guardada
	"repetido":                           t("repeated", "repetido"),                                               // idioma: no, clave guardada
	"respaldo":                           t("backup", "respaldo"),                                                 // idioma: no, clave guardada
	"responsable":                        t("responsible", "responsable"),                                         // idioma: no, clave guardada
	"responsables":                       t("responsible people", "responsables"),                                 // idioma: no, clave guardada
	"restituido":                         t("restored", "restituido"),                                             // idioma: no, clave guardada
	"restituir":                          t("restore", "restituir"),                                               // idioma: no, clave guardada
	"restos_en_jig":                      t("leftovers in jig", "restos en jig"),                                  // idioma: no, clave guardada
	"resultados":                         t("results", "resultados"),                                              // idioma: no, clave guardada
	"retener":                            t("hold", "retener"),                                                    // idioma: no, clave guardada
	"retirados":                          t("withdrawn", "retirados"),                                             // idioma: no, clave guardada
	"retornos":                           t("redirect addresses", "retornos"),                                     // idioma: no, clave guardada
	"revertidos":                         t("reverted", "revertidos"),                                             // idioma: no, clave guardada
	"rojo":                               t("failing", "rojo"),                                                    // idioma: no, clave guardada
	"rol_por_defecto":                    t("default role", "rol por defecto"),                                    // idioma: no, clave guardada
	"runners_revocados":                  t("runners revoked", "runners revocados"),                               // idioma: no, clave guardada
	"ruta":                               t("path", "ruta"),                                                       // idioma: no, clave guardada
	"sale":                               t("leaves", "sale"),                                                     // idioma: no, clave guardada
	"salvado_por":                        t("saved by", "salvado por"),                                            // idioma: no, clave guardada
	"sancion":                            t("sanction", "sancion"),                                                // idioma: no, clave guardada
	"scim_revocados":                     t("SCIM tokens revoked", "scim revocados"),                              // idioma: no, clave guardada
	"se_borra":                           t("is deleted", "se borra"),                                             // idioma: no, clave guardada
	"secciones":                          t("sections", "secciones"),                                              // idioma: no, clave guardada
	"secciones_apagadas":                 t("sections turned off", "secciones apagadas"),                          // idioma: no, clave guardada
	"secreto_cambiado":                   t("secret changed", "secreto cambiado"),                                 // idioma: no, clave guardada
	"seguidas":                           t("in a row", "seguidas"),                                               // idioma: no, clave guardada
	"semanal":                            t("weekly", "semanal"),                                                  // idioma: no, clave guardada
	"servidor":                           t("server", "servidor"),                                                 // idioma: no, clave guardada
	"sesiones":                           t("sessions", "sesiones"),                                               // idioma: no, clave guardada
	"silencio_horas":                     t("quiet hours", "silencio horas"),                                      // idioma: no, clave guardada
	"simulado":                           t("simulated", "simulado"),                                              // idioma: no, clave guardada
	"sin_cambios":                        t("unchanged", "sin cambios"),                                           // idioma: no, clave guardada
	"sin_entrar":                         t("not landed", "sin entrar"),                                           // idioma: no, clave guardada
	"sin_hacer":                          t("not done", "sin hacer"),                                              // idioma: no, clave guardada
	"sin_respaldo":                       t("without backup", "sin respaldo"),                                     // idioma: no, clave guardada
	"sin_salir":                          t("without leaving", "sin salir"),                                       // idioma: no, clave guardada
	"solo":                               t("only", "solo"),                                                       // idioma: no, clave guardada
	"sujeto":                             t("subject", "sujeto"),                                                  // idioma: no, clave guardada
	"suspension":                         t("suspension", "suspension"),                                           // idioma: no, clave guardada
	"tipo":                               t("type", "tipo"),                                                       // idioma: no, clave guardada
	"tareas_paradas":                     t("tasks stopped", "tareas paradas"),                                    // idioma: no, clave guardada
	"titular":                            t("owner", "titular"),                                                   // idioma: no, clave guardada
	"titulo":                             t("title", "titulo"),                                                    // idioma: no, clave guardada
	"todo_lo_abierto":                    t("everything open", "todo lo abierto"),                                 // idioma: no, clave guardada
	"todos":                              t("all", "todos"),                                                       // idioma: no, clave guardada
	"token_nuevo":                        t("new token", "token nuevo"),                                           // idioma: no, clave guardada
	"tokens_recortados":                  t("tokens narrowed", "tokens recortados"),                               // idioma: no, clave guardada
	"tokens_revocados":                   t("tokens revoked", "tokens revocados"),                                 // idioma: no, clave guardada
	"tope":                               t("limit", "tope"),                                                      // idioma: no, clave guardada
	"trae":                               t("brings", "trae"),                                                     // idioma: no, clave guardada
	"tronco":                             t("trunk", "tronco"),                                                    // idioma: no, clave guardada
	"troncos":                            t("trunks", "troncos"),                                                  // idioma: no, clave guardada
	"truncado":                           t("truncated", "truncado"),                                              // idioma: no, clave guardada
	"umbral":                             t("threshold", "umbral"),                                                // idioma: no, clave guardada
	"usos":                               t("uses", "usos"),                                                       // idioma: no, clave guardada
	"usuario_id":                         t("user ID", "usuario id"),                                              // idioma: no, clave guardada
	"valores_borrados":                   t("values deleted", "valores borrados"),                                 // idioma: no, clave guardada
	"vence":                              t("expires", "vence"),                                                   // idioma: no, clave guardada
	"ventana":                            t("window", "ventana"),                                                  // idioma: no, clave guardada
	"veredicto":                          t("verdict", "veredicto"),                                               // idioma: no, clave guardada
	"vinculada":                          t("linked", "vinculada"),                                                // idioma: no, clave guardada
	"vistos":                             t("seen", "vistos"),                                                     // idioma: no, clave guardada
	"vistos_buenos":                      t("approvals", "vistos buenos"),                                         // idioma: no, clave guardada
	"vuelve_a":                           t("returns to", "vuelve a"),                                             // idioma: no, clave guardada
	"wiki_solo_lectura":                  t("read-only wiki", "wiki solo lectura"),                                // idioma: no, clave guardada
	"troncos_por_responsable":            t("trunks per responsible person", "troncos por responsable"),           // idioma: no, clave guardada
	"subequipos_sin_padre":               t("subteams without a parent", "subequipos sin padre"),                  // idioma: no, clave guardada
	"claves_hallazgos":                   t("finding keys", "claves hallazgos"),                                   // idioma: no, clave guardada
}
