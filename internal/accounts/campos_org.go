package accounts

// El campo que cada «no» de una organización o un equipo lleva colgado (campoerr): la API lo pone en `error.details`.

import (
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/store"
)

var (
	badOrgSlug  = campoerr.Dato{Field: "slug", Expected: "letras minúsculas, números o guiones, empezando por letra o número, y no reservado", Min: 2, Max: 39} // idioma: no (lo lee la API)
	badOrgName  = campoerr.Dato{Field: "name", Expected: "un nombre visible en una línea, que no suplante a jighub ni a otra cuenta", Max: MaxOrgName}          // idioma: no (lo lee la API)
	badTeamSlug = campoerr.Dato{Field: "slug", Expected: "letras minúsculas, números y guiones", Max: 39}                                                       // idioma: no (lo lee la API)
	badTeamName = campoerr.Dato{Field: "name", Expected: "un nombre que no suplante a otra cuenta", Min: 1, Max: maxTeamName}                                   // idioma: no (lo lee la API)
	badTeamDesc = campoerr.Dato{Field: "description", Max: maxTeamDescription}

	badTeamReviewMethod = campoerr.Dato{Field: "review_assignment.method", Allowed: []string{"turno", "carga", "off"}}
	badTeamReviewCount  = campoerr.Dato{Field: "review_assignment.count", Max: store.MaxReviewSplit}
	badTeamParent       = campoerr.Dato{Field: "parent", Expected: "un equipo que no sea este ni uno de sus subequipos, sin pasar de los niveles que admite"} // idioma: no (lo lee la API)
	badTeamMember       = campoerr.Dato{Field: "handle", Expected: "una cuenta que ya sea miembro de la organización"}                                        // idioma: no (lo lee la API)
	badAnyRole          = campoerr.Dato{Field: "role", Allowed: []string{string(authz.RoleReader), string(authz.RoleContributor), string(authz.RoleMaintainer), string(authz.RoleOwner)}}
	badLinkRole         = campoerr.Dato{Field: "role", Allowed: []string{string(authz.RoleReader), string(authz.RoleContributor), string(authz.RoleMaintainer)}}
	badLinkUses         = campoerr.Dato{Field: "uses", Min: 1, Max: MaxLinkUses}
	badLinkHours        = campoerr.Dato{Field: "hours", Min: 1, Max: 720}
	badNoticeDays       = campoerr.Dato{Field: "days", Min: 1, Max: MaxOrgAnnouncementDays}
	badNoticeText       = campoerr.Dato{Field: "text", Expected: "el texto del aviso"}                                                  // idioma: no (lo lee la API)
	badNewLabels        = campoerr.Dato{Field: "labels", Expected: "etiquetas con nombre, color y descripción que valgan, sin repetir"} // idioma: no (lo lee la API)
	badNewSections      = campoerr.Dato{Field: "sections_off", Allowed: optionalSectionKeys()}
	badOrgTalks         = campoerr.Dato{Field: "project", Expected: "un proyecto de la organización, sin archivar y con las discusiones encendidas"} // idioma: no (lo lee la API)
)

// atField cuelga d de err sin cambiar su texto; nil sigue siendo nil.
func atField(err error, d campoerr.Dato) error { return campoerr.Con(err, d) }
