from datetime import date, datetime
from typing import Annotated, Literal

from pydantic import BaseModel, ConfigDict, Field, StringConstraints

from . import visibility
from .auth import Viewer
from .models import Thing, UserRole, Visibility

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
    fields: Annotated[list[FieldIn], Field(max_length=50)] = []


class ThingIn(ThingPatch):
    """A new thing: a name; everything else may be left out (then Household, visible to all)."""

    name: Name


class FieldOut(BaseModel):
    label: str
    value: str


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


def thing_out(viewer: Viewer, thing: Thing) -> ThingOut:
    """The thing as the viewer may see it: the only place that decides what goes out."""
    hidden = not visibility.sees_price(viewer, thing)
    owner = thing.owner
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
