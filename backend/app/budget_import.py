"""New things from a booking or an investment of the budget, with its receipts copied (spec "Budget connection").
Rules only; the routes are in budget_api.py. The budget is read with the person's own hub token, so it decides what
they may see, and it is read again when the things are made: the page's copy of the booking is never trusted."""

from dataclasses import dataclass
from datetime import date

from sqlalchemy.orm import Session

from . import attachments, budget, budget_links, files, models, schemas, things
from .auth import Viewer
from .errors import NotFound, Refused

PDF = "application/pdf"


class BudgetUnavailable(Refused):
    """The budget doesn't answer: the person can try again later."""

    status = 503


@dataclass
class _Purchase:
    """What the budget says about a booking or an investment, in the inventory's terms."""

    source: str
    id: str
    transaction: dict | None
    asset: dict | None

    @property
    def transaction_id(self) -> str | None:
        if self.transaction:
            return str(self.transaction["id"])
        return None

    @property
    def asset_id(self) -> str | None:
        if self.asset:
            return str(self.asset["id"])
        asset_id = (self.transaction or {}).get("asset_id")
        return str(asset_id) if asset_id else None

    @property
    def items(self) -> list[dict]:
        # An investment is offered without lines: one thing per investment
        if self.source != "transaction":
            return []
        return self.transaction.get("items") or []

    @property
    def receipts(self) -> list[dict]:
        return (self.transaction or {}).get("attachments") or []


def copyable(content_type: str) -> bool:
    """Pictures and PDFs only; an e-mail (message/rfc822) or anything else stays in the budget."""
    return content_type.startswith("image/") or content_type == PDF


def _read(action):
    """A call to the budget, its failures as the person's errors. A 401 too is "not found": the person can't read
    it, and the answer says no more than that."""
    try:
        return action()
    except budget.BudgetRefused:
        raise NotFound("budget_not_found") from None
    except budget.BudgetUnavailable:
        raise BudgetUnavailable("budget_unavailable") from None


def _check_configured() -> None:
    if not budget.client.configured():
        raise NotFound("budget_not_configured")


def _fetch(token: str, source: str, key: str) -> _Purchase:
    _check_configured()
    if source == "transaction":
        return _Purchase(source, key, _read(lambda: budget.client.transaction(token, key)), None)
    asset = _read(lambda: budget.client.asset(token, key))
    # Its receipts are on the booking it was bought with, when there is one
    bought_with = asset.get("purchase_transaction_id")
    transaction = None
    if bought_with:
        try:
            transaction = budget.client.transaction(token, str(bought_with))
        except budget.BudgetRefused:
            # A common investment bought from the other parent's own account: the asset alone, without its receipts
            transaction = None
        except budget.BudgetUnavailable:
            raise BudgetUnavailable("budget_unavailable") from None
    return _Purchase(source, key, transaction, asset)


def _people(db: Session) -> dict[int, int]:
    """Hub id -> inventory user id, of those the hub still lists here (a removed person gets nothing new)."""
    active = db.query(models.User).filter(models.User.is_active.is_(True)).all()
    return {user.hub_id: user.id for user in active}


def _day(value) -> date | None:
    try:
        return date.fromisoformat(str(value)[:10]) if value else None
    except ValueError:
        return None


def preview(db: Session, viewer: Viewer, token: str, source: str, key: str) -> schemas.BudgetPreview:
    purchase = _fetch(token, source, key)
    people = _people(db)
    if purchase.asset is not None:
        asset = purchase.asset
        text, amount, day = asset.get("name") or "", asset.get("price_cents"), asset.get("purchase_date")
        # A common investment is the Household's
        owner_hub = None if asset.get("common") else asset.get("owner_hub_id")
    else:
        booking = purchase.transaction
        text, amount, day = booking.get("text") or "", booking.get("amount_cents"), booking.get("date")
        owner_hub = booking.get("member_hub_id")
    visible, hidden = budget_links.lookup(db, viewer, purchase.transaction_id, purchase.asset_id)
    return schemas.BudgetPreview(
        source=source,
        id=key,
        transaction_id=purchase.transaction_id,
        asset_id=purchase.asset_id,
        date=_day(day),
        text=text,
        amount_cents=amount,
        suggested_owner_id=people.get(owner_hub),
        items=[
            schemas.BudgetPreviewItem(
                id=str(item["id"]),
                name=item.get("name") or "",
                amount_cents=item.get("amount_cents") or 0,
                suggested_owner_id=people.get(item.get("person_hub_id")),
                pickable=(item.get("amount_cents") or 0) > 0,
            )
            for item in purchase.items
        ],
        receipts=[
            schemas.BudgetReceipt(
                id=str(receipt["id"]),
                filename=receipt.get("filename") or "",
                content_type=receipt.get("content_type") or "",
                copied=copyable(receipt.get("content_type") or ""),
            )
            for receipt in purchase.receipts
        ],
        links=schemas.BudgetLinksOut(
            visible=[schemas.BudgetLinkThing(id=t.id, name=t.name) for t in visible], hidden=hidden
        ),
    )


def _remove(db: Session, made: list[str], stored: list[str]) -> None:
    """Undoes a purchase that failed half-way: the things made (their attachments and fields go with them), then
    their files."""
    db.rollback()
    for thing_id in made:
        thing = db.get(models.Thing, thing_id)
        if thing is not None:
            db.delete(thing)
    db.commit()
    for attachment_id in stored:
        files.remove(attachment_id)


def create(db: Session, viewer: Viewer, token: str, data: schemas.BudgetThingsIn) -> list[models.Thing]:
    """All or nothing: everything is read from the budget and every thing checked before the first is made."""
    purchase = _fetch(token, data.source, data.id)
    receipts = [
        (receipt.get("filename"), *_read(lambda r=receipt: budget.client.attachment(token, str(r["id"]))))
        for receipt in purchase.receipts
        if copyable(receipt.get("content_type") or "")
    ]
    lines = {str(item["id"]) for item in purchase.items}
    wanted = [
        (schemas.ThingIn(**entry.model_dump(exclude={"budget_item_id"}, exclude_unset=True)), entry.budget_item_id)
        for entry in data.things
    ]
    for thing_in, _ in wanted:
        things.check_new(db, viewer, thing_in)

    made: list[str] = []
    stored: list[str] = []
    try:
        for thing_in, item_id in wanted:
            thing = things.create(db, viewer, thing_in)
            made.append(thing.id)
            thing.budget_transaction_id = purchase.transaction_id
            thing.budget_asset_id = purchase.asset_id
            # A line the budget no longer has (edited since the page was opened) is only a hint: dropped
            thing.budget_item_id = item_id if item_id in lines else None
            db.commit()
            for filename, content, content_type in receipts:
                added = attachments.add(
                    db, viewer, thing, models.AttachmentKind.RECEIPT, filename, content_type, content
                )
                stored.append(added.id)
    except Exception:
        _remove(db, made, stored)
        raise
    result = []
    for thing_id in made:
        thing = db.get(models.Thing, thing_id)
        db.refresh(thing)
        result.append(thing)
    return result
