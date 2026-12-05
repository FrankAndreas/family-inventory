"""Attaching files to things and changing their kind, and who may (spec "Who sees what", "Who may change what").
The routes are in attachments_api.py, the files on disk in files.py, who sees which attachment in visibility.py. The
functions here are blocking (database, decoding): the routes call them in a worker thread."""

import uuid

from sqlalchemy.orm import Session

from . import files, models, timeutil
from .auth import Viewer
from .errors import Forbidden, NotFound
from .visibility import can_change, sees_attachment

# Shown when the browser sends no usable name
DEFAULT_NAME = "datei"
MAX_NAME = 200


def _check_change(viewer: Viewer, thing: models.Thing, kind: models.AttachmentKind) -> None:
    if not can_change(viewer, thing):
        raise Forbidden("parents_only")
    if viewer.outside and kind in models.RECEIPT_KINDS:
        # Receipts never come or go through the tunnel (spec): one sent from outside couldn't be seen there anyway
        raise Forbidden("not_from_outside")


def check_upload(viewer: Viewer, thing: models.Thing, kind: models.AttachmentKind) -> None:
    """Before the upload is read: who may not attach this doesn't get to send 25 MB first."""
    _check_change(viewer, thing, kind)


def shown_name(filename: str | None, content_type: str) -> str:
    """The uploaded name, only for showing and as the download's name: no folders (a browser on Windows may send
    them), no control characters (they would break the Content-Disposition header), and ".jpg" for a picture, which
    is stored as a JPEG whatever it was (a .heic file would otherwise download under the wrong type)."""
    name = (filename or "").replace("\\", "/").rsplit("/", 1)[-1]
    name = "".join(ch for ch in name if ch.isprintable()).strip()
    if name.strip(".") == "":
        name = DEFAULT_NAME
    stem, dot, suffix = name.rpartition(".")
    if not dot or not stem:
        # No extension: ".bashrc" is a name, not an extension
        stem, suffix = name, ""
    if content_type == files.JPEG and suffix.lower() not in ("jpg", "jpeg"):
        suffix = "jpg"
    suffix = f".{suffix}" if suffix else ""
    return (stem[: max(0, MAX_NAME - len(suffix))] + suffix)[:MAX_NAME]


def add(
    db: Session,
    viewer: Viewer,
    thing: models.Thing,
    kind: models.AttachmentKind,
    filename: str | None,
    content_type: str,
    data: bytes,
) -> models.Attachment:
    attachment_id = str(uuid.uuid4())
    stored_type, size, has_thumbnail = files.store(data, content_type, attachment_id)
    attachment = models.Attachment(
        id=attachment_id,
        thing_id=thing.id,
        kind=kind,
        filename=shown_name(filename, stored_type),
        content_type=stored_type,
        size=size,
        has_thumbnail=has_thumbnail,
        uploaded_by=viewer.id,
    )
    db.add(attachment)
    try:
        db.commit()
    except Exception:
        # No row, no file: nothing could ever serve or remove it
        db.rollback()
        files.remove(attachment_id)
        raise
    db.refresh(attachment)
    return attachment


def get_visible(db: Session, viewer: Viewer, attachment_id: str) -> models.Attachment:
    """The attachment, if the viewer may see it. Every refusal to read is "not found", never "forbidden": that would
    confirm a hidden thing or receipt exists (Review Focus 1, 2)."""
    attachment = db.get(models.Attachment, attachment_id)
    if attachment is None or not sees_attachment(viewer, attachment.thing, attachment):
        raise NotFound("attachment_not_found")
    return attachment


def _check_receipt_alterable(viewer: Viewer, attachment: models.Attachment) -> None:
    """A receipt a child sees only through the switch isn't theirs to alter: parents, or whoever uploaded it."""
    if attachment.is_receipt and not (viewer.is_parent or attachment.uploaded_by == viewer.id):
        raise Forbidden("parents_only")


def to_bin(attachment: models.Attachment) -> None:
    """Puts the file in the bin (not committed). The cover is always a photo that is there (things._check_cover), so
    a binned one stops being it, and restoring it doesn't bring that back."""
    attachment.deleted_at = timeutil.utcnow()
    thing = attachment.thing
    if thing.cover_id == attachment.id:
        thing.cover_id = None


def delete(db: Session, viewer: Viewer, attachment: models.Attachment) -> None:
    """Into the bin, for those who may change the thing. The route has checked that the viewer sees the attachment."""
    if not can_change(viewer, attachment.thing):
        raise Forbidden("parents_only")
    _check_receipt_alterable(viewer, attachment)
    to_bin(attachment)
    db.commit()


def change_kind(
    db: Session, viewer: Viewer, attachment: models.Attachment, kind: models.AttachmentKind
) -> models.Attachment:
    thing = attachment.thing
    _check_change(viewer, thing, kind)
    if attachment.is_receipt and kind not in models.RECEIPT_KINDS:
        if viewer.outside:
            # Can't happen (a receipt isn't visible from outside, get_visible says 404); kept so no future route
            # can turn a receipt into an ordinary file through the tunnel
            raise Forbidden("not_from_outside")
        # A child who sees a parent's receipt only through the switch must not make it an ordinary file: it would
        # stay visible to them after the switch goes off, and be served from outside
        _check_receipt_alterable(viewer, attachment)
    attachment.kind = kind
    if kind != models.AttachmentKind.PHOTO and thing.cover_id == attachment.id:
        # The cover is always one of the thing's photos (things._check_cover)
        thing.cover_id = None
    db.commit()
    db.refresh(attachment)
    return attachment
