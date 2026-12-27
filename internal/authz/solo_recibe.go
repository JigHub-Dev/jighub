package authz

import (
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// ReceiveOnlyCode es el `details.reason` de jig, y el código de la API, de un cambio en un proyecto enlazado (`jig push`).
const ReceiveOnlyCode = "linked_receive_only"

// ReceiveOnlyPhrase es lo que se dice donde en un proyecto enlazado se ofrecería entrar un cambio.
var ReceiveOnlyPhrase = textos.OrgFReceiveOnly.En(idioma.ES)

// ReceiveOnlyProposalPhrase es lo que se dice donde en un proyecto enlazado se abriría (o reabriría) una propuesta.
var ReceiveOnlyProposalPhrase = textos.OrgFReceiveOnlyProposal.En(idioma.ES)
