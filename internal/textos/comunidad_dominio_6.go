package textos

import "jighub/internal/idioma"

// Discusiones, topes, enlaces y copias con datos (community).
var (
	ComunidadDominioSoloVotaciones           = idioma.Nuevo1[string]("“%s” only takes discussions with options to vote on: choose another category", "«%s» solo lleva discusiones con opciones para votar: elige otra categoría")
	ComunidadDominioEnlaceNoValido           = idioma.Nuevo1[string]("the address of “%s” isn’t valid (up to 300 characters, no spaces)", "la dirección de «%s» no es válida (hasta 300 caracteres, sin espacios)")
	ComunidadDominioEnlaceHttps              = idioma.Nuevo1[string]("the address of “%s” must start with https:// and point to a site", "la dirección de «%s» debe empezar por https:// y apuntar a un sitio")
	ComunidadDominioTopeFuera                = idioma.Nuevo1[int]("each cap goes from 0 (no cap) to %d", "cada tope va de 0 (sin tope) a %d")
	ComunidadDominioOpcionLarga              = idioma.Nuevo1[int]("each option takes up to %d characters", "cada opción admite hasta %d caracteres")
	ComunidadDominioEncuestaOpciones         = idioma.Nuevo2[int, int]("a poll has %d to %d options, one per line", "una encuesta lleva de %d a %d opciones, una por línea")
	ComunidadDominioSalioDeIssue             = idioma.Nuevo1[int32]("this discussion came from issue #%d: it can’t be converted back", "esta discusión salió del issue #%d: no se convierte de vuelta")
	ComunidadDominioYaEsIssue                = idioma.Nuevo1[int32]("this discussion was already turned into issue #%d", "esta discusión ya se convirtió en el issue #%d")
	ComunidadDominioCategoriaNombre          = idioma.Nuevo1[int]("the category name has 1 to %d characters", "el nombre de la categoría lleva de 1 a %d caracteres")
	ComunidadDominioCategoriaDescripcion     = idioma.Nuevo1[int]("the category description takes up to %d characters", "la descripción de la categoría admite hasta %d caracteres")
	ComunidadDominioCategoriasMaximo         = idioma.Nuevo1[int]("a project takes up to %d categories: archive or delete one", "un proyecto admite hasta %d categorías: archiva o borra alguna")
	ComunidadDominioCategoriaConDiscusiones  = idioma.NuevoPlural("the category has %s discussion: archive it instead of deleting it", "the category has %s discussions: archive it instead of deleting it", "la categoría tiene %s discusión: archívala en vez de borrarla", "la categoría tiene %s discusiones: archívala en vez de borrarla")
	ComunidadDominioCategoriaNoExisteDeEstas = idioma.Nuevo1[string]("that category doesn’t exist; this project’s categories are: %s", "esa categoría no existe; las de este proyecto son: %s")
	ComunidadDominioCategoriaElegirOtra      = idioma.Nuevo1[string]("that category is archived: choose another one: %s", "esa categoría está archivada: elige otra de %s")
	ComunidadDominioTipoPregunta             = t("Questions with a marked answer", "Preguntas con respuesta marcada")
	ComunidadDominioTipoAnuncio              = t("Announcements (only the maintainer opens them)", "Anuncios (solo los abre quien mantiene)")
	ComunidadDominioTipoEncuesta             = t("Polls (with options to vote on)", "Encuestas (con opciones para votar)")
	ComunidadDominioTipoGeneral              = t("Open conversation", "Conversación libre")
)
