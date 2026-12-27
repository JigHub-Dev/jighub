// Pegar o soltar una imagen en un .md del editor. El texto y las imágenes entran juntos en un solo cambio (o una sola
// propuesta) por la misma puerta que «Subir archivos» (POST …/subir), con sus mismas comprobaciones: nada nuevo en el servidor.
// Las imágenes viven solo en esta página hasta que se guarda.
import { tx } from '../js/idioma.js'
import { reemplaza } from './teclas.js'

export const MAX_IMAGENES = 8
export const TOPE_IMAGEN = 2 * 1024 * 1024
export const CARPETA = 'imagenes'
const TIPOS = { 'image/png': 'png', 'image/jpeg': 'jpg', 'image/gif': 'gif', 'image/webp': 'webp' }
const ES_MD = /\.(md|markdown|mdown|mdwn|mkd|mkdn|mkdown|mdx|rmd|qmd)$/i

const dos = (n) => String(n).padStart(2, '0')

// nombreDeImagen es el nombre con el que entra: el del archivo (o «pegada» si es del portapapeles) y la hora, para no pisar otro.
export function nombreDeImagen(nombre, tipo, ahora, ocupados = []) {
  let base = (nombre || '')
    .replace(/\.[^.]*$/, '')
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40)
  if (!base || base === 'image') base = 'pegada'
  const hora = `${ahora.getFullYear()}${dos(ahora.getMonth() + 1)}${dos(ahora.getDate())}-${dos(ahora.getHours())}${dos(ahora.getMinutes())}${dos(ahora.getSeconds())}`
  let fin = `${base}-${hora}.${TIPOS[tipo]}`
  for (let i = 2; ocupados.includes(fin); i++) fin = `${base}-${hora}-${i}.${TIPOS[tipo]}`
  return fin
}

export const enlaceDe = (nombre) => `${CARPETA}/${nombre}`
export const usadas = (texto, imagenes) => imagenes.filter((i) => texto.includes(`](${enlaceDe(i.nombre)})`))

// entradas son los campos del formulario de subida, en orden: los datos antes que los archivos y cada `ruta` antes del suyo.
export function entradas({ ruta, rutaOrig, base, eol, motivo, notas }, texto, imagenes) {
  const carpeta = ruta.includes('/') ? ruta.slice(0, ruta.lastIndexOf('/') + 1) : ''
  const fuera = [
    ['carpeta', ''],
    ['motivo', motivo],
    ['notas', notas],
    ['base', base],
  ]
  if (rutaOrig === ruta) fuera.push(['reemplaza', ruta])
  fuera.push(['ruta', ruta], ['archivo', new Blob([eol === 'crlf' ? texto.replace(/\n/g, '\r\n') : texto]), ruta.slice(carpeta.length)])
  for (const i of usadas(texto, imagenes)) fuera.push(['ruta', carpeta + enlaceDe(i.nombre)], ['archivo', i.archivo, i.nombre])
  return fuera
}

const el = (tag, clase, texto) => {
  const n = document.createElement(tag)
  if (clase) n.className = clase
  if (texto !== undefined) n.textContent = texto
  return n
}

