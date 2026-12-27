// En un archivo largo cada trozo sin pintar llega como un solo bloque (vbase.TrozoLlano): <pre> con el texto, data-a y data-n con
// la primera y la última línea, y <b> para los números. Aquí se vuelve filas solo cuando alguien las necesita. Lo lleva tramos.js, que solo se
// descarga en los archivos largos; lo demás lo pide por window.jighub, sin traerse este código a la página.

const textos = (t) => t.querySelector(':scope>pre').textContent.split('\n').slice(0, -1)

export const abre = (t) => {
  if (!t.classList.contains('llano')) return
  // Lo que ya estaba escapado se vuelve a poner tal cual, con las marcas de caracteres ocultos.
  const lineas = t.querySelector(':scope>pre').innerHTML.split('\n').slice(0, -1)
  let n = +t.dataset.a
  t.innerHTML = lineas.map((l) => `<div id="L${n}" class="f llana" data-n="${n++}">${l}</div>`).join('')
  t.classList.remove('llano')
  // Los bloques plegables que plegado.js ya calculó.
  for (const [k, fin] of t.jhFines || []) t.children[k].dataset.fin = fin
}

// numera escribe la columna de números de los bloques que llegaron sin ella.
export const numera = () => {
  for (const b of document.querySelectorAll('.llano > b:empty')) {
    const { a, n } = b.parentElement.dataset
    b.textContent = Array.from({ length: n - a + 1 }, (_, i) => +a + i).join('\n')
  }
}

export const abreTodo = () => {
  for (const t of document.querySelectorAll('.llano')) abre(t)
}

// filaDe es la fila de la línea n; si está en un bloque, lo abre.
export const filaDe = (n) => {
  const esFila = () => {
    const f = document.getElementById('L' + n)
    return f?.classList.contains('f') ? f : null
  }
  const ya = esFila()
  if (ya) return ya
  const t = [...document.querySelectorAll('.codigo .llano')].find((x) => +x.dataset.n >= n)
  if (!t) return null
  abre(t)
  return esFila()
}

// lineas son las de un bloque sin abrirlo, como las quiere plegado.js; pon apunta dónde acaba lo que abre una.
export const lineas = (t) => {
  const fines = (t.jhFines ||= new Map())
  return textos(t).map((texto, k) => ({
    n: +t.dataset.a + k,
    l: { texto, pintado: '', arranca: false, comentario: false },
    pon: (fin) => fines.set(k, fin),
  }))
}
