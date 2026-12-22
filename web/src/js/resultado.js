// Un resultado nuevo quita el anterior: el aviso de arriba de la página (data-resultado) y los emergentes. Los avisos de
// estado (en pausa, archivado) no llevan la marca y se quedan.
export function retiraResultado(doc) {
  for (const e of doc.querySelectorAll('[data-resultado], #toasts > *')) e.remove()
}
