package notify

// KindHeld: hay textos de primera contribución esperando a que alguien los apruebe (internal/conv/retencion.go). No es un
// evento (ni webhook ni actividad): conv deja en la bandeja de quien puede aprobar un solo aviso abierto por proyecto, con el
// número y nada de lo escrito ni de quién. Quien deja de poder cambiar los ajustes del proyecto deja de verlo (lectura.go).
const KindHeld Kind = "primera-contribucion"
