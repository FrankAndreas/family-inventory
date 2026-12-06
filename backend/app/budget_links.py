"""Which things a booking of the budget became (the budget asks when it shows a booking). Rules only; the route is in
budget_api.py."""

from sqlalchemy import Select, or_, select
from sqlalchemy.orm import Session

from . import budget, visibility
from .auth import Viewer
from .errors import Forbidden, NotFound, Refused
from .models import Thing


class BudgetUnavailable(Refused):
    """The budget doesn't answer: the person can try again later."""

    status = 503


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


def link_back(viewer: Viewer, thing: Thing, token: str) -> str:
    """The thing's booking in the budget, for parents at home: the budget confirms it with the viewer's own token, so a
    link is never shown for something they can't open there. Everything else is "not found"."""
    if viewer.outside:
        raise Forbidden("not_from_outside")
    if not viewer.is_parent or not budget.client.configured():
        raise NotFound("budget_not_found")
    base = budget.client.public_url()
    # The booking first; if the budget refuses it, the investment may still be one the person can open
    candidates = [
        (thing.budget_transaction_id, budget.client.transaction, "?booking="),
        (thing.budget_asset_id, budget.client.asset, "?asset="),
    ]
    for budget_id, check, query in candidates:
        if not budget_id:
            continue
        try:
            check(token, budget_id)
        except budget.BudgetRefused:
            continue
        except budget.BudgetUnavailable:
            raise BudgetUnavailable("budget_unavailable") from None
        return f"{base}/{query}{budget_id}"
    raise NotFound("budget_not_found")
