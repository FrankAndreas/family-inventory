"""The bin: routes only; the rules are in bin.py, what goes out in schemas."""

from fastapi import APIRouter, Depends
from sqlalchemy.orm import Session

from . import auth, bin as bin_rules, schemas
from .database import get_db

router = APIRouter(tags=["bin"])


@router.get("/bin", response_model=schemas.BinOut)
def list_bin(viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)):
    return schemas.bin_out(bin_rules.things(db, viewer), bin_rules.attachments(db, viewer))


@router.post("/bin/things/{thing_id}/restore", response_model=schemas.ThingOut)
def restore_thing(thing_id: str, viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)):
    return schemas.thing_out(viewer, bin_rules.restore_thing(db, viewer, thing_id))


@router.post("/bin/attachments/{attachment_id}/restore", response_model=schemas.AttachmentOut)
def restore_attachment(
    attachment_id: str, viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)
):
    return schemas.attachment_out(bin_rules.restore_attachment(db, viewer, attachment_id))
