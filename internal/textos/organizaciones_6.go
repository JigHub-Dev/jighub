package textos

import "jighub/internal/idioma"

// Organizaciones, sexta tanda: cuentas de organización, permisos, papelera, salud, uso de la API y moderación de la instalación.

// ---------- páginas retiradas por moderación y referencias automáticas ----------

var (
	OrgFNoOrgNamed      = idioma.Nuevo1[string]("There’s no organization named “%s”.", "No hay ninguna organización con el nombre «%s».")
	OrgFOrgPageGone     = t("That organization’s page has already been removed.", "La página de esa organización ya está retirada.")
	OrgFProjectTextGone = t("That project’s description and topics have already been removed.", "La descripción y los temas de ese proyecto ya están retirados.")
	OrgFAutolinkMissing = t("That reference is no longer in the organization. Reload the page.", "Esa referencia ya no está en la organización. Vuelve a cargar la página.")
	OrgFAutolinkTaken   = idioma.Nuevo1[string]("The organization already has a reference with the prefix %s. Edit it to change its address.", "La organización ya tiene una referencia con el prefijo %s. Edítala para cambiar su dirección.")
	OrgFAutolinkFull    = idioma.Nuevo1[int]("The organization already has %d autolink references, which is the maximum. Remove one to add another.", "La organización ya tiene %d referencias automáticas, que son el máximo. Quita alguna para añadir otra.")
	OrgFAutolinkOther   = idioma.Nuevo1[string]("The organization already has another reference with the prefix %s.", "La organización ya tiene otra referencia con el prefijo %s.")
)

// ---------- nombres visibles ----------

var (
	OrgFNameRejected  = idioma.Nuevo2[string, string]("The name “%s” %s. Choose another one.", "El nombre «%s» %s. Elige otro.")
	OrgFNameLookalike = idioma.Nuevo1[string]("The name “%s” reads like the name of an account or organization that already exists. Choose another one.", "El nombre «%s» se lee como el de una cuenta u organización que ya existe. Elige otro.")
)

// ---------- registro de seguridad de la cuenta ----------

var (
	OrgFLogSignIns = t("Sign-ins and sessions", "Entradas y sesiones")
	OrgFLogAccess  = t("Sign-in methods and email", "Formas de entrar y correo")
	OrgFLogTokens  = t("Tokens", "Tokens")
	OrgFLogApps    = t("Apps and machines", "Aplicaciones y máquinas")
	OrgFLogAccount = t("Account changes", "Cambios en la cuenta")
	OrgFLogNoKind  = t("That type of activity doesn’t exist.", "Ese tipo de actividad no existe.")
	OrgFLogDates   = t("The end date must be after the start date.", "La fecha final debe ser posterior a la inicial.")
	OrgFLogOwn     = t("Each person sees their own security log, from their own session.", "El registro de seguridad lo ve cada persona, con su sesión.")
	OrgFLogNarrow  = t("You signed in with an organization’s single sign-on. To see your account’s security log, sign in with your passkey, GitHub, Google or “I can’t sign in”.", "Entraste con el inicio de sesión único de una organización. El registro de seguridad de tu cuenta se ve entrando con tu passkey, GitHub, Google o «No puedo entrar».")
)

// ---------- reglas de la organización y del proyecto ----------

var (
	OrgFRuleVisibility = t("The organization doesn’t allow that visibility in its projects (Organization → Changes → Rules).", "La organización no admite esa visibilidad en sus proyectos (Organización → Cambios → Reglas).")
	OrgFRuleDaysRange  = idioma.Nuevo1[int]("The maximum lifetime goes from 1 to %d days, or leave it empty for no limit.", "La caducidad máxima va de 1 a %d días, o vacía para no poner tope.")
	OrgFRuleSession    = t("Rules are changed from your web session, not with a token.", "Las reglas se cambian con tu sesión en la web, no con un token.")
	OrgFRuleApprovals  = t("The organization’s required approvals go from 0 (none) to 6.", "Los vistos buenos de la organización van de 0 (no pedir) a 6.")
	OrgFRuleOrgDays    = idioma.Nuevo1[int32]("The organization already requires tokens of at most %d days: the project can only require less.", "La organización ya pide tokens de %d días como mucho: el proyecto solo puede pedir menos.")
	OrgFRuleNoDays     = t("There’s no day limit set: there’s nothing to revoke.", "No hay tope de días puesto: no hay nada que revocar.")
	OrgFRuleInstance   = t("This installation doesn’t allow projects with that visibility.", "Esta instalación no admite proyectos con esa visibilidad.")
)

