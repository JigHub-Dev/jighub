// Un enlace a una línea (un resultado de búsqueda, una definición) de un Markdown, una tabla o un JSON llega a su vista, que no
// tiene líneas: se abre como código, donde la línea existe.

// destinoCodigo es adónde ir, o '' si la dirección no pide una línea, ya se ve como código o no hay cómo verlo así.
export function destinoCodigo(hash, hayLineas, enlaceCodigo) {
  if (!/^#L\d+(-L?\d+)?$/.test(hash || '') || hayLineas || !enlaceCodigo) return ''
  return enlaceCodigo.split('#')[0] + hash
}
