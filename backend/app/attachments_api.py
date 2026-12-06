"""The things' files: routes only. The rules are in attachments.py, the files on disk in files.py, who sees which
attachment in visibility.py. Blocking work (database, decoding pictures) runs in a worker thread, not on the event
loop: a 48 MP photo takes a while."""

from fastapi import APIRouter, Depends, File, Form, UploadFile, status
from fastapi.concurrency import run_in_threadpool
from fastapi.responses import FileResponse
from sqlalchemy.orm import Session

from . import attachments, auth, files, models, schemas, things
from .database import get_db
from .errors import NotFound
from .http_errors import api_error

router = APIRouter(tags=["attachments"])

CHUNK = 1024 * 1024
# Private: a shared cache (a proxy) must never keep a receipt. nosniff: served as the type stored, never guessed
FILE_HEADERS = {"Cache-Control": "private", "X-Content-Type-Options": "nosniff"}


async def _read(upload: UploadFile) -> bytes:
    """The upload, read in pieces and given up on at 25 MB + 1 byte, so a bigger file is never held in memory whole.
    The body itself has already been received (spooled by the form parser); nginx's 26m is what caps the transfer."""
    chunks: list[bytes] = []
    total = 0
    while chunk := await upload.read(CHUNK):
        total += len(chunk)
        if total > files.MAX_BYTES:
            raise api_error(status.HTTP_413_CONTENT_TOO_LARGE, "file_too_large")
        chunks.append(chunk)
    return b"".join(chunks)


def _thing_for_upload(db: Session, viewer: auth.Viewer, thing_id: str, kind: models.AttachmentKind) -> models.Thing:
    thing = things.get_visible(db, viewer, thing_id)
    attachments.check_upload(viewer, thing, kind)
    return thing


@router.post(
    "/things/{thing_id}/attachments", response_model=schemas.AttachmentOut, status_code=status.HTTP_201_CREATED
)
async def add_attachment(
    thing_id: str,
    kind: models.AttachmentKind = Form(),
    file: UploadFile = File(),
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    thing = await run_in_threadpool(_thing_for_upload, db, viewer, thing_id, kind)
    data = await _read(file)
    attachment = await run_in_threadpool(
        attachments.add, db, viewer, thing, kind, file.filename, file.content_type or "", data
    )
    return schemas.attachment_out(attachment)


@router.get("/attachments/{attachment_id}")
def get_file(attachment_id: str, viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)):
    attachment = attachments.get_visible(db, viewer, attachment_id)
    path = files.path(attachment.id)
    if not path.is_file():
        raise NotFound("attachment_not_found")
    # Inline: a photo or manual opens in the browser; the shown name for "save as" (Starlette encodes it for the header)
    return FileResponse(
        path,
        media_type=attachment.content_type,
        filename=attachment.filename,
        content_disposition_type="inline",
        headers=FILE_HEADERS,
    )


@router.get("/attachments/{attachment_id}/thumbnail")
def get_thumbnail(attachment_id: str, viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)):
    attachment = attachments.get_visible(db, viewer, attachment_id)
    path = files.thumb_path(attachment.id)
    if not attachment.has_thumbnail or not path.is_file():
        raise NotFound("attachment_not_found")
    return FileResponse(path, media_type=files.JPEG, headers=FILE_HEADERS)


@router.patch("/attachments/{attachment_id}", response_model=schemas.AttachmentOut)
def change_attachment(
    attachment_id: str,
    data: schemas.AttachmentPatch,
    viewer: auth.Viewer = Depends(auth.get_viewer),
    db: Session = Depends(get_db),
):
    attachment = attachments.get_visible(db, viewer, attachment_id)
    return schemas.attachment_out(attachments.change_kind(db, viewer, attachment, data.kind))


@router.delete("/attachments/{attachment_id}", status_code=status.HTTP_204_NO_CONTENT)
def delete_attachment(
    attachment_id: str, viewer: auth.Viewer = Depends(auth.get_viewer), db: Session = Depends(get_db)
):
    attachments.delete(db, viewer, attachments.get_visible(db, viewer, attachment_id))