// ---------- conexión SAML ----------

var (
	OrgFSamlNotSaml     = t("the connection isn’t SAML", "la conexión no es SAML")
	OrgFSamlKey         = t("I couldn’t open the connection’s SP key: did the installation’s master key change? Prepare and activate a new certificate in Organization → Sign-in & security → Security", "no pude abrir la clave del SP de la conexión: ¿cambió la clave maestra de la instalación? Prepara y activa un certificado nuevo en Organización → Entrar y seguridad → Seguridad")
	OrgFSamlExpired     = idioma.Nuevo1[string]("That metadata expired on %s (validUntil): ask your provider for current metadata.", "Esos metadatos caducaron el %s (validUntil): pide a tu proveedor unos vigentes.")
	OrgFSamlNeedEntity  = t("Enter the provider’s identifier (entityID) or paste its metadata.", "Escribe el identificador del proveedor (entityID) o pega sus metadatos.")
	OrgFSamlEntityLong  = t("The provider’s identifier (entityID) is too long.", "El identificador del proveedor (entityID) es demasiado largo.")
	OrgFSamlNeedURL     = t("Enter the provider’s sign-in address or paste its metadata.", "Escribe la dirección de inicio de sesión del proveedor o pega sus metadatos.")
	OrgFSamlNeedCert    = t("Paste at least one signing certificate from the provider (or its metadata).", "Pega al menos un certificado de firma del proveedor (o sus metadatos).")
	OrgFSamlNameLong    = t("The connection’s name allows up to 60 characters.", "El nombre de la conexión admite hasta 60 caracteres.")
	OrgFSamlAttrLong    = t("An attribute’s name allows up to 256 characters.", "El nombre de un atributo admite hasta 256 caracteres.")
	OrgFSamlRole        = t("The role for automatic sign-up can be reader, contributor or maintainer; only another owner names an owner.", "El rol del alta automática puede ser lector, contribuidor o mantenedor; un dueño lo nombra otro dueño.")
	OrgFSamlHours       = t("A recent SSO session lasts between 1 and 720 hours.", "Una sesión SSO reciente dura entre 1 y 720 horas.")
	OrgFSamlDomain      = idioma.Nuevo1[string]("The domain %s isn’t verified: verify it before allowing it.", "El dominio %s no está verificado: verifícalo antes de admitirlo.")
	OrgFSamlHasOIDC     = t("This organization already has an OIDC connection: delete it to create a SAML one.", "Esta organización ya tiene una conexión OIDC: bórrala para crear una SAML.")
	OrgFSamlIssuerFixed = t("A connection’s provider (entityID) can’t be changed: delete it and create another. People already linked will have to link again.", "El proveedor (entityID) no se cambia en una conexión: bórrala y crea otra. Las personas ya vinculadas tendrán que vincularse de nuevo.")
	OrgFSamlNeedDomain  = t("An active connection needs at least one allowed domain.", "Una conexión activa necesita al menos un dominio admitido.")
	OrgFSamlHasSSO      = t("This organization already has an SSO connection.", "Esta organización ya tiene una conexión SSO.")
	OrgFSamlOrgNotSaml  = t("This organization’s connection isn’t SAML.", "La conexión de esta organización no es SAML.")
	OrgFSamlCertPending = t("There’s already a new certificate prepared: activate or discard it before preparing another.", "Ya hay un certificado nuevo preparado: actívalo o descártalo antes de preparar otro.")
	OrgFSamlNoCert      = t("There’s no new certificate prepared.", "No hay un certificado nuevo preparado.")
)

// ---------- grupos SCIM ----------

