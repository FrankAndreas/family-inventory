import enum
import uuid

from sqlalchemy import Boolean, Column, Date, DateTime, Enum, ForeignKey, Integer, String, Text
from sqlalchemy.orm import relationship

from .database import Base
from .timeutil import utcnow


class UserRole(str, enum.Enum):
    PARENT = "PARENT"
    CHILD = "CHILD"


class User(Base):
    __tablename__ = "users"
    # Never reuse ids: things name their owner by id, so a deleted person's id must not go to a new one
    __table_args__ = {"sqlite_autoincrement": True}

    id = Column(Integer, primary_key=True)
    # The person in the family hub: login, name, role and language come from there
    hub_id = Column(Integer, unique=True, nullable=False)
    name = Column(String(50), nullable=False)
    # name.casefold(): names are unique regardless of case ("lena" is "Lena")
    name_key = Column(String(50), unique=True, nullable=False)
    role = Column(Enum(UserRole), default=UserRole.CHILD, nullable=False)
    # The person's language in the family hub (None: the default language, DEFAULT_LANGUAGE)
    language = Column(String(2))
    # The person's look in the family hub (family-hub-theme), as the hub sends it; None: the default (Aurora)
    theme = Column(String(20))
    # False: the hub no longer lists the person for the inventory; hidden, with what they own
    is_active = Column(Boolean, default=True, nullable=False)
    created_at = Column(DateTime, default=utcnow, nullable=False)

    @property
    def is_parent(self) -> bool:
        return self.role == UserRole.PARENT


class Visibility(str, enum.Enum):
    """Who sees a thing (spec "Who sees what"); the rules are in visibility.py."""

    ALL = "ALL"
    # Parents, and the owner (a child owner too)
    PARENTS = "PARENTS"
    # The owner only; a Household thing can't be ONLY_ME
    ONLY_ME = "ONLY_ME"


def _new_id() -> str:
    return str(uuid.uuid4())


class Thing(Base):
    __tablename__ = "things"

    # A uuid, not a counter: a thing's URL doesn't tell how many there are or let anyone count through hidden ones
    id = Column(String(36), primary_key=True, default=_new_id)
    name = Column(String(200), nullable=False)
    manufacturer = Column(String(200))
    model = Column(String(200))
    shop = Column(String(200))
    location = Column(String(200))
    notes = Column(Text)
    # None: the Household
    owner_id = Column(Integer, ForeignKey("users.id"))
    visibility = Column(Enum(Visibility), default=Visibility.ALL, nullable=False)
    purchase_date = Column(Date)
    price_cents = Column(Integer)
    # Who entered the price: they always see it (spec), whatever the switch says
    price_entered_by = Column(Integer, ForeignKey("users.id"))
    # "Price and receipts visible to all": only parents flip it; never from outside
    price_public = Column(Boolean, default=False, nullable=False)
    warranty_until = Column(Date)
    disposed_on = Column(Date)
    # The attachment shown as the thing's picture: one of its photos (things._check_cover); no foreign key, so a
    # photo and the thing never need deleting in a particular order
    cover_id = Column(String(36))
    created_by = Column(Integer, ForeignKey("users.id"), nullable=False)
    created_at = Column(DateTime, default=utcnow, nullable=False)
    updated_at = Column(DateTime, default=utcnow, onupdate=utcnow, nullable=False)
    # Set: in the bin (30 days)
    deleted_at = Column(DateTime)
    # Where the thing was bought in the family budget (set only by the import from there): the booking, the line of
    # the receipt (a hint only: the budget recreates lines when a booking is edited) and the investment
    budget_transaction_id = Column(String(36), index=True)
    budget_item_id = Column(String(36))
    budget_asset_id = Column(String(36), index=True)

    owner = relationship(User, foreign_keys=[owner_id])
    fields = relationship(
        "ThingField", order_by="ThingField.position", cascade="all, delete-orphan", passive_deletes=True
    )
    # All of them, also those in the bin and receipts: who sees which is visibility.sees_attachment's
    attachments = relationship(
        "Attachment",
        order_by="Attachment.created_at",
        cascade="all, delete-orphan",
        passive_deletes=True,
        back_populates="thing",
    )


class ThingField(Base):
    """A custom field ("Seriennummer": "SN-0042"), so new kinds of details need no new column."""

    __tablename__ = "thing_fields"

    id = Column(Integer, primary_key=True)
    thing_id = Column(String(36), ForeignKey("things.id", ondelete="CASCADE"), nullable=False, index=True)
    position = Column(Integer, nullable=False)
    label = Column(String(60), nullable=False)
    value = Column(String(500), nullable=False)


class AttachmentKind(str, enum.Enum):
    PHOTO = "PHOTO"
    MANUAL = "MANUAL"
    # Receipts and warranties are "the receipts": parents only, never from outside (visibility.sees_attachment)
    RECEIPT = "RECEIPT"
    WARRANTY = "WARRANTY"
    OTHER = "OTHER"


RECEIPT_KINDS = (AttachmentKind.RECEIPT, AttachmentKind.WARRANTY)


class Attachment(Base):
    """A file of a thing. The file is stored under the id (files.py), never under the uploaded name."""

    __tablename__ = "attachments"

    # A uuid: a file's URL doesn't let anyone count through hidden ones
    id = Column(String(36), primary_key=True, default=_new_id)
    thing_id = Column(String(36), ForeignKey("things.id", ondelete="CASCADE"), nullable=False, index=True)
    kind = Column(Enum(AttachmentKind), nullable=False)
    # Only shown (and offered when the file is downloaded); cleaned of paths and control characters
    filename = Column(String(200), nullable=False)
    # What is stored: image/jpeg (every picture is turned into one) or application/pdf
    content_type = Column(String(100), nullable=False)
    size = Column(Integer, nullable=False)
    has_thumbnail = Column(Boolean, default=False, nullable=False)
    # Whoever uploaded a receipt always sees it (spec)
    uploaded_by = Column(Integer, ForeignKey("users.id"), nullable=False)
    created_at = Column(DateTime, default=utcnow, nullable=False)
    # Set: in the bin (30 days)
    deleted_at = Column(DateTime)

    thing = relationship(Thing, back_populates="attachments")

    @property
    def is_receipt(self) -> bool:
        return self.kind in RECEIPT_KINDS
