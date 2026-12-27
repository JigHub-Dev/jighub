// Imágenes en los cuadros de un issue: pegar, soltar o elegir. La página dice adónde se suben con [data-imagenes] (solo si
// la instalación lo permite); sin JavaScript no sale ningún botón. Cada imagen se escribe en el texto como markdown, donde
// está el cursor.
import { tx } from './idioma.js'
const TIPOS = ['image/png', 'image/jpeg', 'image/webp', 'image/gif']
const TOPE = 4 * 1024 * 1024
const POR_TEXTO = 10
const CUADRO = 'textarea[name=body]'

const destino = () => document.querySelector('[data-imagenes]')?.dataset.imagenes
const cuadroDe = (e) => (e.target instanceof Element ? e.target.closest(CUADRO) : null)
const imagenes = (datos) => [...(datos?.files || [])].filter((f) => f.type.startsWith('image/'))

// El botón y el aviso de cada cuadro, justo debajo.
function controles(t) {
  if (t.nextElementSibling?.matches('[data-adj]')) return t.nextElementSibling
  const caja = document.createElement('div')
  caja.dataset.adj = ''
  caja.className = 'form-acciones'
  const boton = document.createElement('button')
  boton.type = 'button'
  boton.className = 'btn btn-fantasma btn-pequeno'
  boton.textContent = tx('Attach image', 'Adjuntar imagen')
  const campo = document.createElement('input')
  campo.type = 'file'
  campo.accept = TIPOS.join(',')
  campo.multiple = true
  campo.hidden = true
  const aviso = document.createElement('span')
  aviso.className = 'mut'
  aviso.setAttribute('role', 'status')
  aviso.dataset.adjAviso = ''
  boton.addEventListener('click', () => campo.click())
  campo.addEventListener('change', () => {
    sube(t, [...campo.files])
    campo.value = ''
  })
  caja.append(boton, campo, aviso)
  t.insertAdjacentElement('afterend', caja)
  return caja
}

const dice = (t, texto) => {
  controles(t).querySelector('[data-adj-aviso]').textContent = texto
}

const cambiado = (t) => t.dispatchEvent(new Event('input', { bubbles: true }))

function escribe(t, texto) {
  t.setRangeText(texto, t.selectionStart, t.selectionEnd, 'end')
  cambiado(t)
}

// cambia sustituye la marca de «subiendo» sin mover el cursor de quien sigue escribiendo.
function cambia(t, marca, por) {
  const i = t.value.indexOf(marca)
  if (i < 0) return por && escribe(t, por)
  t.setRangeText(por, i, i + marca.length, 'preserve')
  cambiado(t)
}

let serie = 0

async function sube(t, archivos) {
  const url = destino()
  if (!url) return
  // Cada fallo se guarda con su archivo: el de una imagen no lo tapa el «añadida» de la siguiente.
  const fallos = []
  let puestas = 0
  const falla = (f, por) => {
    fallos.push(tx(`“${f.name}”: ${por}`, `«${f.name}»: ${por}`))
    dice(t, fallos.join(' '))
  }
  for (const f of archivos) {
    if (!TIPOS.includes(f.type)) {
      falla(f, tx('only JPG, PNG, WebP or GIF images work. Save it in one of those formats.', 'solo se admiten imágenes JPG, PNG, WebP o GIF. Guárdala en uno de esos formatos.'))
      continue
    }
    if (f.size > TOPE) {
      falla(f, tx('it’s over 4 MB. Make it smaller and upload it again.', 'pesa más de 4 MB. Redúcela y vuelve a subirla.'))
      continue
    }
    if ((t.value.match(/-\/imagen\//g) || []).length >= POR_TEXTO) {
      falla(f, tx(`not added: a text can have at most ${POR_TEXTO} images.`, `no se añadió: van como mucho ${POR_TEXTO} imágenes por texto.`))
      break
    }
    const marca = `![${tx('Uploading image', 'Subiendo imagen')} ${++serie}…]()`
    escribe(t, marca)
    const form = t.form
    if (form) form.dataset.subiendo = Number(form.dataset.subiendo || 0) + 1
    dice(t, tx('Uploading the image…', 'Subiendo la imagen…'))
    try {
      const cuerpo = new FormData()
      cuerpo.append('imagen', f)
      const r = await fetch(url, { method: 'POST', body: cuerpo, headers: { Accept: 'application/json' }, credentials: 'same-origin' })
      const datos = await r.json().catch(() => ({}))
      if (!r.ok || !datos.markdown) throw new Error(datos.error || tx('The image couldn’t be uploaded. Reload the page and try again.', 'No se pudo subir la imagen. Recarga la página y prueba otra vez.'))
      cambia(t, marca, datos.markdown)
      puestas++
      dice(t, fallos.join(' '))
    } catch (e) {
      cambia(t, marca, '')
      falla(f, e instanceof TypeError ? tx('it couldn’t be uploaded: check your connection and attach it again.', 'no se pudo subir: revisa la conexión y vuelve a adjuntarla.') : e.message)
    } finally {
      if (form) form.dataset.subiendo = Number(form.dataset.subiendo) - 1
    }
  }
  const listas =
    puestas === 1
      ? tx('Image added. Others will see it when you save the text.', 'Imagen añadida. La verán los demás cuando guardes el texto.')
      : tx('Images added. Others will see them when you save the text.', 'Imágenes añadidas. Las verán los demás cuando guardes el texto.')
  if (puestas) dice(t, [...fallos, listas].join(' '))
}

document.addEventListener('paste', (e) => {
  const t = cuadroDe(e)
  const fs = imagenes(e.clipboardData)
  // Con texto además de la imagen (una hoja de cálculo, un documento) se pega el texto, como siempre.
  if (!t || !destino() || !fs.length || e.clipboardData.types.includes('text/plain')) return
  e.preventDefault()
  sube(t, fs)
})

document.addEventListener('dragover', (e) => {
  if (cuadroDe(e) && destino() && e.dataTransfer?.types.includes('Files')) e.preventDefault()
})

document.addEventListener('drop', (e) => {
  const t = cuadroDe(e)
  const fs = [...(e.dataTransfer?.files || [])]
  if (!t || !destino() || !fs.length) return
  e.preventDefault()
  sube(t, fs)
})

// Enviar con una subida a medias guardaría la marca: se espera. En captura, antes que htmx.
document.addEventListener(
  'submit',
  (e) => {
    const f = e.target
    if (!(Number(f.dataset.subiendo) > 0)) return
    e.preventDefault()
    e.stopPropagation()
    const t = f.querySelector(CUADRO)
    if (t) dice(t, tx('Wait for the image to finish uploading.', 'Espera a que termine de subir la imagen.'))
  },
  true,
)

const pon = () => destino() && document.querySelectorAll(CUADRO).forEach(controles)
pon()
document.addEventListener('htmx:afterSettle', pon)
document.addEventListener('focusin', (e) => {
  const t = cuadroDe(e)
  if (t && destino()) controles(t)
})