var (
	OrgFScimNoGroup        = t("That group doesn’t exist in this organization.", "Ese grupo no existe en esta organización.")
	OrgFScimNameMax        = idioma.Nuevo1[int]("displayName is required and allows up to %d characters.", "displayName es obligatorio y admite hasta %d caracteres.")
	OrgFScimGroupTaken     = idioma.Nuevo1[string]("There’s already a group named “%s”.", "Ya hay un grupo llamado «%s».")
	OrgFScimMore           = idioma.Nuevo1[int](" and %d more", " y %d más")
	OrgFScimRejected       = idioma.Nuevo1[string]("The rest of the change was applied. These don’t join the group because they aren’t active members of the organization and have no invitation: %s. Add them first.", "El resto del cambio se aplicó. No entran en el grupo porque no son miembros activos de la organización ni tienen invitación: %s. Dalos de alta antes.")
	OrgFScimNameRequired   = t("displayName is required.", "displayName es obligatorio.")
	OrgFScimNoSlug         = idioma.Nuevo1[string]("Couldn’t make a short name from “%s”.", "No se pudo sacar un nombre corto de «%s».")
	OrgFScimTeamOrExternal = t("There’s already a team with that name or externalId.", "Ya hay un equipo con ese nombre o externalId.")
	OrgFScimExternalTaken  = idioma.Nuevo1[string]("There’s already a group with externalId “%s”.", "Ya existe un grupo con externalId «%s».")
	OrgFScimTeamTaken      = idioma.Nuevo1[string]("There’s already a team “%s”.", "Ya hay un equipo «%s».")
)

// ---------- permisos: acciones de sesión y «no tienes permiso» ----------

var (
	OrgFActTeamJoin         = t("Ask to join a team", "Pedir entrar en un equipo")
	OrgFActTeams            = t("Create and manage teams", "Crear y administrar equipos")
	OrgFActMembers          = t("Manage members and their roles", "Gestionar miembros y sus roles")
	OrgFActOrgSettings      = t("Change the organization’s settings", "Cambiar los ajustes de la organización")
	OrgFActOrgAgents        = t("Create the organization’s agents", "Crear agentes de la organización")
	OrgFActBillingRead      = t("View the plan, usage and invoices", "Ver el plan, el uso y las facturas")
	OrgFActBilling          = t("Change the plan and payment", "Cambiar el plan y el pago")
	OrgFActSecurity         = t("Change the organization’s security policy", "Cambiar la política de seguridad de la organización")
	OrgFActRoles            = t("Define custom roles", "Definir roles propios")
	OrgFActAccess           = t("Decide who has access to the project", "Decidir quién tiene acceso al proyecto")
	OrgFActDelete           = t("Delete the project", "Borrar el proyecto")
	OrgFActCredentials      = t("Manage the mirrors’ credentials", "Manejar las credenciales de los espejos")
	OrgFActSite             = t("Turn on and change the website", "Encender y cambiar el sitio web")
	OrgFActWiki             = t("Write in the wiki", "Escribir en la wiki")
	OrgFDenied              = idioma.Nuevo1[string]("You don’t have permission for %s.", "No tienes permiso para %s.")
	OrgFDeniedPerson        = t(" A person decides this: ask whoever is responsible for you.", " Lo decide una persona: pídeselo a quien responde por ti.")
	OrgFDeniedOwner         = t(" An organization owner decides this.", " Lo decide un dueño de la organización.")
	OrgFDeniedOrgRole       = idioma.Nuevo1[string](" Ask for the “%s” role or higher in the organization; an organization owner grants it.", " Pide el rol «%s» o más en la organización; lo da un dueño de la organización.")
	OrgFDeniedProjectRole   = idioma.Nuevo1[string](" Ask for the “%s” role or higher in the project; the project’s owner grants it.", " Pide el rol «%s» o más en el proyecto; lo da quien es dueño del proyecto.")
	OrgFReceiveOnly         = t("This project receives “jig push” uploads from another server, and its code isn’t changed here. The change is made at the origin and arrives with the next upload.", "Este proyecto recibe las subidas de «jig push» desde otro servidor y aquí su código no se cambia. El cambio se hace en el origen y llega con la siguiente subida.")
	OrgFReceiveOnlyProposal = t("This project receives its history from somewhere else; open an issue.", "Este proyecto recibe su historia desde otro sitio; abre un issue.")
)

// ---------- papelera ----------

