package textos

import "jighub/internal/idioma"

// Facturación (billing).
var (
	ComunidadDominioUnaEmpresa        = t("This installation is for a single company and has no plans: nothing is limited or billed.", "Esta instalación es de una sola empresa y no tiene planes: nada se limita ni se factura.")
	ComunidadDominioPlanesAsigna      = t("Plans are assigned by whoever administers the installation: they can’t be signed up for or changed from here.", "Los planes los asigna quien administra la instalación: desde aquí no se contratan ni se cambian.")
	ComunidadDominioPlanNoExiste      = t("That plan doesn’t exist.", "Ese plan no existe.")
	ComunidadDominioPlanGratisCancela = idioma.Nuevo1[string]("To go back to the %s plan, cancel the subscription: it continues until the end of the period already paid.", "Para volver al plan %s cancela la suscripción: sigue hasta el final del periodo ya pagado.")
	ComunidadDominioPlanYaEsta        = idioma.Nuevo1[string]("The organization is already on the %s plan.", "La organización ya está en el plan %s.")
	ComunidadDominioFacturaNoExiste   = t("That invoice doesn’t exist.", "Esa factura no existe.")
	ComunidadDominioLimitesSoloAdmin  = t("Only the installation administrator sets limits by hand.", "Solo el administrador de la instalación fija límites a mano.")
	ComunidadDominioLimiteNoFijado    = t("That limit wasn’t set by hand.", "Ese límite no estaba fijado a mano.")
	ComunidadDominioTarjetaVisa       = t("Test Visa ending in 4242", "Visa de prueba terminada en 4242")
	ComunidadDominioTarjetaRechaza    = t("Test card ending in 0341 (the charge is declined)", "Tarjeta de prueba terminada en 0341 (el cobro se rechaza)")
	ComunidadDominioSinSuscripcion    = t("The organization has no subscription.", "La organización no tiene suscripción.")
	ComunidadDominioEligeMetodo       = t("Choose a test payment method first.", "Elige antes un método de pago de prueba.")
	ComunidadDominioCobroRechazado    = idioma.Nuevo1[string]("The test charge with “%s” was declined: the plan didn’t change. Choose another payment method.", "El cobro de prueba con «%s» se rechazó: el plan no cambió. Elige otro método de pago.")
	ComunidadDominioNadaQueCancelar   = t("There is no paid subscription to cancel.", "No hay una suscripción de pago que cancelar.")
	ComunidadDominioYaCancelada       = idioma.Nuevo1[string]("The subscription is already canceled: it ends on %s.", "La suscripción ya está cancelada: termina el %s.")
	ComunidadDominioNoEstabaCancelada = t("The subscription wasn’t canceled.", "La suscripción no estaba cancelada.")
	ComunidadDominioMetodoNoExiste    = t("That test payment method doesn’t exist.", "Ese método de pago de prueba no existe.")
)

// Foto de perfil (avatar) y carpeta de los sitios (sites).
var (
	ComunidadDominioFotoPesa     = t("The image is larger than 5 MB.", "La imagen pesa más de 5 MB.")
	ComunidadDominioFotoTipo     = t("Use JPG, PNG, WebP or GIF.", "Usa JPG, PNG, WebP o GIF.")
	ComunidadDominioFotoPixeles  = t("The image has too many pixels: at most 8000 per side and 30 megapixels.", "La imagen tiene demasiados píxeles: como mucho 8000 por lado y 30 megapíxeles.")
	ComunidadDominioFotoRota     = t("We couldn’t read that image: the file is damaged.", "No pudimos leer esa imagen: el archivo está dañado.")
	ComunidadDominioCarpetaLarga = idioma.Nuevo1[int]("The folder can’t be longer than %d characters.", "La carpeta no puede pasar de %d caracteres.")
	ComunidadDominioCarpetaForma = t("Write the folder as it is in the code, for example docs/sitio: without “..” or names that start with a dot.", "Escribe la carpeta como en el código, por ejemplo docs/sitio: sin «..» ni nombres que empiecen por punto.")
)

// Lo que se quita al limpiar un diseño (diseno/limpiar.go).
var (
	ComunidadDominioDisenoGrande         = t("The design is too big: at most 256 KB between HTML and CSS, 6000 elements and 64 levels.", "El diseño es demasiado grande: como mucho 256 KB entre HTML y CSS, 6000 elementos y 64 niveles.")
	ComunidadDominioDisenoImagen         = t("An image: only http or https addresses", "Una imagen: solo direcciones http o https")
	ComunidadDominioDisenoImagenesMas    = t("Too many images: at most 20", "Imágenes de más: como mucho 20")
	ComunidadDominioDisenoURLEscape      = t("url() with “\\”: it isn’t loaded (write the address without escapes)", "url() con «\\»: no se carga (escribe la dirección sin escapes)")
	ComunidadDominioDisenoImageSet       = t("image-set() with a quoted address: it isn’t loaded (put it inside url(\"…\"))", "image-set() con la dirección entre comillas: no se carga (ponla dentro de url(\"…\"))")
	ComunidadDominioDisenoImport         = t("@import: nothing is loaded from outside", "@import: no se carga nada de fuera")
	ComunidadDominioDisenoFuentes        = t("@font-face: only jighub’s typefaces are available (Geist, Geist Mono and Bricolage Grotesque)", "@font-face: solo están las tipografías de jighub (Geist, Geist Mono y Bricolage Grotesque)")
	ComunidadDominioDisenoStyle          = t("style with “!” or “\\”: not allowed in the attribute (put it in the CSS)", "style con «!» o «\\»: no se admite en el atributo (ponlo en el CSS)")
	ComunidadDominioDisenoEnlace         = t("A link: only to profiles, projects or http and https addresses", "Un enlace: solo a perfiles, proyectos o direcciones http y https")
	ComunidadDominioDisenoNoBloque       = idioma.Nuevo1[string]("%s: it isn’t a jighub block", "%s: no es un bloque de jighub")
	ComunidadDominioDisenoBloqueRepetido = idioma.Nuevo1[string]("%s: each block appears only once", "%s: cada bloque sale una sola vez")
	ComunidadDominioDisenoAtributo       = idioma.Nuevo1[string]("Attribute %s: not allowed", "Atributo %s: no se admite")
	ComunidadDominioDisenoNoAdmite       = idioma.Nuevo1[string]("%s: not allowed", "%s: no se admite")
	ComunidadDominioDisenoConservaDentro = idioma.Nuevo1[string]("%s: not allowed (what’s inside is kept)", "%s: no se admite (se conserva lo de dentro)")
)
