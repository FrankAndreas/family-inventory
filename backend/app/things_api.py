"""The things: routes only; the rules are in things.py and visibility.py, what goes out in schemas.thing_out."""

from fastapi import APIRouter, Depends, status
from sqlalchemy.orm import Session

from . import auth, schemas, things
from .database import get_db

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
