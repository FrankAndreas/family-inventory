"""Which things a booking of the budget became (the budget asks when it shows a booking). Rules only; the route is in
budget_api.py."""

from sqlalchemy import Select, or_, select
from sqlalchemy.orm import Session

from . import visibility
from .auth import Viewer
from .models import Thing


def linked_to(query: Select, transaction: str | None, asset: str | None) -> Select:
    """Only things bought with this booking or this investment (one purchase can be both, so OR)."""
    matches = []
    if transaction:
        matches.append(Thing.budget_transaction_id == transaction)
    if asset:
        matches.append(Thing.budget_asset_id == asset)
    return query.where(or_(*matches))


def lookup(db: Session, viewer: Viewer, transaction: str | None, asset: str | None) -> tuple[list[Thing], int]:
    """The things the viewer sees, and how many more exist. The bin doesn't count; disposed things do."""
    query = linked_to(select(Thing).where(Thing.deleted_at.is_(None)), transaction, asset)
    found = list(db.scalars(query).all())
    shown = [t for t in found if visibility.can_see(viewer, t)]
    shown.sort(key=lambda t: (t.name.casefold(), t.id))
    return shown, len(found) - len(shown)


def is_linked(thing: Thing, transaction: str | None, asset: str | None) -> bool:
    """linked_to for one thing at hand (the list is filtered in Python, after the visibility rule)."""
    return bool(
        (transaction and thing.budget_transaction_id == transaction) or (asset and thing.budget_asset_id == asset)
    )
