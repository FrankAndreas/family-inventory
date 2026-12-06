from datetime import date, datetime
from typing import Annotated, Literal

from pydantic import BaseModel, ConfigDict, Field, StringConstraints

from . import bin as bin_rules, visibility
from .auth import Viewer
from .models import Attachment, AttachmentKind, Thing, UserRole, Visibility

Language = Literal["de", "en"]


class MeOut(BaseModel):
    id: int
    name: str
    role: UserRole
    # The language the person sees: their own choice in the hub, or the default language
    language: Language
    # The person's look from the family hub (family-hub-theme); the page shows the default for one it doesn't know
    theme: str
    # Through the Cloudflare tunnel: no prices, receipts or budget links (spec); the page hides them too
    outside: bool


class PersonOut(BaseModel):
    """What the owner picker needs of a person."""

    id: int
    name: str
    role: UserRole


class ConfigOut(BaseModel):
    hub_public_url: str
    logout_url: str
    default_language: Language


# A name must say something; the other texts may be left empty (None)
Name = Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=200)]
ShortText = Annotated[str, StringConstraints(max_length=200)]


class FieldIn(BaseModel):
    """A custom field ("Seriennummer": "SN-0042")."""

    label: Annotated[str, StringConstraints(strip_whitespace=True, min_length=1, max_length=60)]
    value: Annotated[str, StringConstraints(max_length=500)]


class ThingPatch(BaseModel):
    """A change: only the keys sent change (things.update reads model_dump(exclude_unset=True)). `fields`, when sent,
    replaces the whole list."""

    model_config = ConfigDict(extra="forbid")

    # Optional to send, but never null: no "| None"
    name: Name = None  # type: ignore[assignment]
    manufacturer: ShortText | None = None
    model: ShortText | None = None
    shop: ShortText | None = None
    location: ShortText | None = None
    notes: Annotated[str, StringConstraints(max_length=10_000)] | None = None
    owner_id: int | None = None
    visibility: Visibility = Visibility.ALL
    purchase_date: date | None = None
    price_cents: Annotated[int, Field(ge=0)] | None = None
    price_public: bool = False
    warranty_until: date | None = None
    disposed_on: date | None = None
    # One of the thing's photos (things._check_cover); None: no picture
    cover_id: str | None = None
    fields: Annotated[list[FieldIn], Field(max_length=50)] = []


class DisposeIn(BaseModel):
    model_config = ConfigDict(extra="forbid")

    disposed_on: date
    remove_manuals_and_photos: bool = False


class ThingIn(ThingPatch):
    """A new thing: a name; everything else may be left out (then Household, visible to all)."""

    name: Name


class FieldOut(BaseModel):
    label: str
    value: str


class AttachmentOut(BaseModel):
    id: str
    kind: AttachmentKind
    # The uploaded name, only shown; the file is fetched by the id
    filename: str
    content_type: str
    size: int
    has_thumbnail: bool
    uploaded_by: int
    created_at: datetime


class AttachmentPatch(BaseModel):
    model_config = ConfigDict(extra="forbid")

    kind: AttachmentKind


def attachment_out(attachment: Attachment) -> AttachmentOut:
    return AttachmentOut(
        id=attachment.id,
        kind=attachment.kind,
        filename=attachment.filename,
        content_type=attachment.content_type,
        size=attachment.size,
        has_thumbnail=attachment.has_thumbnail,
        uploaded_by=attachment.uploaded_by,
        created_at=attachment.created_at,
    )


class ThingOut(BaseModel):
    id: str
    name: str
    manufacturer: str | None
    model: str | None
    shop: str | None
    location: str | None
    notes: str | None
    owner_id: int | None
    owner_name: str | None
    # The owner is no longer in the hub: the page shows "(entfernt)"
    owner_removed: bool
    visibility: Visibility
    purchase_date: date | None
    # None, None, False when price_hidden: left out of the answer, not just hidden in the page
    price_cents: int | None
    price_entered_by: int | None
    price_public: bool
    price_hidden: bool
    warranty_until: date | None
    disposed_on: date | None
    cover_id: str | None
    created_by: int
    created_at: datetime
    updated_at: datetime
    fields: list[FieldOut]
    # Only those the viewer sees (visibility.sees_attachment): a receipt left out isn't in the answer at all
    attachments: list[AttachmentOut]
    # How many receipts were left out, so the page can say "1 Beleg nur für Eltern"; from outside always 0, receipts
    # don't exist there
    receipts_hidden: int
    # Bought with a booking of the budget, and the viewer is at home (outside: never a budget link)
    budget_linked: bool


