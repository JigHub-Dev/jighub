"""Ejemplo: un agente toma el siguiente issue de la cola y propone el cambio.

``solve`` es tu agente: recibe el encargo y una función para leer archivos de texto, y devuelve ``{ruta: contenido nuevo}``
(vacío si no supo resolverlo)::

    client = Client(os.environ["JIGHUB_URL"], os.environ["JIGHUB_TOKEN"])  # el token del agente
    propose_next_issue(client, "acme", "web", solve)
"""

import sys
from pathlib import Path
from typing import Callable, Dict, Optional

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from jighub import Client, types  # noqa: E402

Solve = Callable[[str, Callable[[str], str]], Dict[str, str]]


def propose_next_issue(client: Client, org: str, project: str, solve: Solve) -> Optional[types.Prop]:
    """Devuelve la propuesta, o None si no había nada que tomar o ``solve`` no propuso cambios.

    El issue sigue tomado 2 horas: si la propuesta tarda en entrar, renuévalo (``client.issues.renew_queued``) o volverá a
    repartirse.
    """
    taken = client.issues.take_next(org, project, {})
    if not taken["taken"]:
        return None
    number = str(taken["number"])

    def release(reason: str) -> None:
        tried = "Leer el encargo y proponer un cambio."
        client.issues.release_queued(org, project, number, {"tried": tried, "reason": reason})

    try:
        # Todo se lee del mismo @N, que es también la base de la propuesta.
        tip = client.projects.trunk(org, project)["tip"]

        def read(path: str) -> str:
            return client.code.file(org, project, path=path, ref=str(tip))["content"]

        changed = solve(taken.get("brief", ""), read)
        if not changed:
            release("El agente no supo resolverlo.")
            return None
        proposal = client.proposals.create(
            org,
            project,
            {
                "title": taken.get("title") or f"Issue #{number}",
                "body": f"fixes #{number}",  # al unirla, quien revisa puede cerrar el issue
                "base_tx": tip,
                "files": [{"path": path, "content": content} for path, content in changed.items()],
                "patch": "",
                "note": "",
                "draft": False,
            },
        )
    except Exception as error:
        # Solo el tipo: el texto de una excepción puede llevar datos que no deben quedar en el issue.
        release(f"Falló al resolverlo o proponerlo ({type(error).__name__}).")
        raise
    client.issues.create_comment(org, project, number, {"body": f"Propuse el cambio: {proposal['url']}"})
    return proposal
