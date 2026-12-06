"""The things: routes only; the rules are in things.py, visibility.py and search.py, what goes out in schemas."""

from typing import Literal

from fastapi import APIRouter, Depends, status
from sqlalchemy.orm import Session

from . import auth, bin as bin_rules, budget_links, schemas, search, things, timeutil, visibility
from .database import get_db
from .errors import Forbidden

router = APIRouter(tags=["things"])


@router.post("/things", response_model=schemas.ThingOut, status_code=status.HTTP_201_CREATED)
def create_thing(
    data: schemas.ThingIn, viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)
):
    return schemas.thing_out(viewer, things.create(db, viewer, data))


@router.get("/things/{thing_id}", response_model=schemas.ThingOut)
def get_thing(thing_id: str, viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)):
    return schemas.thing_out(viewer, things.get_visible(db, viewer, thing_id))


@router.patch("/things/{thing_id}", response_model=schemas.ThingOut)
def update_thing(
    thing_id: str,
    data: schemas.ThingPatch,
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    thing = things.get_visible(db, viewer, thing_id)
    return schemas.thing_out(viewer, things.update(db, viewer, thing, data))


@router.delete("/things/{thing_id}", status_code=status.HTTP_204_NO_CONTENT)
def delete_thing(thing_id: str, viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)):
    things.delete(db, viewer, things.get_visible(db, viewer, thing_id))


@router.post("/things/{thing_id}/dispose", response_model=schemas.ThingOut)
def dispose_thing(
    thing_id: str,
    data: schemas.DisposeIn,
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    thing = things.get_visible(db, viewer, thing_id)
    return schemas.thing_out(viewer, things.dispose(db, viewer, thing, data))


def _visible(db: Session, viewer: auth.Viewer) -> list:
    # Filtering in Python: a family has hundreds of things, not millions
    return list(db.scalars(visibility.visible_things(db, viewer)).all())


@router.get("/things", response_model=list[schemas.ThingSummary])
def list_things(
    q: str = "",
    owner: str | None = None,
    warranty: Literal["running"] | None = None,
    budget_transaction: str | None = None,
    budget_asset: str | None = None,
    disposed: Literal["false", "true", "all"] = "false",
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    found = _visible(db, viewer)
    if disposed != "all":
        found = [t for t in found if (t.disposed_on is not None) == (disposed == "true")]
    if owner == "household":
        found = [t for t in found if t.owner_id is None]
    elif owner is not None:
        found = [t for t in found if str(t.owner_id) == owner]
    if warranty:
        today = timeutil.today()
        found = [t for t in found if search.warranty_running(t, today)]
    if budget_transaction or budget_asset:
        if viewer.outside:
            raise Forbidden("not_from_outside")
        found = [t for t in found if budget_links.is_linked(t, budget_transaction, budget_asset)]
    found = [t for t in found if search.matches(t, q)]
    found.sort(key=lambda t: (search.fold(t.name), t.name))
    return [schemas.thing_summary(t) for t in found]


@router.get("/home", response_model=schemas.HomeOut)
def home(viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)):
    # The bin's purge has no scheduler (NAS): the start page is opened often enough
    bin_rules.purge_if_due(db, timeutil.utcnow())
    found = _visible(db, viewer)
    # The id settles things added in the same moment, so the list doesn't change between two visits
    current = (t for t in found if t.disposed_on is None)
    recent = sorted(current, key=lambda t: (t.created_at, t.id), reverse=True)[:6]
    return schemas.HomeOut(
        ending_soon=[schemas.thing_summary(t) for t in search.ending_soon(found, timeutil.today())],
        recent=[schemas.thing_summary(t) for t in recent],
    )
