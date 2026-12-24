package authz

// ReceiveOnlyCode es el `details.reason` de jig, y el código de la API, de un cambio en un proyecto enlazado (`jig push`).
const ReceiveOnlyCode = "linked_receive_only"

// ReceiveOnlyPhrase es lo que se dice donde en un proyecto enlazado se ofrecería entrar un cambio.
const ReceiveOnlyPhrase = "Este proyecto recibe las subidas de «jig push» desde otro servidor y aquí su código no se cambia. " +
	"El cambio se hace en el origen y llega con la siguiente subida."

// ReceiveOnlyProposalPhrase es lo que se dice donde en un proyecto enlazado se abriría (o reabriría) una propuesta.
const ReceiveOnlyProposalPhrase = "Este proyecto recibe su historia desde otro sitio; abre un issue."
