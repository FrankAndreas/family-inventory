"""Who sees which thing and its price (spec "Who sees what"). Every rule about seeing lives here, once in Python (for
one thing at hand) and once in SQL (visible_things, for lists): search, attachments and the bin build on both, so
the two must say the same.

- ALL: everyone; PARENTS: the parents and the owner; ONLY_ME: the owner only (a child may hide from the parents).
- The price: parents, whoever entered it (or added the thing, while nobody entered one), or everyone who sees the
  thing when the switch `price_public` is on; never from outside (through the Cloudflare tunnel), whatever the
  switch says.
- Attachments: whoever sees the thing sees its photos, manuals and others; the receipts (RECEIPT, WARRANTY) follow
  the price's rule, except that they go to whoever uploaded them (not whoever entered the price).
- Things and attachments in the bin are seen only through the bin (bin.py)."""

from sqlalchemy import Select, or_, select, true
from sqlalchemy.orm import Session

from .auth import Viewer
from .models import Attachment, Thing, Visibility


def _sees_by_visibility(viewer: Viewer, thing: Thing) -> bool:
    if thing.visibility == Visibility.ALL:
        return True
    if thing.visibility == Visibility.PARENTS:
        return viewer.is_parent or thing.owner_id == viewer.id
    return thing.owner_id == viewer.id


def can_see(viewer: Viewer, thing: Thing) -> bool:
    return thing.deleted_at is None and _sees_by_visibility(viewer, thing)


def can_change(viewer: Viewer, thing: Thing) -> bool:
    """Parents change everything they see; a child their own things, also those a parent added for them."""
    return can_see(viewer, thing) and (viewer.is_parent or thing.owner_id == viewer.id)


def sees_price(viewer: Viewer, thing: Thing) -> bool:
    """Also whoever added the thing while nobody else entered its price: a child can add the price of their own
    thing later, and clearing it doesn't lock them out; a parent's price (a gift) stays hidden."""
    own_price = thing.price_entered_by == viewer.id or (
        thing.created_by == viewer.id and thing.price_entered_by is None
    )
    return not viewer.outside and can_see(viewer, thing) and (viewer.is_parent or thing.price_public or own_price)


def sees_receipt(viewer: Viewer, thing: Thing, attachment: Attachment) -> bool:
    """The receipts' rule apart from deletion, so the bin can ask whether someone could see one if it weren't in
    it."""
    return not viewer.outside and (viewer.is_parent or thing.price_public or attachment.uploaded_by == viewer.id)


def sees_attachment(viewer: Viewer, thing: Thing, attachment: Attachment) -> bool:
    """Seeing the thing is not enough for a receipt: parents, whoever uploaded it, or the family with the switch on;
    never from outside, whatever the switch says (spec)."""
    if attachment.thing_id != thing.id or attachment.deleted_at is not None or not can_see(viewer, thing):
        return False
    if not attachment.is_receipt:
        return True
    return sees_receipt(viewer, thing, attachment)


def visible_things(db: Session, viewer: Viewer, deleted: bool = False) -> Select:
    """can_see as a query: every list, count and search starts here, so nothing hidden is ever loaded. `deleted`: the
    bin's things instead of the others, under the same rules. `db` isn't needed yet; it is in the signature so the
    callers stay as they are when a rule needs a lookup."""
    own = Thing.owner_id == viewer.id
    rule = or_(
        Thing.visibility == Visibility.ALL,
        (Thing.visibility == Visibility.PARENTS) & (true() if viewer.is_parent else own),
        (Thing.visibility == Visibility.ONLY_ME) & own,
    )
    in_bin = Thing.deleted_at.is_not(None) if deleted else Thing.deleted_at.is_(None)
    return select(Thing).where(in_bin, rule)
