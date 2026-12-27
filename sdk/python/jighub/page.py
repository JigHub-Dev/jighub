"""Paginación por cursor y rutas con parámetros."""

from __future__ import annotations

import re
from dataclasses import dataclass, field
from typing import Any, Callable, Dict, Generic, Iterator, List, Mapping, Optional, TypeVar
from urllib.parse import quote

Item = TypeVar("Item")


@dataclass
class Page(Generic[Item]):
    """Una página de una lista: ``{"data": [...], "next_cursor": "…" | null}``."""

    data: List[Item]
    next_cursor: Optional[str] = None
    extra: Dict[str, Any] = field(default_factory=dict)
    """Lo que algunas listas añaden (por ejemplo ``truncated``: está recortada)."""


def page_of(raw: Mapping[str, Any]) -> Page[Any]:
    extra = {k: v for k, v in raw.items() if k not in ("data", "next_cursor")}
    return Page(raw.get("data") or [], raw.get("next_cursor"), extra)


def paginate(cursor: Optional[str], fetch: Callable[[Optional[str]], Page[Item]]) -> Iterator[Item]:
    """Recorre todas las páginas de una lista.

    Termina cuando no hay cursor siguiente, o cuando llega una página vacía con el mismo cursor que se mandó: así acaba el
    listado de eventos, que siempre trae cursor (es desde donde seguir sondeando).
    """
    while True:
        page = fetch(cursor)
        yield from page.data
        following = page.next_cursor
        if not following or (not page.data and following == cursor):
            return
        cursor = following


def follow(cursor: Optional[str], fetch: Callable[[Optional[str]], Any], field: str = "next") -> Iterator[Any]:
    """Repite una llamada mientras la respuesta diga en ``field`` desde dónde seguir.

    Da cada respuesta entera: en las búsquedas, además de los resultados, cada una dice qué se quedó sin mirar.
    """
    while True:
        result = fetch(cursor)
        yield result
        following = result.get(field)
        if not following or following == cursor:
            return
        cursor = following


def expand_path(template: str, values: Mapping[str, Any]) -> str:
    """Rellena ``{nombre}`` de una ruta con los valores dados, escapados."""

    def fill(match: "re.Match[str]") -> str:
        name = match.group(1)
        value = values.get(name)
        text = "" if value is None else str(value)
        # "." y ".." cambiarían de ruta si alguien en medio la normaliza.
        if text in ("", ".", ".."):
            raise ValueError(f'jighub: falta el parámetro de ruta "{name}"')
        return quote(text, safe="")

    return re.sub(r"\{([^}]+)\}", fill, template)
