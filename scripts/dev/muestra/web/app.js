// Interfaz mínima de la calculadora: lee la expresión, la manda a /evaluar y pinta el historial.
const entrada = document.querySelector("#expresion");
const lista = document.querySelector("#historial");

async function evaluar(expresion) {
  const resp = await fetch("/evaluar", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ expresion }),
  });
  if (!resp.ok) {
    throw new Error(await resp.text());
  }
  return resp.json();
}

function pintar(operacion) {
  const li = document.createElement("li");
  li.textContent = `${operacion.expresion} = ${operacion.resultado}`;
  lista.prepend(li);
  while (lista.children.length > 20) {
    lista.lastElementChild.remove();
  }
}

entrada?.addEventListener("keydown", async (ev) => {
  if (ev.key !== "Enter") return;
  try {
    const operacion = await evaluar(entrada.value);
    pintar(operacion);
    entrada.value = "";
  } catch (err) {
    entrada.setCustomValidity(err.message);
    entrada.reportValidity();
  }
});

export { evaluar, pintar };
