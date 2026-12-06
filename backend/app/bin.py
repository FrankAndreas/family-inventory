"""The bin: what was deleted stays 30 days, comes back on request, and is then removed for good (spec). Who sees what
in it follows the live rules: only what the viewer could see and change if it weren't deleted, so the bin is no way
round the hidden things or the receipts. The routes are in bin_api.py. Blocking (database, files): the routes are
plain `def`, FastAPI runs them in a worker thread."""

import logging
from datetime import datetime, timedelta

from sqlalchemy import select
from sqlalchemy.orm import Session

from . import files, models, timeutil
from .auth import Viewer
from .errors import Conflict, NotFound
from .visibility import can_change, can_see, sees_receipt, visible_things

logger = logging.getLogger(__name__)

RETENTION = timedelta(days=30)
PURGE_EVERY = timedelta(hours=1)

# When the purge last ran in this process; None: not yet. There is no scheduler on the NAS, so the start page's
# request does it, at most once an hour (purge_if_due). Tests reset it.
last_purge: datetime | None = None


def purge_on(deleted_at: datetime) -> datetime:
    return deleted_at + RETENTION


def _changes(viewer: Viewer, thing: models.Thing) -> bool:
    """can_change as it would be if the thing weren't deleted (can_see refuses deleted ones); `thing` has been
    through visible_things, so the viewer sees it by the visibility rules."""
    return viewer.is_parent or thing.owner_id == viewer.id


def _could_see(viewer: Viewer, thing: models.Thing, attachment: models.Attachment) -> bool:
    return not attachment.is_receipt or sees_receipt(viewer, thing, attachment)


def things(db: Session, viewer: Viewer) -> list[models.Thing]:
    found = db.scalars(visible_things(db, viewer, deleted=True)).all()
    return sorted((t for t in found if _changes(viewer, t)), key=lambda t: t.deleted_at, reverse=True)


def attachments(db: Session, viewer: Viewer) -> list[models.Attachment]:
    """Binned files of things that are not themselves in the bin: those come back with their thing."""
    found = [
        a
        for t in db.scalars(visible_things(db, viewer))
        if can_change(viewer, t)
        for a in t.attachments
        if a.deleted_at is not None and _could_see(viewer, t, a)
    ]
    return sorted(found, key=lambda a: a.deleted_at, reverse=True)


def _binned_thing(db: Session, viewer: Viewer, thing_id: str) -> models.Thing:
    thing = db.scalars(visible_things(db, viewer, deleted=True).where(models.Thing.id == thing_id)).first()
    if thing is None or not _changes(viewer, thing):
        raise NotFound("thing_not_found")
    return thing


def restore_thing(db: Session, viewer: Viewer, thing_id: str) -> models.Thing:
    thing = _binned_thing(db, viewer, thing_id)
    thing.deleted_at = None
    db.commit()
    db.refresh(thing)
    return thing


def restore_attachment(db: Session, viewer: Viewer, attachment_id: str) -> models.Attachment:
    attachment = db.get(models.Attachment, attachment_id)
    if attachment is None or attachment.deleted_at is None:
        raise NotFound("attachment_not_found")
    thing = attachment.thing
    if thing.deleted_at is not None:
        # Hidden things stay "not found"; only who could restore the thing is told it is in the bin
        _binned_thing(db, viewer, thing.id)
        raise Conflict("thing_in_bin")
    if not can_change(viewer, thing) or not _could_see(viewer, thing, attachment):
        raise NotFound("attachment_not_found")
    attachment.deleted_at = None
    db.commit()
    db.refresh(attachment)
    return attachment


def purge(db: Session, now: datetime) -> int:
    """Removes what went into the bin more than 30 days before `now`, rows and files (the rows of a thing's
    attachments go with it by cascade, their files don't). Returns how many things and attachments went."""
    cutoff = now - RETENTION
    old_things = db.scalars(select(models.Thing).where(models.Thing.deleted_at < cutoff)).all()
    old_files = db.scalars(
        select(models.Attachment).where(
            models.Attachment.deleted_at < cutoff,
            models.Attachment.thing_id.not_in([t.id for t in old_things]),
        )
    ).all()
    gone = [a.id for t in old_things for a in t.attachments] + [a.id for a in old_files]
    for row in [*old_things, *old_files]:
        db.delete(row)
    db.commit()
    # After the commit: a file without a row is harmless leftover, a row without its file would be a broken link
    for attachment_id in gone:
        try:
            files.remove(attachment_id)
        except OSError:
            # The rows are gone for good already: one stuck file (permissions, busy) must not keep the others
            logger.warning("Purge: file of attachment %s could not be removed", attachment_id, exc_info=True)
    return len(old_things) + len(gone)


def purge_if_due(db: Session, now: datetime) -> None:
    global last_purge
    if last_purge is not None and now - last_purge < PURGE_EVERY:
        return
    last_purge = now
    try:
        purge(db, now)
    except Exception:
        # Housekeeping never takes down the start or the start page; the next hour tries again
        db.rollback()
        logger.exception("Purge of the bin failed")
