// Subir archivos y carpetas (internal/web/code_subir.templ). Sin Preact. Sin esta isla el formulario sube archivos sueltos; aquí
// se añaden carpetas, arrastrar y soltar, la lista de lo que se va a subir (con lo que reemplaza, lo que parece un secreto y lo que
// no se puede subir, según el servidor) y el progreso. Nada de innerHTML: los nombres de archivo solo entran como texto.

import { cifra, tx, txn } from '../js/idioma.js'

const CARPETAS = new Set(['node_modules', 'target', 'dist', '.git', '.jig', '.venv', 'jig.toml'])
const ARCHIVOS = new Set(['.ds_store', 'thumbs.db', '.git', '.jig', 'jig.toml'])
const MAX_RECOGIDOS = 20000
const FILAS = 300
const montadas = new WeakMap()

// porqueFuera explica por qué no se sube un nombre; vacío si se sube. Las mismas reglas las aplica el servidor.
function porqueFuera(nombre, esCarpeta) {
  // Windows quita los puntos del final y abre `.git` como `git~1`.
  const n = nombre
    .toLowerCase()
    .split(':')[0]
    .replace(/[. ]+$/, '')
    .replace(/^(git|jig)~\d+$/, '.$1')
    .replace(/^jig~\d+\.tom$/, 'jig.toml')
  if (!(esCarpeta ? CARPETAS : ARCHIVOS).has(n)) return ''
  if (n === 'jig.toml') return tx('it decides which commands the server runs', 'decide qué órdenes ejecuta el servidor')
  if (n === '.git' || n === '.jig') return tx('internal data, not code', 'datos internos, no es código')
  return tx('it is generated again or belongs to the system', 'se vuelve a generar o es del sistema')
}

const tamano = (n) => (n < 1024 ? `${n} B` : n < 1 << 20 ? `${(n / 1024).toFixed(1)} KB` : `${(n / (1 << 20)).toFixed(1)} MB`)

function el(tag, clase, texto) {
  const e = document.createElement(tag)
  if (clase) e.className = clase
  if (texto !== undefined) e.textContent = texto
  return e
}

function boton(texto, clase = 'btn') {
  const b = el('button', clase, texto)
  b.type = 'button'
  return b
}

// recorre lee una entrada soltada. Las carpetas que no se suben no se abren.
async function recorre(entrada, pon, fuera) {
  const ruta = entrada.fullPath.replace(/^\/+/, '')
  const porque = porqueFuera(entrada.name, entrada.isDirectory)
  if (porque) return fuera(entrada.isDirectory ? `${ruta}/` : ruta, porque)
  if (entrada.isFile) {
    const archivo = await new Promise((ok, mal) => entrada.file(ok, mal))
    return pon(ruta, archivo)
  }
  const lector = entrada.createReader()
  for (;;) {
    const tanda = await new Promise((ok, mal) => lector.readEntries(ok, mal))
    if (!tanda.length) return true
    for (const hija of tanda) if ((await recorre(hija, pon, fuera)) === false) return false
  }
}

// Sin sesión la subida responde 401, o 404 en un proyecto privado.
export function sinSesion(estado, datos) {
  if (estado === 401) return tx('Your session expired. Sign in on another tab and press again: your files are still selected.', 'Tu sesión venció. Entra en otra pestaña y vuelve a pulsar: tus archivos siguen elegidos.')
  if (estado === 404 && !datos) return tx('Project not found: your session may have expired. Sign in on another tab and retry.', 'No encontramos el proyecto: puede que tu sesión venciera. Entra en otra pestaña y vuelve a pulsar: tus archivos siguen elegidos.')
  return ''
}