def thing_out(viewer: Viewer, thing: Thing) -> ThingOut:
    """The thing as the viewer may see it: the only place that decides what goes out."""
    hidden = not visibility.sees_price(viewer, thing)
    owner = thing.owner
    present = [a for a in thing.attachments if a.deleted_at is None]
    shown = [a for a in present if visibility.sees_attachment(viewer, thing, a)]
    return ThingOut(
        id=thing.id,
        name=thing.name,
        manufacturer=thing.manufacturer,
        model=thing.model,
        shop=thing.shop,
        location=thing.location,
        notes=thing.notes,
        owner_id=thing.owner_id,
        owner_name=owner.name if owner else None,
        owner_removed=owner is not None and not owner.is_active,
        visibility=thing.visibility,
        purchase_date=thing.purchase_date,
        price_cents=None if hidden else thing.price_cents,
        price_entered_by=None if hidden else thing.price_entered_by,
        price_public=False if hidden else thing.price_public,
        price_hidden=hidden,
        warranty_until=thing.warranty_until,
        disposed_on=thing.disposed_on,
        cover_id=thing.cover_id,
        created_by=thing.created_by,
        created_at=thing.created_at,
        updated_at=thing.updated_at,
        fields=[FieldOut(label=f.label, value=f.value) for f in thing.fields],
        attachments=[attachment_out(a) for a in shown],
        receipts_hidden=0 if viewer.outside else len(present) - len(shown),
        budget_linked=not viewer.outside
        and any((thing.budget_transaction_id, thing.budget_item_id, thing.budget_asset_id)),
    )


class ThingSummary(BaseModel):
    """A line in a list: no price, so a list can't leak one."""

    id: str
    name: str
    manufacturer: str | None
    model: str | None
    owner_id: int | None
    owner_name: str | None
    visibility: Visibility
    warranty_until: date | None
    disposed_on: date | None
    cover_id: str | None


class BudgetLinkThing(BaseModel):
    id: str
    name: str


class BudgetLinkOut(BaseModel):
    """Where a thing's booking is in the budget (the browser's address)."""

    url: str


class BudgetLinksOut(BaseModel):
    """The things a booking became, as far as the viewer sees them; the others are only counted."""

    visible: list[BudgetLinkThing]
    hidden: int


BudgetSource = Literal["transaction", "asset"]


class BudgetPreviewItem(BaseModel):
    """A line of the booking's receipt."""

    id: str
    name: str
    amount_cents: int
    # The inventory's person the budget names for the line, if the hub still lists them here
    suggested_owner_id: int | None
    # A discount or a deposit (zero or negative) is no thing to make
    pickable: bool


class BudgetReceipt(BaseModel):
    id: str
    filename: str
    content_type: str
    # False: not a picture or a PDF (an e-mail): listed, not copied
    copied: bool


class BudgetPreview(BaseModel):
    """A booking or an investment of the budget, as the page offers it for new things."""

    source: BudgetSource
    id: str
    transaction_id: str | None
    asset_id: str | None
    date: date | None
    text: str
    amount_cents: int | None
    suggested_owner_id: int | None
    items: list[BudgetPreviewItem]
    receipts: list[BudgetReceipt]
    # The things it already became: those the viewer sees, the others only counted
    links: BudgetLinksOut


class BudgetThingIn(ThingIn):
    # The line of the booking it was bought as; one that isn't (any more) on the booking is ignored
    budget_item_id: str | None = None


class BudgetThingsIn(BaseModel):
    model_config = ConfigDict(extra="forbid")

    source: BudgetSource
    id: Annotated[str, StringConstraints(min_length=1, max_length=36)]
    things: Annotated[list[BudgetThingIn], Field(min_length=1, max_length=20)]


class BudgetThingsOut(BaseModel):
    things: list[ThingOut]


class HomeOut(BaseModel):
    ending_soon: list[ThingSummary]
    recent: list[ThingSummary]


def thing_summary(thing: Thing) -> ThingSummary:
    return ThingSummary(
        id=thing.id,
        name=thing.name,
        manufacturer=thing.manufacturer,
        model=thing.model,
        owner_id=thing.owner_id,
        owner_name=thing.owner.name if thing.owner else None,
        visibility=thing.visibility,
        warranty_until=thing.warranty_until,
        disposed_on=thing.disposed_on,
        cover_id=thing.cover_id,
    )


class BinThing(ThingSummary):
    deleted_at: datetime
    purge_on: datetime


class BinAttachment(AttachmentOut):
    thing_id: str
    thing_name: str
    deleted_at: datetime
    purge_on: datetime


class BinOut(BaseModel):
    things: list[BinThing]
    attachments: list[BinAttachment]


def bin_out(things: list[Thing], attachments: list[Attachment]) -> BinOut:
    return BinOut(
        things=[
            BinThing(
                **thing_summary(t).model_dump(), deleted_at=t.deleted_at, purge_on=bin_rules.purge_on(t.deleted_at)
            )
            for t in things
        ],
        attachments=[
            BinAttachment(
                **attachment_out(a).model_dump(),
                thing_id=a.thing_id,
                thing_name=a.thing.name,
                deleted_at=a.deleted_at,
                purge_on=bin_rules.purge_on(a.deleted_at),
            )
            for a in attachments
        ],
    )