export function montaImagenes(form, ta, ruta, signal) {
  const campo = ta.closest('.campo')
  if (!campo) return
  const caja = el('div', 'ed-imagenes')
  const aviso = el('p', 'prop-alerta')
  aviso.setAttribute('role', 'alert')
  aviso.hidden = true
  const titulo = el('p', 'campo-ayuda', tx('These images land with this change. They only live on this page until you save; the preview will treat them as missing.', 'Estas imágenes entran con este cambio. Viven solo en esta página hasta que guardes; la vista previa las dará por inexistentes.'))
  const lista = el('ul', 'ed-imagenes-lista')
  caja.append(titulo, lista, aviso)
  campo.append(caja)
  let imagenes = []
  let enviando = false
  const valor = (nombre) => form.elements.namedItem(nombre)?.value || ''

  const avisa = (t) => {
    aviso.textContent = t
    aviso.hidden = !t
    if (t) caja.hidden = false
  }
  const pinta = () => {
    const van = usadas(ta.value, imagenes)
    caja.hidden = !van.length && aviso.hidden
    titulo.hidden = lista.hidden = !van.length
    lista.replaceChildren(
      ...van.map((i) => {
        const li = el('li')
        const quitar = el('button', 'btn btn-pequeno', tx('Remove', 'Quitar'))
        quitar.type = 'button'
        quitar.addEventListener('click', () => {
          imagenes = imagenes.filter((x) => x !== i)
          ta.value = ta.value.split(`![](${enlaceDe(i.nombre)})`).join('')
          ta.dispatchEvent(new Event('input', { bubbles: true }))
          ta.focus()
        })
        li.append(el('span', 'mono', enlaceDe(i.nombre)), ` ${Math.ceil(i.archivo.size / 1024)} KB `, quitar)
        return li
      }),
    )
  }
  const anade = (archivos) => {
    avisa('')
    const enlaces = []
    for (const a of archivos) {
      if (a.size > TOPE_IMAGEN) avisa(tx('Each image can be up to 2 MB. Upload larger ones with “Upload files”.', 'Cada imagen puede pesar hasta 2 MB. Las más grandes súbelas con «Subir archivos».'))
      else if (usadas(ta.value, imagenes).length + enlaces.length >= MAX_IMAGENES) avisa(tx(`A change made in the editor holds ${MAX_IMAGENES} images.`, `Caben ${MAX_IMAGENES} imágenes en un cambio desde el editor.`))
      else {
        const nombre = nombreDeImagen(a.name, a.type, new Date(), imagenes.map((i) => i.nombre))
        imagenes.push({ nombre, archivo: a })
        enlaces.push(`![](${enlaceDe(nombre)})`)
      }
    }
    if (enlaces.length) {
      ta.focus()
      reemplaza(ta, enlaces.join('\n'))
    }
    pinta()
  }
  const imagenesDe = (datos) => [...(datos?.files || [])].filter((a) => TIPOS[a.type])
  for (const [evento, origen] of [['paste', 'clipboardData'], ['drop', 'dataTransfer']])
    ta.addEventListener(
      evento,
      (e) => {
        const archivos = imagenesDe(e[origen])
        if (!archivos.length || !ES_MD.test(ruta.value.trim()) || ta.readOnly) return
        e.preventDefault()
        anade(archivos)
      },
      { signal },
    )
  ta.addEventListener('input', pinta, { signal })

  const envia = async (accion) => {
    const datos = new FormData()
    const campos = { ruta: ruta.value.trim(), rutaOrig: valor('ruta_orig'), base: valor('base'), eol: valor('eol'), motivo: valor('motivo'), notas: valor('notas') }
    for (const [nombre, v, archivo] of entradas(campos, ta.value, imagenes)) datos.append(nombre, v, ...(archivo ? [archivo] : []))
    const proyecto = form.getAttribute('action').replace(/\/editar$/, '')
    enviando = true
    avisa(tx('Saving the text and images…', 'Guardando el texto y las imágenes…'))
    try {
      const r = await fetch(`${proyecto}/subir${accion === 'proponer' ? '?accion=proponer' : ''}`, { method: 'POST', headers: { Accept: 'application/json' }, body: datos, redirect: 'error', signal })
      const d = await r.json()
      if (r.ok && typeof d.href === 'string' && d.href.startsWith('/') && !d.href.startsWith('//')) {
        imagenes = []
        ta.defaultValue = ta.value // ya está guardado: que el navegador no avise al salir
        location.assign(d.href)
        return
      }
      const detalle = (d.problems || []).slice(0, 3).map((p) => `${p.path}: ${p.why}`)
      if (d.secret) detalle.push(tx('Remove what looks like a secret, or upload it with “Upload files”, where you can confirm it.', 'Quita lo que parece un secreto, o súbelo con «Subir archivos», donde se puede confirmar.'))
      avisa([d.error || tx('Couldn’t save.', 'No se pudo guardar.'), ...detalle].join(' '))
    } catch (e) {
      if (e.name !== 'AbortError') avisa(tx('The server didn’t answer as expected. Check the history to see if it landed before trying again.', 'El servidor no contestó como se esperaba. Comprueba en la historia si entró antes de repetir.'))
    } finally {
      enviando = false
    }
  }

  // Antes que nadie: con imágenes, el envío normal del formulario las perdería.
  form.addEventListener(
    'submit',
    (e) => {
      if (!usadas(ta.value, imagenes).length) return
      e.preventDefault()
      e.stopImmediatePropagation()
      const accion = e.submitter?.value || 'guardar'
      const rutaOrig = valor('ruta_orig')
      if (accion !== 'guardar' && accion !== 'proponer') avisa(tx('“View changes” reloads the page and would lose the images: save directly, or remove them first.', '«Ver cambios» recarga la página y perdería las imágenes: guarda directamente, o quítalas antes.'))
      else if (rutaOrig && rutaOrig !== ruta.value.trim()) avisa(tx('To add images, don’t change the path in the same change.', 'Para añadir imágenes no cambies la ruta en el mismo cambio.'))
      else if (!ES_MD.test(ruta.value.trim())) avisa(tx('Images can only go with a .md file.', 'Las imágenes solo acompañan a un archivo .md.'))
      else if (!enviando) envia(accion)
    },
    { signal, capture: true },
  )
  signal.addEventListener('abort', () => caja.remove())
  pinta()
}