export function montar(marca) {
  const form = marca.closest('form[data-subir]')
  if (!form) return
  const ac = new AbortController()
  const { signal } = ac
  const q = (s) => form.querySelector(s)
  const tope = { archivos: +form.dataset.maxArchivos, total: +form.dataset.maxTotal, archivo: +form.dataset.maxArchivo }
  const carpeta = form.dataset.carpeta
  const vacio = form.hasAttribute('data-vacio')
  const motivo = q('[name=motivo]')
  const notas = q('[name=notas]')
  const resumen = q('[data-resumen]')
  const lista = q('[data-lista]')
  const zona = q('[data-zona]')
  const nativo = q('[data-nativo] input')
  const entradaCarpeta = q('[data-entrada-carpeta]')
  const enviar = q('[data-subir-boton]')
  const cancelar = q('[data-cancelar]')
  const progreso = q('[data-progreso]')
  const textoProgreso = q('[data-progreso-texto]')
  const textoEnviar = enviar.textContent
  const proponer = q('[data-subir-proponer]')

  const elegidos = new Map() // ruta relativa elegida -> { archivo, deCarpeta }
  const fuera = new Map() // ruta que se dejó fuera -> por qué
  let quitarRaiz = null // null: sin decidir
  let revision = null // { base, avisos: Map, zonas, lleno }
  const sospechosos = new Set() // rutas en las que el servidor vio un secreto al recibir el contenido (la revisión solo mira nombres)
  let secretosSi = false
  let secretosVistos = ''
  let turno = 0
  let espera = 0
  let xhr = null
  let hecho = false

  q('[data-elegir]').hidden = false
  q('[data-nativo]').hidden = true
  nativo.removeAttribute('name')

  const alerta = el('div', 'prop-alerta sub-alerta')
  alerta.setAttribute('role', 'alert')
  alerta.tabIndex = -1
  alerta.hidden = true
  form.prepend(alerta)
  const avisa = (texto, filas = [], entrar = false) => {
    alerta.replaceChildren()
    alerta.hidden = !texto
    if (!texto) return
    const caja = el('div')
    caja.append(el('p', '', texto))
    if (filas.length) {
      const ul = el('ul', 'sub-problemas')
      for (const f of filas.slice(0, 50)) {
        const li = el('li')
        li.append(el('span', 'mono', f.path), ` ${f.why}`)
        ul.append(li)
      }
      caja.append(ul)
    }
    if (entrar) {
      const a = el('a', 'btn', tx('Sign in', 'Entrar'))
      a.href = '/entrar'
      a.target = '_blank' // en otra pestaña: irse de esta perdería los archivos elegidos
      caja.append(a)
    }
    alerta.append(caja)
    alerta.focus()
  }

  // La carpeta de arriba que comparten todos los que llegaron en una carpeta; vacío si no hay una sola.
  const raizComun = () => {
    let raiz = ''
    for (const [rel, x] of elegidos) {
      if (!x.deCarpeta) return ''
      const corte = rel.indexOf('/')
      if (corte < 0) return ''
      const r = rel.slice(0, corte)
      if (raiz && r !== raiz) return ''
      raiz = r
    }
    return raiz
  }

  // seleccion son los archivos con la ruta que van a tener en el proyecto.
  const seleccion = () => {
    const raiz = raizComun()
    const quitar = raiz && (quitarRaiz ?? (vacio && !carpeta))
    return [...elegidos].map(([rel, x]) => {
      const resto = quitar ? rel.slice(raiz.length + 1) : rel
      return { rel, ruta: carpeta ? `${carpeta}/${resto}` : resto, archivo: x.archivo }
    })
  }

  const agrega = (rel, archivo, deCarpeta) => {
    const trozos = rel.split('/')
    for (let i = 0; i < trozos.length; i++) {
      const porque = porqueFuera(trozos[i], i < trozos.length - 1)
      if (porque) {
        const que = trozos.slice(0, i + 1).join('/')
        fuera.set(i < trozos.length - 1 ? `${que}/` : que, porque)
        return true
      }
    }
    if (elegidos.size >= MAX_RECOGIDOS) return false
    elegidos.set(rel, { archivo, deCarpeta })
    return true
  }

  // avisoDe es lo que se sabe de un archivo: lo de la revisión y lo que se vio al intentar subirlo.
  const avisoDe = (s) => {
    const a = (revision && revision.avisos.get(s.ruta)) || {}
    return sospechosos.has(s.ruta.normalize('NFC')) ? { ...a, secret: true } : a
  }

  const cambio = () => {
    form.toggleAttribute('data-pendiente', elegidos.size > 0) // acceso.js no recarga con archivos elegidos
    avisa('')
    revision = null
    turno++
    pinta()
    clearTimeout(espera)
    if (elegidos.size) espera = setTimeout(revisa, 350)
  }

  // revisa pregunta al servidor qué reemplaza, qué parece un secreto y qué no cabe, sin mandar contenido.
  function revisa() {
    clearTimeout(espera)
    const mio = ++turno
    const sel = seleccion()
    if (!sel.length || sel.length > tope.archivos) return Promise.resolve(false)
    return (async () => {
      try {
        const r = await fetch(form.dataset.revisar, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
          body: JSON.stringify({ carpeta, files: sel.map((s) => ({ p: s.ruta, s: s.archivo.size })) }),
          signal,
        })
        const d = await r.json().catch(() => null)
        if (mio !== turno) return false
        const sesion = sinSesion(r.status, d)
        if (sesion) {
          avisa(sesion, [], true)
          return false
        }
        if (!r.ok || !d || !d.items) {
          avisa((d && d.error) || (r.status === 429 ? tx('Too many requests. Wait a minute: your selection is still here.', 'Demasiadas peticiones seguidas. Espera un minuto: tu selección sigue aquí.') : tx(`The list could not be checked (${r.status}). Your selection is still here.`, `No se pudo revisar la lista (${r.status}). Tu selección sigue aquí.`)))
          return false
        }
        revision = { base: d.base, avisos: new Map(d.items.map((i) => [i.p, i])), zonas: d.zones || [], sinSaber: d.zoneUnsure || '', lleno: d.full || '' }
        const secretos = d.items.filter((i) => i.secret).map((i) => i.p).sort().join('\n')
        if (secretos !== secretosVistos) {
          secretosVistos = secretos
          secretosSi = false
        }
        pinta()
        return true
      } catch {
        if (mio === turno && !signal.aborted) avisa(tx('No connection to the server. Your selection is still here.', 'Sin conexión con el servidor. Tu selección sigue aquí.'))
        return false
      }
    })()
  }

  function pinta() {
    const sel = seleccion()
    const total = sel.reduce((n, s) => n + s.archivo.size, 0)
    const porque = (s) => (s.archivo.size > tope.archivo ? tx(`Over ${tamano(tope.archivo)}, the per-file limit. Remove it: downloads work better as release attachments.`, `Pesa más de ${tamano(tope.archivo)}, el máximo por archivo. Quítalo: si es algo que se descarga, va mejor como adjunto de una versión.`) : avisoDe(s).why || '')
    const malos = sel.filter((s) => porque(s))
    const secretos = sel.filter((s) => avisoDe(s).secret && !porque(s))
    const reemplazos = sel.filter((s) => avisoDe(s).replace && !porque(s))

    const partes = []
    if (sel.length) partes.push(`${txn(sel.length, ['%s file', '%s files'], ['%s archivo', '%s archivos'])}, ${tamano(total)}.`)
    if (revision) {
      if (reemplazos.length) partes.push(`${txn(reemplazos.length, ['%s replaces an existing one', '%s replace existing ones'], ['%s reemplaza uno que ya existe', '%s reemplazan otros que ya existen'])}.`)
      if (malos.length) partes.push(`${txn(malos.length, ['%s cannot be uploaded', '%s cannot be uploaded'], ['%s no se puede subir', '%s no se pueden subir'])}.`)
    } else if (sel.length && sel.length <= tope.archivos) partes.push(tx('Checking what it replaces.', 'Revisando qué reemplaza.'))
    if (fuera.size) partes.push(`${txn(fuera.size, ['%s path was left out', '%s paths were left out'], ['%s ruta quedó fuera', '%s rutas quedaron fuera'])}.`)
    resumen.textContent = partes.join(' ')

    // Repintar no puede llevarse el foco: se anota qué control lo tenía (data-clave) y se le devuelve al final.
    const enfocado = lista.contains(document.activeElement) ? document.activeElement.dataset.clave : undefined
    lista.replaceChildren()
    lista.hidden = !sel.length && !fuera.size

    const problema = (texto, accion, hacer, clave) => {
      const p = el('div', 'sub-problema')
      p.append(el('p', '', texto))
      if (accion) {
        const b = boton(accion)
        b.dataset.clave = clave
        b.addEventListener('click', hacer)
        p.append(b)
      }
      lista.append(p)
    }
    const quita = (cuales) => {
      for (const s of cuales) elegidos.delete(s.rel)
      cambio()
    }
    if (sel.length > tope.archivos) problema(tx(`That is ${cifra(sel.length)} files and one upload holds ${cifra(tope.archivos)}. Choose fewer: upload one subfolder at a time.`, `Son ${sel.length} archivos y caben ${tope.archivos} en una subida. Elige menos: sube una subcarpeta cada vez.`), tx('Clear the selection', 'Vaciar la selección'), () => quita(sel), 'vaciar')
    if (total > tope.total) problema(tx(`They add up to ${tamano(total)} and one upload holds ${tamano(tope.total)}. Remove files or upload them in several rounds.`, `Pesan ${tamano(total)} y caben ${tamano(tope.total)} en una subida. Quita archivos o súbelos en varias veces.`), tx('Clear the selection', 'Vaciar la selección'), () => quita(sel), 'vaciar')
    if (revision && revision.lleno) problema(revision.lleno)
    if (malos.length) problema(`${txn(malos.length, ['%s file cannot be uploaded', '%s files cannot be uploaded'], ['%s archivo no se puede subir', '%s archivos no se pueden subir'])}.`, tx('Remove the ones that cannot', 'Quitar los que no se pueden'), () => quita(malos), 'malos')
    if (revision && revision.zonas.length) {
      const zonas = revision.zonas.join(', ')
      problema(tx(`Protected areas (${zonas}): the change may need approval.`, `Hay zonas protegidas (${zonas}): el cambio puede quedar esperando una aprobación.`))
    }
    if (revision && revision.sinSaber) problema(revision.sinSaber)

    const raiz = raizComun()
    if (raiz) {
      const l = el('label', 'sub-marca')
      const c = el('input')
      c.type = 'checkbox'
      c.checked = quitarRaiz ?? (vacio && !carpeta)
      c.dataset.clave = 'raiz'
      c.addEventListener('change', () => {
        quitarRaiz = c.checked
        cambio()
      })
      l.append(c, el('span', '', tx(`Upload what is inside “${raiz}”, without the “${raiz}” folder.`, `Subir lo que hay dentro de «${raiz}», sin la carpeta «${raiz}».`)))
      lista.append(l)
    }

    if (secretos.length) {
      const caja = el('fieldset', 'sub-confirmar')
      caja.append(el('legend', '', `${txn(secretos.length, ['%s file seems to hold a secret', '%s files seem to hold secrets'], ['%s archivo parece guardar un secreto', '%s archivos parecen guardar secretos'])} ${tx('(keys, passwords or tokens). History is never erased.', '(claves, contraseñas o tokens). Lo que entra en la historia no se borra.')}`))
      const l = el('label', 'sub-marca')
      const c = el('input')
      c.type = 'checkbox'
      c.checked = secretosSi
      c.dataset.clave = 'secretos'
      c.addEventListener('change', () => (secretosSi = c.checked))
      l.append(c, el('span', '', tx('Yes, I want to upload them.', 'Sí, quiero subirlos.')))
      const b = boton(tx('Remove them from the selection', 'Quitarlos de la selección'))
      b.dataset.clave = 'quitar-secretos'
      b.addEventListener('click', () => quita(secretos))
      caja.append(l, b)
      lista.append(caja)
    }

    if (sel.length) {
      const orden = (s) => (porque(s) ? 0 : avisoDe(s).secret ? 1 : avisoDe(s).replace ? 2 : 3)
      const filas = sel.map((s) => [orden(s), s]).sort((a, b) => a[0] - b[0] || a[1].ruta.localeCompare(b[1].ruta))
      const ul = el('ul', 'sub-filas')
      ul.setAttribute('aria-label', tx('Files to be uploaded', 'Archivos que se van a subir'))
      for (const [n, s] of filas.slice(0, FILAS)) {
        const li = el('li', 'sub-fila')
        const estado = !revision ? '' : n === 0 ? tx('Not uploaded', 'No se sube') : n === 1 ? (avisoDe(s).replace ? tx('Possible secret, replaces', 'Posible secreto, reemplaza') : tx('Possible secret', 'Posible secreto')) : n === 2 ? tx('Replaces', 'Reemplaza') : tx('New', 'Nuevo')
        li.append(el('span', 'sub-ruta mono', s.ruta), el('span', `sub-estado sub-estado-${n}`, n === 0 && !revision ? tx('Not uploaded', 'No se sube') : estado), el('span', 'sub-peso', tamano(s.archivo.size)))
        const b = boton(tx('Remove', 'Quitar'), 'btn btn-fantasma sub-quitar')
        b.setAttribute('aria-label', tx(`Remove ${s.ruta}`, `Quitar ${s.ruta}`))
        b.dataset.clave = `quitar:${s.rel}`
        b.addEventListener('click', () => {
          const i = [...ul.querySelectorAll('.sub-quitar')].indexOf(b)
          quita([s])
          const otros = lista.querySelectorAll('.sub-quitar')
          ;(otros[Math.min(i, otros.length - 1)] || q('[data-elegir-archivos]')).focus()
        })
        li.append(b)
        if (porque(s)) li.append(el('span', 'sub-porque', porque(s)))
        ul.append(li)
      }
      lista.append(ul)
      if (filas.length > FILAS) lista.append(el('p', 'campo-ayuda', tx(`And ${cifra(filas.length - FILAS)} more, not shown (the ones that need attention go first).`, `Y ${filas.length - FILAS} más, que no se muestran (van primero los que necesitan atención).`)))
    }

    if (fuera.size) {
      const d = el('details', 'sub-fuera')
      const resumenFuera = el('summary', '', txn(fuera.size, ['%s path was left out', '%s paths were left out'], ['Se dejó fuera %s ruta', 'Se dejaron fuera %s rutas']))
      resumenFuera.dataset.clave = 'fuera'
      d.append(resumenFuera)
      const ul = el('ul')
      for (const [ruta, why] of [...fuera].slice(0, 100)) {
        const li = el('li')
        li.append(el('span', 'mono', ruta), ` ${why}`)
        ul.append(li)
      }
      d.append(ul)
      lista.append(d)
    }

    enviar.textContent = reemplazos.length ? tx(`${textoEnviar} and replace ${cifra(reemplazos.length)}`, `${textoEnviar} y reemplazar ${reemplazos.length}`) : textoEnviar
    if (enfocado) (lista.querySelector(`[data-clave="${CSS.escape(enfocado)}"]`) || q('[data-elegir-archivos]')).focus()
  }

  // ---------- elegir ----------

  const deArchivos = (input, deCarpeta) => {
    for (const f of input.files) {
      if (!agrega(deCarpeta ? f.webkitRelativePath || f.name : f.name, f, deCarpeta)) {
        avisa(tx(`Only ${cifra(MAX_RECOGIDOS)} files were read: choose a smaller folder.`, `Solo se leyeron ${MAX_RECOGIDOS} archivos: elige una carpeta más pequeña.`))
        break
      }
    }
    input.value = ''
    cambio()
  }
  q('[data-elegir-archivos]').addEventListener('click', () => nativo.click(), { signal })
  q('[data-elegir-carpeta]').addEventListener('click', () => entradaCarpeta.click(), { signal })
  nativo.addEventListener('change', () => deArchivos(nativo, false), { signal })
  entradaCarpeta.addEventListener('change', () => deArchivos(entradaCarpeta, true), { signal })

  const conArchivos = (e) => e.dataTransfer && [...e.dataTransfer.types].includes('Files')
  // Soltar fuera de la zona no puede abrir el archivo y perder la selección.
  for (const tipo of ['dragover', 'drop']) {
    window.addEventListener(tipo, (e) => conArchivos(e) && e.preventDefault(), { signal })
  }
  zona.addEventListener('dragover', (e) => conArchivos(e) && zona.classList.add('sub-encima'), { signal })
  zona.addEventListener('dragleave', (e) => !zona.contains(e.relatedTarget) && zona.classList.remove('sub-encima'), { signal })
  zona.addEventListener(
    'drop',
    async (e) => {
      if (!conArchivos(e)) return
      e.preventDefault()
      zona.classList.remove('sub-encima')
      if (xhr) return
      // Las entradas hay que pedirlas antes del primer await: luego el navegador vacía la lista.
      const entradas = [...e.dataTransfer.items].map((i) => i.webkitGetAsEntry && i.webkitGetAsEntry()).filter(Boolean)
      resumen.textContent = tx('Reading what you dropped.', 'Leyendo lo que soltaste.')
      try {
        for (const entrada of entradas) {
          const dentro = entrada.isDirectory
          const pon = (ruta, archivo) => agrega(ruta, archivo, dentro)
          if ((await recorre(entrada, pon, (ruta, why) => fuera.set(ruta, why) && true)) === false) {
            avisa(tx(`Only ${cifra(MAX_RECOGIDOS)} files were read: choose a smaller folder.`, `Solo se leyeron ${MAX_RECOGIDOS} archivos: elige una carpeta más pequeña.`))
            break
          }
        }
        cambio()
      } catch {
        cambio()
        avisa(tx('Some dropped files couldn’t be read. Check the list first.', 'No se pudo leer parte de lo que soltaste. Mira la lista antes de subir.'))
      }
    },
    { signal },
  )

  // ---------- subir ----------

  const ocupado = (si) => {
    enviar.disabled = si
    if (proponer) proponer.disabled = si
    cancelar.hidden = !si
    progreso.hidden = !si
    for (const b of zona.querySelectorAll('button')) b.disabled = si
    lista.inert = si
    motivo.readOnly = si
    notas.readOnly = si
  }

  form.addEventListener(
    'submit',
    async (e) => {
      e.preventDefault()
      if (xhr) return
      if (!elegidos.size) return avisa(tx('Choose at least one file to upload.', 'Elige al menos un archivo para subir.'))
      if (!motivo.value.trim()) {
        motivo.focus()
        return motivo.reportValidity()
      }
      if (!revision) {
        if (seleccion().length > tope.archivos) return avisa(tx(`One upload holds ${cifra(tope.archivos)} files. Choose fewer.`, `Caben ${tope.archivos} archivos en una subida. Elige menos.`))
        const antes = enviar.textContent
        if (!(await revisa())) return
        // Si la revisión cambió lo que el botón decía, la persona lo mira antes de confirmar.
        if (enviar.textContent !== antes) return avisa(tx('The list is checked now: look at what gets replaced and press again.', 'La lista ya está revisada: mira lo que se reemplaza y vuelve a pulsar.'))
      }
      const sel = seleccion()
      const total = sel.reduce((n, s) => n + s.archivo.size, 0)
      if (sel.length > tope.archivos || total > tope.total || sel.some((s) => s.archivo.size > tope.archivo || avisoDe(s).why)) {
        return avisa(tx('Before uploading, remove what does not fit or cannot be uploaded (it is marked in the list).', 'Antes de subir, quita lo que no cabe o no se puede subir (está marcado en la lista).'))
      }
      if (sel.some((s) => avisoDe(s).secret) && !secretosSi) return avisa(tx('Some files look like secrets: remove them or check that you want to upload them.', 'Hay archivos que parecen secretos: quítalos o marca que quieres subirlos.'))
      avisa('')
      // Los campos van antes que los archivos: el servidor los conserva aunque un archivo falle.
      const datos = new FormData()
      datos.append('carpeta', carpeta)
      datos.append('motivo', motivo.value)
      datos.append('notas', notas.value)
      datos.append('base', revision.base)
      for (const s of sel) {
        if (avisoDe(s).replace) datos.append('reemplaza', s.ruta)
        if (avisoDe(s).secret) datos.append('secreto', s.ruta)
      }
      for (const s of sel) {
        datos.append('ruta', s.ruta)
        datos.append('archivo', s.archivo)
      }
      // «Proponer para revisión» manda lo mismo a su propia dirección.
      sube(datos, e.submitter?.getAttribute('formaction') || form.action)
    },
    { signal },
  )

  function sube(datos, destino) {
    const x = (xhr = new XMLHttpRequest())
    const barra = progreso.querySelector('progress')
    let anunciado = -25
    ocupado(true)
    barra.value = 0
    textoProgreso.textContent = tx('Sending.', 'Enviando.')
    const termina = () => {
      xhr = null
      ocupado(false)
    }
    x.upload.addEventListener('progress', (e) => {
      if (!e.lengthComputable) return
      const pct = Math.floor((100 * e.loaded) / e.total)
      barra.value = pct
      // El lector de pantalla oye cada cuarto, no cada paso.
      if (pct >= anunciado + 25) {
        anunciado = pct
        textoProgreso.textContent = tx(`Sent ${pct}%.`, `Enviado ${pct} %.`)
      }
    })
    x.upload.addEventListener('load', () => {
      cancelar.hidden = true
      textoProgreso.textContent = tx('Sent. The server is saving the change.', 'Enviado. El servidor está guardando el cambio.')
    })
    x.addEventListener('load', () => {
      let d = null
      try {
        d = JSON.parse(x.responseText)
      } catch {}
      if (x.status === 200 && d && typeof d.href === 'string' && d.href.startsWith('/') && !d.href.startsWith('//')) {
        hecho = true
        location.assign(d.href)
        return
      }
      termina()
      const sesion = sinSesion(x.status, d)
      if (sesion) return avisa(sesion, [], true)
      if (d && d.secret) {
        for (const ruta of d.secret) sospechosos.add(ruta)
        secretosSi = false // hay algo nuevo que mirar antes de confirmar
      }
      const texto =
        (d && d.error) ||
        (x.status === 413 ? tx('The upload is too large. Nothing was uploaded.', 'La subida es demasiado grande. No se subió nada.') : x.status === 429 ? tx('You already have several uploads running. Nothing was uploaded: wait for them to finish.', 'Ya tienes varias subidas en marcha. No se subió nada: espera a que terminen.') : x.status >= 500 ? tx(`The server failed (${x.status}) and we do not know whether it landed: check the history before uploading again. Your selection is still here.`, `El servidor falló (${x.status}) y no sabemos si entró: comprueba la historia antes de volver a subir. Tu selección sigue aquí.`) : tx(`The server answered ${x.status}. Nothing was uploaded; your selection is still here.`, `El servidor respondió ${x.status}. No se subió nada; tu selección sigue aquí.`))
      avisa(texto, (d && d.problems) || [])
      // Se vuelve a revisar contra la punta de ahora, con los mismos archivos y el mismo motivo.
      if (d && (d.problems || d.replace || d.secret)) {
        revision = null
        pinta()
        revisa()
      }
    })
    x.addEventListener('error', () => {
      termina()
      avisa(tx('The connection dropped. Check in the history whether it landed before uploading again; your selection is still here.', 'Se cortó la conexión. Comprueba en la historia si entró antes de volver a subir; tu selección sigue aquí.'))
    })
    x.addEventListener('abort', () => {
      termina()
      if (!signal.aborted) avisa(tx('You canceled the upload. Nothing was uploaded; your selection is still here.', 'Cancelaste el envío. No se subió nada; tu selección sigue aquí.'))
    })
    x.open('POST', destino)
    x.setRequestHeader('Accept', 'application/json')
    x.send(datos)
  }

  cancelar.addEventListener('click', () => xhr && xhr.abort(), { signal })
  window.addEventListener('beforeunload', (e) => !hecho && (elegidos.size || xhr) && e.preventDefault(), { signal })

  montadas.set(marca, () => {
    clearTimeout(espera)
    ac.abort()
    if (xhr) xhr.abort()
  })
}

export function desmontar(marca) {
  const limpia = montadas.get(marca)
  if (limpia) limpia()
  montadas.delete(marca)
}
