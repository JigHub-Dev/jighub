// Del `#…` de la dirección al encabezado que pintó jighub. El id sale del título en minúsculas, sin tildes ni eñes y con guiones,
// y en un README o en la wiki con «u-» delante (internal/md, ids.Generate), pero un enlace se escribe como el título: `#Sección`.
// Devuelve null si no hay a dónde ir o si el navegador ya llega solo. El hash es entrada de cualquiera: solo va a getElementById.
export function anclaDeHash(hash, doc) {
  let h = hash.slice(1)
  try {
    h = decodeURIComponent(h)
  } catch {
    // un «%» suelto o bytes que no son UTF-8: se busca como viene
  }
  if (!h || doc.getElementById(h)) return null
  const p = h.normalize('NFD').replace(/\p{Mn}/gu, '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')
  // Lo escrito tal cual gana a lo plegado. El enlace de un README ya trae su «u-».
  const plegados = !p ? [] : p.startsWith('u-') ? [p, 'u-' + p] : ['u-' + p, p]
  for (const id of ['u-' + h, ...plegados]) {
    const el = doc.getElementById(id)
    if (el) return el
  }
  return null
}