var (
	OrgFTrashNotFound = t("That isn’t in the trash.", "eso no está en la papelera")
	OrgFTrashTaken    = t("It can’t be restored: it’s already back, or there’s another one with that name; rename or remove the new one and try again.", "no se puede restaurar: ya está otra vez, o hay otro con ese nombre; renombra o quita el nuevo y repite")
	OrgFTrashGone     = t("It can’t be restored: what it belonged to no longer exists.", "no se puede restaurar: aquello a lo que pertenecía ya no existe")
	OrgFTrashPeople   = t("A person deletes things forever; what’s in the trash can be restored.", "eliminar para siempre lo hace una persona; lo que está en la papelera se puede restaurar")
	OrgFTrashOrgWide  = t("A person deletes what belongs to the whole organization: ask whoever is responsible for you.", "lo que es de toda la organización lo borra una persona: pídeselo a quien responde por ti")
)

// ---------- comprobaciones de la instalación y sus avisos ----------

var (
	OrgFCheckDB          = t("Database", "Base de datos")
	OrgFCheckJigd        = t("jigd", "jigd")
	OrgFCheckQueue       = t("Job queue", "Cola de trabajos")
	OrgFCheckJobs        = t("Discarded jobs", "Trabajos descartados")
	OrgFCheckIndex       = t("Code index", "Índice del código")
	OrgFCheckBackup      = t("Backup", "Respaldo")
	OrgFCheckBackupLast  = t("Last backup and restore", "Último respaldo y restauración")
	OrgFCheckBackupSpace = t("Space for backups", "Sitio para respaldos")
	OrgFCheckDisk        = t("Disk", "Disco")
	OrgFCheckMemory      = t("Memory", "Memoria")
	OrgFCheckVulns       = t("Vulnerability database", "Base de vulnerabilidades")
	OrgFCheckCert        = t("Certificate", "Certificado")
	OrgFCheckCertJigd    = t("jigd certificate", "Certificado de jigd")
	OrgFCheckCertSites   = t("Sites certificate", "Certificado de los sitios")
	OrgFCheckMail        = t("Outgoing mail", "Correo saliente")
	OrgFAlertMaxPeople   = t("At most 10 people; with none chosen, the administrators are notified.", "Como mucho 10 personas; sin elegir ninguna avisa a quien administra.")
	OrgFAlertNotAdmin    = idioma.Nuevo1[string]("Only installation administrators can receive notifications: “%s” isn’t one.", "Solo puede recibir avisos quien administra la instalación: «%s» no lo es.")
	OrgFAlertMute        = t("Muting goes from 0 (remove it) to 2160 hours (90 days). To never be notified, turn off its channels.", "El silencio va de 0 (quitarlo) a 2160 horas (90 días). Para no avisar nunca, apaga sus canales.")
)

// ---------- lo eliminado que vuelve al restaurar ----------

var (
	OrgFPurgeMailSubject = t("jighub: deleted things aren’t applied to the database", "jighub: hay cosas eliminadas sin aplicar a la base")
	OrgFPurgeMailBody    = idioma.Nuevo1[string]("The list of deleted items has lines that this installation’s database hasn’t applied (%s). This usually happens after restoring an older backup.\n\nNone of that has been deleted: whatever came back is quarantined (accounts can’t sign in, images aren’t served, a comment is set aside by itself and, for other deleted text whose copies can’t all be set aside, its project stays closed). Check the administration panel.", "La lista de lo eliminado tiene líneas que la base de esta instalación no ha aplicado (%s). Suele pasar al restaurar un respaldo anterior.\n\nNo se ha borrado nada de eso: lo que haya vuelto está en cuarentena (las cuentas no entran, las imágenes no se sirven, un comentario se aparta él solo y, con otro texto eliminado del que no se puedan apartar todas las copias, su proyecto queda cerrado). Mira el panel de administración.")
)

// ---------- moderación de la instalación y de la organización ----------

