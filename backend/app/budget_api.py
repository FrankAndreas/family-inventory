"""The budget's questions to the inventory: routes only; the rules are in budget_links.py."""

from fastapi import APIRouter, Depends
from sqlalchemy.orm import Session

from . import auth, budget_links, schemas
from .database import get_db
from .errors import Forbidden
from .http_errors import api_error

router = APIRouter(tags=["budget"])


@router.get("/budget-links", response_model=schemas.BudgetLinksOut)
def budget_links_of(
    transaction: str | None = None,
    asset: str | None = None,
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    if viewer.outside:
        raise Forbidden("not_from_outside")
    if not transaction and not asset:
        raise api_error(422, "booking_required")
    visible, hidden = budget_links.lookup(db, viewer, transaction, asset)
    return schemas.BudgetLinksOut(visible=[schemas.BudgetLinkThing(id=t.id, name=t.name) for t in visible], hidden=hidden)
