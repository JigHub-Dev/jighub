package textos

// Los errores que los paquetes de dominio de la comunidad enseñan en la web.
var (
	ComunidadDominioSponsorOrgPrivada  = t("this organization is private: it can’t have an active sponsorship page", "esta organización es privada: no puede tener una página de patrocinio activa")
	ComunidadDominioSponsorAgente      = t("an agent doesn’t sponsor or receive sponsorship: whoever is responsible for it receives it", "un agente no patrocina ni recibe patrocinio: lo recibe quien responde por él")
	ComunidadDominioSponsorTuMismo     = t("you can’t sponsor yourself", "no puedes patrocinarte a ti mismo")
	ComunidadDominioSponsorInactiva    = t("that sponsorship page isn’t active", "esa página de patrocinio no está activa")
	ComunidadDominioSponsorMonto       = t("the amount isn’t valid: a number greater than zero, with the currency’s decimals and no thousands separator", "el monto no es válido: un número mayor que cero, con los decimales de la moneda y sin separador de miles")
	ComunidadDominioSponsorMoneda      = t("that currency isn’t one of the accepted ones", "esa moneda no está entre las admitidas")
	ComunidadDominioSponsorPeriodo     = t("the frequency must be one-time, monthly or yearly", "la periodicidad debe ser única, mensual o anual")
	ComunidadDominioSponsorPrivacidad  = t("the privacy setting must be public or anonymous", "la privacidad debe ser pública o anónima")
	ComunidadDominioSponsorNivel       = t("that tier doesn’t exist on this page", "ese nivel no existe en esta página")
	ComunidadDominioSponsorTextoLargo  = t("the text is too long", "el texto es demasiado largo")
	ComunidadDominioSponsorNivelNombre = t("each tier needs a name of up to 40 characters and an amount greater than zero", "cada nivel necesita un nombre de hasta 40 caracteres y un monto mayor que cero")
	ComunidadDominioSponsorMaxNiveles  = t("a page has up to 6 tiers", "una página tiene hasta 6 niveles")
	ComunidadDominioSponsorPersona     = t("you need a person account", "hace falta una cuenta de persona")
	ComunidadDominioSponsorPagoReal    = t("real payments don’t exist yet: there are only simulated pledges", "el pago real todavía no existe: solo hay compromisos simulados")
)