var (
	OrgFAppealsAdminOnly   = t("Installation appeals belong to whoever administers it", "Las apelaciones de la instalación son de quien la administra")
	OrgFAppealsProject     = t("A project’s appeals are resolved by whoever maintains it, in its moderation queue.", "Las de un proyecto las resuelve quien lo mantiene, en su cola de moderación.")
	OrgFAppeals            = t("Appeals", "Apelaciones")
	OrgFNoAppeals          = t("We couldn’t read the appeals", "No pudimos leer las apelaciones")
	OrgFNoProject          = t("We couldn’t read a project", "No pudimos leer un proyecto")
	OrgFNoReviewers        = t("We couldn’t read who reviews an appeal", "No pudimos leer quién revisa una apelación")
	OrgFAppealRejected     = t("Appeal rejected: the sanction stays.", "Apelación rechazada: la sanción sigue.")
	OrgFAppealAccepted     = t("Appeal accepted: the sanction was lifted and the reputation given back.", "Apelación aceptada: se levantó la sanción y se devolvió la reputación.")
	OrgFOrgModLeaders      = t("Organization moderation belongs to whoever runs it", "La moderación de la organización es de quien la dirige")
	OrgFOrgModOwners       = t("Only people with the owner role do this; an agent doesn’t moderate. In a project, whoever maintains it moderates its queue.", "Solo lo hacen personas con rol de dueño; un agente no modera. En un proyecto, quien lo mantiene modera su cola.")
	OrgFNoBlocks           = t("We couldn’t read the blocks", "No pudimos leer los bloqueos")
	OrgFNoLimits           = t("We couldn’t read the limits", "No pudimos leer los límites")
	OrgFNoModeration       = t("We couldn’t read the moderation", "No pudimos leer la moderación")
	OrgFNoCaps             = t("We couldn’t read the caps", "No pudimos leer los topes")
	OrgFLimitSet           = idioma.Nuevo3[string, string, string]("Limit set on all of %s’s projects: %s until %s.", "Límite puesto en todos los proyectos de %s: %s hasta %s.")
	OrgFNoActiveLimit      = t("there’s no active limit", "no hay un límite vigente")
	OrgFLimitLifted        = t("Organization limit removed.", "Límite de la organización quitado.")
	OrgFNoSuchAccount      = t("There’s no account with that name.", "No existe una cuenta con ese nombre.")
	OrgFBlockedDone        = idioma.Nuevo2[string, string]("You blocked @%s and everything that answers to them in %s’s projects. They’ll read your reason when they try.", "Bloqueaste a @%s y a todo lo que responde por ella en los proyectos de %s. Lee tu motivo cuando lo intente.")
	OrgFUnblockedDone      = idioma.Nuevo1[string]("Unblocked in %s’s projects.", "Desbloqueada en los proyectos de %s.")
	OrgFVetoedDone         = idioma.Nuevo2[string, string]("You banned @%s: they left %s and can’t come back until you lift the ban in Organization → General → Advanced → Moderation.", "Vetaste a @%s: salió de %s y no vuelve hasta que quites el veto en Organización → General → Avanzado → Moderación.")
	OrgFBlockedTitle       = idioma.Nuevo1[string]("You were blocked in %s’s projects", "Te bloquearon en los proyectos de %s")
	OrgFBlockedBody        = idioma.Nuevo1[string]("Reason: %s", "Motivo: %s")
	OrgFOutside            = t("What comes from outside", "Lo que llega de fuera")
	OrgFOutsideNone        = t("Nothing is open from accounts without a role in the project.", "No hay nada abierto por cuentas sin rol en el proyecto.")
	OrgFOutsideIntro       = t("What accounts without a role in the project have opened. Check what won’t go ahead and close it all at once; it can be reopened.", "Lo abierto por cuentas sin rol en el proyecto. Marca lo que no va a seguir y ciérralo de una vez; se puede reabrir.")
	OrgFOutsideMore        = t("There are more open items than are shown: they appear as you close these.", "Hay más cosas abiertas de las que se miran: aparecen al cerrar estas.")
	OrgFOutsideIssues      = t("Issues", "Issues")
	OrgFOutsideDiscussions = t("Discussions", "Discusiones")
	OrgFOutsideProposals   = t("Proposals", "Propuestas")
	OrgFOutsideWontDo      = t("It won’t be done", "No se va a hacer")
	OrgFOutsideSolved      = t("It’s already solved", "Ya está resuelto")
	OrgFOutsideClose       = t("Close checked", "Cerrar lo marcado")
	OrgFAuthorAgent        = idioma.Nuevo1[string]("@%s (agent)", "@%s (agente)")
	OrgFInstAppeals        = t("Installation appeals", "Apelaciones de la instalación")
	OrgFInstAppealsIntro   = t("Appeals against sanctions from all projects, open ones first. Another person who moderates the project or administers the installation resolves them, never whoever imposed the sanction. If accepted, the sanction is lifted and the reputation given back.", "Las apelaciones de sanciones de todos los proyectos, las abiertas primero. Las resuelve otra persona que modere el proyecto o administre la instalación, nunca quien puso la sanción. Si se acepta, la sanción se levanta y se devuelve la reputación.")
	OrgFNobodyAppealed     = t("Nobody has appealed a sanction", "Nadie ha apelado una sanción")
	OrgFNobodyAppealedHint = t("When a sanctioned person appeals, the appeal shows up here and for whoever moderates their project.", "Cuando una persona sancionada apele, su apelación llega aquí y a quienes moderan su proyecto.")
	OrgFOrgModIntro        = t("Block an account or limit who takes part in all of the organization’s projects. A project’s reports and sanctions are handled by whoever maintains it.", "Bloquea a una cuenta o limita quién participa en todos los proyectos de la organización. Los reportes y las sanciones de un proyecto los atiende quien lo mantiene.")
	OrgFBlockedInOrg       = t("Blocked in the organization", "Bloqueadas en la organización")
	OrgFBlockedExplain     = idioma.Nuevo1[string]("They can’t comment, propose changes, open discussions or star %s’s projects, or join the organization by invitation, link, directory or single sign-on. The block applies to the responsible person and all their agents. They also don’t get a role in any of its projects, and if they had one as an outsider they lose it. To ban a member, do it from their team, or remove them from the members first.", "No pueden comentar, proponer cambios, abrir discusiones ni destacar los proyectos de %s, ni entrar en la organización por invitación, enlace, directorio o entrada única. El bloqueo recae en la persona responsable y en todos sus agentes. Tampoco reciben rol en ninguno de sus proyectos, y si tenían alguno como persona de fuera lo pierden. A un miembro se le veta desde su equipo, o quítalo antes de los miembros.")
	OrgFNobodyBlocked      = t("Nobody is blocked", "Nadie está bloqueado")
	OrgFNobodyBlockedHint  = t("A blocked account reads your reason the next time it tries to take part.", "Una cuenta bloqueada lee tu motivo la próxima vez que intente participar.")
	OrgFBlockedBy          = idioma.Nuevo1[string]("blocked by @%s", "bloqueada por @%s")
	OrgFUntil              = idioma.Nuevo1[string]("until %s UTC", "hasta el %s UTC")
	OrgFLiftBlock          = t("Remove the block", "Quitar el bloqueo")
	OrgFBlockAccount       = t("Block an account", "Bloquear a una cuenta")
	OrgFUserName           = t("username", "nombre de usuario")
	OrgFBlockReasonHint    = t("The person reads it when they try to take part. Up to 500 characters. If it’s an agent, the block applies to whoever is responsible for it.", "La persona lo lee cuando intenta participar. Hasta 500 caracteres. Si es un agente, el bloqueo recae en su responsable.")
	OrgFDuration           = t("Duration", "Duración")
	OrgFUntilYouLift       = t("Until you remove it", "Hasta que lo quites")
	OrgFOneDay             = t("1 day", "1 día")
	OrgFThreeDays          = t("3 days", "3 días")
	OrgFSevenDays          = t("7 days", "7 días")
	OrgFThirtyDays         = t("30 days", "30 días")
	OrgFBlockInOrg         = t("Block in the organization", "Bloquear en la organización")
)

