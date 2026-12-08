"""Adding and changing things, and who may (spec "Who may change what"). Who sees what is visibility.py's; the
rules here only say no (errors.Refused), the routes in things_api.py stay thin."""

from typing import Any

from sqlalchemy.orm import Session

from . import attachments, models, schemas, timeutil
from .auth import Viewer
from .errors import Forbidden, NotFound, Refused
from .visibility import can_change, can_see, sees_attachment, sees_price

PRICE_KEYS = ("price_cents", "price_public")
BIN_ON_DISPOSAL = (models.AttachmentKind.PHOTO, models.AttachmentKind.MANUAL)


def get_visible(db: Session, viewer: Viewer, thing_id: str) -> models.Thing:
    """The thing, if the viewer may see it. A hidden thing is "not found" like an absent one, never "forbidden": that
    would confirm it exists."""
    thing = db.get(models.Thing, thing_id)
    if thing is None or not can_see(viewer, thing):
        raise NotFound("thing_not_found")
    return thing


def _check_price(viewer: Viewer, changes: dict[str, Any], sees: bool, public_now: bool = False) -> None:
    """From outside never a price (spec); the switch is the parents'; and who doesn't see the price can't overwrite
    it, so a partial change by a child on a gift leaves price and who entered it as they were. `public_now`: the
    switch as stored (a new thing: off). A child sending the switch as it is changes nothing, so that is no reason
    to refuse (the page's form sends the whole thing). From outside not even that: there the answer would tell the
    stored switch, which outside answers hide (issue #3), and the page never sends it from outside."""
    if not viewer.is_parent and not viewer.outside and changes.get("price_public", public_now) == public_now:
        changes.pop("price_public", None)
    sent = [key for key in PRICE_KEYS if key in changes]
    if not sent:
        return
    if viewer.outside:
        raise Forbidden("not_from_outside")
    if "price_public" in sent and not viewer.is_parent:
        raise Forbidden("parents_only")
    if not sees:
        raise Forbidden("parents_only")


def _check_new_owner(db: Session, owner_id: int | None) -> None:
    """A thing goes to someone the hub lists (a removed person keeps what they own, but gets nothing new)."""
    owner = db.get(models.User, owner_id) if owner_id is not None else None
    if owner_id is not None and (owner is None or not owner.is_active):
        raise Refused("owner_not_found")


def _check_private(db: Session, owner_id: int | None, visibility: models.Visibility) -> None:
    if visibility != models.Visibility.ONLY_ME:
        return
    if owner_id is None:
        # Nobody would be left to see a Household thing that is only the owner's
        raise Refused("household_not_private")
    owner = db.get(models.User, owner_id)
    if owner is not None and not owner.is_active:
        # A removed person's Only me things became Parents so nothing stays invisible for ever (hub_people); setting
        # one back would hide it from everyone until the person returns
        raise Refused("owner_removed")


def _check_cover(viewer: Viewer, thing: models.Thing | None, changes: dict[str, Any]) -> None:
    """The cover is one of the thing's own photos (a picture: with a thumbnail) the viewer sees; None takes it away.
    A new thing has no attachments yet (`thing` None), so nothing can be its cover."""
    cover_id = changes.get("cover_id")
    if cover_id is None:
        return
    photo = None if thing is None else next((a for a in thing.attachments if a.id == cover_id), None)
    if (
        photo is None
        or photo.kind != models.AttachmentKind.PHOTO
        or not photo.has_thumbnail
        or not sees_attachment(viewer, thing, photo)
    ):
        raise Refused("cover_not_a_photo")


def _apply(thing: models.Thing, viewer: Viewer, changes: dict[str, Any]) -> None:
    fields = changes.pop("fields", None)
    if "price_cents" in changes:
        # Whoever entered the price always sees it (spec)
        thing.price_entered_by = viewer.id if changes["price_cents"] is not None else None
    for key, value in changes.items():
        setattr(thing, key, value)
    if fields is not None:
        thing.fields = [
            models.ThingField(position=i, label=field["label"], value=field["value"]) for i, field in enumerate(fields)
        ]


def _check_new(db: Session, viewer: Viewer, data: schemas.ThingIn, changes: dict[str, Any]) -> None:
    if not viewer.is_parent and data.owner_id != viewer.id:
        # A child adds only their own things (also Household is the parents')
        raise Forbidden("own_things_only")
    # The one who adds the thing may enter its price, a child on their own thing too
    _check_price(viewer, changes, sees=True)
    _check_new_owner(db, data.owner_id)
    _check_private(db, data.owner_id, data.visibility)
    _check_cover(viewer, None, changes)


def check_new(db: Session, viewer: Viewer, data: schemas.ThingIn) -> None:
    """The rules create() applies, without making anything: the budget's import checks all its things before it
    makes the first."""
    _check_new(db, viewer, data, data.model_dump(exclude_unset=True))


def create(db: Session, viewer: Viewer, data: schemas.ThingIn) -> models.Thing:
    changes = data.model_dump(exclude_unset=True)
    # The checks may drop a key (a child's unchanged price switch): applied as they leave it
    _check_new(db, viewer, data, changes)
    thing = models.Thing(created_by=viewer.id, visibility=data.visibility)
    _apply(thing, viewer, changes)
    db.add(thing)
    db.commit()
    db.refresh(thing)
    return thing


def update(db: Session, viewer: Viewer, thing: models.Thing, data: schemas.ThingPatch) -> models.Thing:
    """Changes only what was sent. Whether the viewer sees the price is judged on the thing before the change."""
    if not can_change(viewer, thing):
        raise Forbidden("parents_only")
    changes = data.model_dump(exclude_unset=True)
    _check_price(viewer, changes, sees=sees_price(viewer, thing), public_now=thing.price_public)
    if "owner_id" in changes and changes["owner_id"] != thing.owner_id:
        if not viewer.is_parent:
            raise Forbidden("parents_only")
        _check_new_owner(db, changes["owner_id"])
    _check_private(db, changes.get("owner_id", thing.owner_id), changes.get("visibility", thing.visibility))
    _check_cover(viewer, thing, changes)
    _apply(thing, viewer, changes)
    # Also when only the custom fields changed (other rows: the ORM wouldn't touch this one's onupdate)
    thing.updated_at = timeutil.utcnow()
    db.commit()
    db.refresh(thing)
    return thing


def delete(db: Session, viewer: Viewer, thing: models.Thing) -> None:
    """Into the bin; its files go with it (a deleted thing hides them, visibility.sees_attachment)."""
    if not can_change(viewer, thing):
        raise Forbidden("parents_only")
    thing.deleted_at = timeutil.utcnow()
    db.commit()


def dispose(db: Session, viewer: Viewer, thing: models.Thing, data: schemas.DisposeIn) -> models.Thing:
    """Gone from the household on a day; optionally its photos and manuals go to the bin (receipts stay: they are
    the proof of purchase). Undone by a PATCH with disposed_on null, which doesn't bring the files back."""
    if not can_change(viewer, thing):
        raise Forbidden("parents_only")
    thing.disposed_on = data.disposed_on
    if data.remove_manuals_and_photos:
        for attachment in thing.attachments:
            if attachment.deleted_at is None and attachment.kind in BIN_ON_DISPOSAL:
                attachments.to_bin(attachment)
    thing.updated_at = timeutil.utcnow()
    db.commit()
    db.refresh(thing)
    return thing
