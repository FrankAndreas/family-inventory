"""The budget's questions to the inventory, and new things from the budget: routes only; the rules are in
budget_links.py and budget_import.py."""

from fastapi import APIRouter, Depends, Request, status
from sqlalchemy.orm import Session

from . import auth, budget_import, budget_links, schemas, things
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
    return schemas.BudgetLinksOut(
        visible=[schemas.BudgetLinkThing(id=t.id, name=t.name) for t in visible], hidden=hidden
    )


def _token(request: Request, viewer: auth.Viewer) -> str:
    """The person's own hub token, for the budget: never a call to it for a request from outside."""
    if viewer.outside:
        raise Forbidden("not_from_outside")
    token, _ = auth.request_token(request)
    if not token:
        raise api_error(status.HTTP_401_UNAUTHORIZED, "not_logged_in")
    return token


@router.get("/budget/transactions/{transaction_id}", response_model=schemas.BudgetPreview)
def preview_transaction(
    transaction_id: str,
    request: Request,
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    return budget_import.preview(db, viewer, _token(request, viewer), "transaction", transaction_id)


@router.get("/budget/assets/{asset_id}", response_model=schemas.BudgetPreview)
def preview_asset(
    asset_id: str,
    request: Request,
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    return budget_import.preview(db, viewer, _token(request, viewer), "asset", asset_id)


@router.post("/budget/things", response_model=schemas.BudgetThingsOut, status_code=status.HTTP_201_CREATED)
def things_from_budget(
    data: schemas.BudgetThingsIn,
    request: Request,
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    made = budget_import.create(db, viewer, _token(request, viewer), data)
    return schemas.BudgetThingsOut(things=[schemas.thing_out(viewer, thing) for thing in made])


@router.get("/things/{thing_id}/budget-link", response_model=schemas.BudgetLinkOut)
def budget_link(
    thing_id: str,
    request: Request,
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    thing = things.get_visible(db, viewer, thing_id)
    return schemas.BudgetLinkOut(url=budget_links.link_back(viewer, thing, _token(request, viewer)))