// ---------- comunidad de los proyectos de una organización ----------

var (
	OrgFNoProjects         = t("We couldn’t read the projects", "No pudimos leer los proyectos")
	OrgFDBFailed           = t("Reading the database failed. Reload in a few seconds.", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
	OrgFCommunityOf        = idioma.Nuevo1[string]("Community of %s", "Comunidad de %s")
	OrgFCommunityCrumb     = t("Community of its projects", "Comunidad de sus proyectos")
	OrgFNothingMissing     = t("Nothing missing.", "No le falta nada.")
	OrgFMissing            = idioma.Nuevo1[string]("Missing: %s", "Falta: %s")
	OrgFCommunityIntro     = t("What each project you maintain has and lacks for newcomers.", "Lo que tiene y lo que le falta a cada proyecto que mantienes, para quien llega.")
	OrgFNoSettingsProjects = t("There are no unarchived projects where you have settings permission.", "No hay proyectos sin archivar en los que tengas permiso de ajustes.")
	OrgFMostMissing        = t("Most often missing", "Lo que más falta")
	OrgFAddToProfileBefore = t("Adding it to the project", "Añadirlo al proyecto")
	OrgFAddToProfileAfter  = t("fixes it everywhere.", "lo arregla en todos.")
	OrgFProjectCount       = idioma.NuevoPlural("%s project", "%s projects", "%s proyecto", "%s proyectos")
	OrgFByProject          = t("By project", "Por proyecto")
	OrgFMetOfTotal         = idioma.Nuevo2[int, int]("%d of %d", "%d de %d")
	OrgFSeenAtOnce         = idioma.Nuevo1[int]("%d projects are checked at a time.", "Se miran %d proyectos de una vez.")
)

// ---------- uso de la API ----------

var (
	OrgFNoUsage         = t("We couldn’t read the usage figures", "No pudimos leer las cifras de uso")
	OrgFAPIUsage        = t("API usage", "Uso de la API")
	OrgFUsage           = t("Usage", "Uso")
	OrgFUsageMine       = t("Requests from your tokens and from the apps you authorized. Only you see this.", "Las peticiones de tus tokens y de las aplicaciones que autorizaste. Solo tú ves esto.")
	OrgFUsageOf         = idioma.Nuevo1[string]("Usage of %s", "Uso de %s")
	OrgFAgentName       = idioma.Nuevo1[string]("Agent %s", "Agente %s")
	OrgFAPIUsageOfAgent = idioma.Nuevo1[string]("API usage of @%s", "Uso de la API de @%s")
	OrgFUsageAgent      = t("Requests from this agent’s tokens. Visible to whoever can administer it.", "Las peticiones de los tokens de este agente. Lo ve quien puede administrarlo.")
	OrgFAPIUsageOf      = idioma.Nuevo1[string]("API usage of %s", "Uso de la API de %s")
	OrgFUsageApp        = t("The total of everyone who authorized the app. It doesn’t say who they are.", "La suma de todas las personas que autorizaron la aplicación. No se dice quiénes son.")
	OrgFUsageSince      = idioma.Nuevo2[int, string]("Last %d days, since %s (UTC). Show", "Últimos %d días, desde el %s (UTC). Ver")
	OrgFToday           = t("today", "hoy")
	OrgFDays7           = t("7 days", "7 días")
	OrgFDays30          = t("30 days", "30 días")
	OrgFUsageDelay      = t("Figures arrive up to 30 seconds late.", "Las cifras llegan con hasta 30 segundos de retraso.")
	OrgFPeopleUsed      = idioma.NuevoPlural("%s person used it", "%s people used it", "%s persona la usó", "%s personas la usaron")
	OrgFNoRequests      = t("No requests in these days", "Sin peticiones en estos días")
	OrgFNoRequestsHint  = t("Each token or app shows up here as soon as it makes a request.", "Aquí aparece cada token o aplicación en cuanto haga una petición.")
	OrgFAppPill         = t("app", "aplicación")
	OrgFEndedPill       = t("no longer valid", "ya no vale")
	OrgFRequestsWord    = t("requests", "peticiones")
	OrgFErroredWord     = t("with errors", "con error")
	OrgFLimitedWord     = t("rejected by the limit", "rechazadas por el límite")
	OrgFTopRoutes       = t("Most used routes", "Rutas más usadas")
	OrgFRoute           = t("Route", "Ruta")
	OrgFRequests        = t("Requests", "Peticiones")
	OrgFErrors          = t("Errors", "Errores")
	OrgFByLimit         = t("By limit", "Por límite")
)

// ---------- usos de un símbolo en otros proyectos ----------

var (
	OrgFNotIdentifier    = t("That name isn’t an identifier", "Ese nombre no es un identificador")
	OrgFSymbolsAre       = t("Symbols are program names: letters, digits and underscore.", "Los símbolos son nombres de programa: letras, dígitos y guion bajo.")
	OrgFUsesOf           = idioma.Nuevo1[string]("Uses of %s", "Usos de %s")
	OrgFNoDefinition     = idioma.Nuevo1[string]("There’s no definition of “%s” there at the tip of the trunk.", "En la punta del tronco no hay una definición de «%s» ahí.")
	OrgFSearchBusy       = t("There are too many searches at once. Wait a few seconds and try again.", "Hay demasiadas búsquedas a la vez. Espera unos segundos y vuelve a intentarlo.")
	OrgFSearchQuota      = t("You’ve used a lot of search time. Wait a minute.", "Has gastado mucho tiempo de búsqueda. Espera un minuto.")
	OrgFMoreFiles        = idioma.NuevoPlural("%s more file with uses", "%s more files with uses", "%s archivo más con usos", "%s archivos más con usos")
	OrgFNotAllFiles      = t("not all its files were searched", "no se miraron todos sus archivos")
	OrgFUnindexed        = idioma.NuevoPlural("%s file not indexed yet", "%s files not indexed yet", "%s archivo aún sin indexar", "%s archivos aún sin indexar")
	OrgFUsedBy           = idioma.Nuevo2[string, string]("Used by %s of %s", "Lo usan %s de %s")
	OrgFSearched         = idioma.NuevoPlural("%s searched", "%s searched", "%s mirado", "%s mirados")
	OrgFNobodyImports    = idioma.Nuevo1[string]("No other project imports it (%s)", "Ningún otro proyecto lo importa (%s)")
	OrgFSearchedProjects = idioma.NuevoPlural("%s project searched", "%s projects searched", "%s proyecto mirado", "%s proyectos mirados")
	OrgFNoUsesSeen       = idioma.Nuevo1[string]("No uses in what was searched (%s)", "Sin usos en lo que se miró (%s)")
	OrgFOutOfTime        = t("This search ran out of time before reaching every project.", "Se acabó el tiempo de esta búsqueda antes de llegar a todos los proyectos.")
	OrgFOutOfFiles       = t("The maximum number of files was read before reaching every project.", "Se leyó el máximo de archivos antes de llegar a todos los proyectos.")
	OrgFUsesTitleBefore  = t("Uses of", "Usos de")
	OrgFUsesTitleAfter   = t("in other projects", "en otros proyectos")
	OrgFDefinedIn        = t("Defined in", "Definido en")
	OrgFOnlyVisible      = t("Only projects you can see are searched.", "Solo se miran los proyectos que puedes ver.")
	OrgFUsesElsewhere    = idioma.Nuevo1[string]("Uses of %s in other projects", "Usos de %s en otros proyectos")
	OrgFBackToDefs       = t("Back to definitions", "Volver a las definiciones")
	OrgFImportedAs       = t("· imported as", "· se importa como")
	OrgFSeveralDefs      = t("There are several definitions of", "Hay varias definiciones de")
	OrgFPickOne          = t(". Pick one:", ". Elige una:")
	OrgFNotSearched      = t("Not searched", "Sin mirar")
	OrgFKeepSearching    = t("Continue with the next projects", "Seguir en los siguientes proyectos")
	OrgFBackToFirst      = t("Back to the first ones", "Volver a los primeros")
	OrgFCertaintyHelp    = t("Certain: it declares the dependency and imports the module that publishes the name. Possible: some of that is missing or can’t be known without compiling.", "Seguro: declara la dependencia e importa el módulo que publica el nombre. Posible: falta algo de eso o no se puede saber sin compilar.")
	OrgFSearchAsText     = idioma.Nuevo1[string]("Search for “%s” as text in all projects", "Buscar «%s» como texto en todos los proyectos")
	OrgFSure             = t("certain", "seguro")
	OrgFMaybe            = t("possible", "posible")
	OrgFMaybeBecause     = idioma.Nuevo1[string]("Possible because %s.", "Posible porque %s.")
	OrgFImportWord       = t("import", "importación")
)
