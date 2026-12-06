"""The attachments' files on disk: any phone photo in, an upright JPEG of at most 1600 px without metadata (no GPS)
out, with a 320 px thumbnail; PDFs as they are. Adapted from the meal planner's photos.py.

Files live under DATA_DIR: `files/<id>` and `thumbs/<id>.jpg`, named by the attachment's id only, never by the
uploaded name. Decoding is slow and blocking: the routes call store() in a worker thread (run_in_threadpool)."""

import io
import uuid
from pathlib import Path

import pillow_heif
from PIL import Image, ImageOps, UnidentifiedImageError

from . import config
from .errors import Refused

pillow_heif.register_heif_opener()  # HEIC photos from iPhones

MAX_BYTES = 25 * 1024 * 1024
MAX_SIDE = 1600
THUMB_SIDE = 320
# A picture is decoded only up to this size (48 MP phone photos fit): a small file can unpack into a giant one
# (a decompression bomb)
MAX_PIXELS = 64_000_000
# Pillow's own guard at the same size (it warns above it and refuses at twice it): its default (89 MP) would warn
# on pictures this app takes. Only this module opens pictures
Image.MAX_IMAGE_PIXELS = MAX_PIXELS
# The pictures a phone or a scanner makes; anything else (GIF, TIFF, BMP, ...) isn't opened at all, so Pillow's less
# common decoders never see an upload
IMAGE_FORMATS = ("JPEG", "PNG", "WEBP", "HEIF")
JPEG = "image/jpeg"
PDF = "application/pdf"


def _id(attachment_id: str) -> str:
    """The id as a file name: only a uuid, so no value can point outside the folder."""
    return str(uuid.UUID(attachment_id))


def path(attachment_id: str) -> Path:
    return config.data_dir() / "files" / _id(attachment_id)


def thumb_path(attachment_id: str) -> Path:
    return config.data_dir() / "thumbs" / f"{_id(attachment_id)}.jpg"


def _jpeg(image: Image.Image, side: int, quality: int) -> bytes:
    small = image.copy()
    small.thumbnail((side, side))
    out = io.BytesIO()
    # Saved without exif=..., so nothing of the original's metadata is kept
    small.save(out, "JPEG", quality=quality)
    return out.getvalue()


def _decode(data: bytes) -> Image.Image:
    """The picture, upright, as RGB; Refused("file_unreadable") for anything that isn't a whole photo."""
    try:
        with Image.open(io.BytesIO(data), formats=IMAGE_FORMATS) as source:
            # Checked before decoding: the header tells the size
            if source.width * source.height > MAX_PIXELS:
                raise ValueError("too many pixels")
            return ImageOps.exif_transpose(source).convert("RGB")
    except (UnidentifiedImageError, OSError, ValueError, Image.DecompressionBombError, SyntaxError):
        raise Refused("file_unreadable") from None


def _write(target: Path, data: bytes) -> None:
    target.parent.mkdir(parents=True, exist_ok=True)
    # Written under another name first: a request at the same moment never gets half a file
    partial = target.with_name(f"{target.name}.{uuid.uuid4().hex}.part")
    try:
        partial.write_bytes(data)
        partial.replace(target)
    finally:
        partial.unlink(missing_ok=True)


def store(upload_bytes: bytes, content_type: str, attachment_id: str) -> tuple[str, int, bool]:
    """Keeps an upload as the attachment's file: (stored content type, size, has thumbnail). The content decides
    what a file is; the browser's `content_type` is only believed as far as the content agrees (a "PDF" must be one).
    Blocking: call it in a worker thread."""
    if upload_bytes.startswith(b"%PDF-"):
        _write(path(attachment_id), upload_bytes)
        return PDF, len(upload_bytes), False
    if content_type == PDF:
        raise Refused("file_unreadable")
    image = _decode(upload_bytes)
    photo = _jpeg(image, MAX_SIDE, quality=85)
    thumb = _jpeg(image, THUMB_SIDE, quality=80)
    try:
        _write(path(attachment_id), photo)
        _write(thumb_path(attachment_id), thumb)
    except OSError:
        remove(attachment_id)
        raise
    return JPEG, len(photo), True


def remove(attachment_id: str) -> None:
    path(attachment_id).unlink(missing_ok=True)
    thumb_path(attachment_id).unlink(missing_ok=True)
