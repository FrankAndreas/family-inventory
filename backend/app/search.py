"""Finding things: the words of a search and the warranties that end soon. Plain functions over loaded things; the
routes (things_api) start from visibility.visible_things, so nothing hidden gets here."""

import unicodedata
from datetime import date, timedelta

from .models import Thing

ENDING_SOON_DAYS = 60


def fold(text: str) -> str:
    """Accent- and case-insensitive form: "KÜHLschrank" and "kuhlschrank" are the same."""
    decomposed = unicodedata.normalize("NFKD", text)
    return "".join(c for c in decomposed if not unicodedata.combining(c)).casefold()


def _haystack(thing: Thing) -> str:
    parts = [thing.name, thing.manufacturer, thing.model, thing.location, thing.notes]
    parts += [f.value for f in thing.fields]
    return fold(" ".join(p for p in parts if p))


def matches(thing: Thing, query: str) -> bool:
    """Every word of the query occurs somewhere in the thing's texts (an empty query matches everything)."""
    text = _haystack(thing)
    return all(word in text for word in fold(query).split())


def ending_soon(things, today: date) -> list[Thing]:
    """Not disposed, warranty ends today or within 60 days; the soonest first."""
    last = today + timedelta(days=ENDING_SOON_DAYS)
    soon = [t for t in things if t.disposed_on is None and t.warranty_until and today <= t.warranty_until <= last]
    return sorted(soon, key=lambda t: t.warranty_until)


def warranty_running(thing: Thing, today: date) -> bool:
    return thing.warranty_until is not None and thing.warranty_until >= today
