"""The inventory's people (they come from the family hub), their things and the things' files

Revision ID: 0001
Revises:
Create Date: 2026-12-05
"""

import sqlalchemy as sa
from alembic import op

revision = "0001"
down_revision = None
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.create_table(
        "users",
        sa.Column("id", sa.Integer, primary_key=True),
        sa.Column("hub_id", sa.Integer, nullable=False),
        sa.Column("name", sa.String(50), nullable=False),
        sa.Column("name_key", sa.String(50), nullable=False),
        sa.Column("role", sa.Enum("PARENT", "CHILD", name="userrole"), nullable=False),
        sa.Column("language", sa.String(2)),
        sa.Column("theme", sa.String(20)),
        sa.Column("is_active", sa.Boolean, nullable=False, server_default=sa.true()),
        sa.Column("created_at", sa.DateTime, nullable=False),
        sa.UniqueConstraint("hub_id", name="uq_users_hub_id"),
        sa.UniqueConstraint("name_key", name="uq_users_name_key"),
        sqlite_autoincrement=True,
    )
    op.create_table(
        "things",
        sa.Column("id", sa.String(36), primary_key=True),
        sa.Column("name", sa.String(200), nullable=False),
        sa.Column("manufacturer", sa.String(200)),
        sa.Column("model", sa.String(200)),
        sa.Column("shop", sa.String(200)),
        sa.Column("location", sa.String(200)),
        sa.Column("notes", sa.Text),
        sa.Column("owner_id", sa.Integer, sa.ForeignKey("users.id", name="fk_things_owner_id_users")),
        sa.Column("visibility", sa.Enum("ALL", "PARENTS", "ONLY_ME", name="visibility"), nullable=False),
        sa.Column("purchase_date", sa.Date),
        sa.Column("price_cents", sa.Integer),
        sa.Column(
            "price_entered_by", sa.Integer, sa.ForeignKey("users.id", name="fk_things_price_entered_by_users")
        ),
        sa.Column("price_public", sa.Boolean, nullable=False, server_default=sa.false()),
        sa.Column("warranty_until", sa.Date),
        sa.Column("disposed_on", sa.Date),
        sa.Column("cover_id", sa.String(36)),
        sa.Column(
            "created_by", sa.Integer, sa.ForeignKey("users.id", name="fk_things_created_by_users"), nullable=False
        ),
        sa.Column("created_at", sa.DateTime, nullable=False),
        sa.Column("updated_at", sa.DateTime, nullable=False),
        sa.Column("deleted_at", sa.DateTime),
    )
    op.create_table(
        "thing_fields",
        sa.Column("id", sa.Integer, primary_key=True),
        sa.Column(
            "thing_id",
            sa.String(36),
            sa.ForeignKey("things.id", ondelete="CASCADE", name="fk_thing_fields_thing_id_things"),
            nullable=False,
        ),
        sa.Column("position", sa.Integer, nullable=False),
        sa.Column("label", sa.String(60), nullable=False),
        sa.Column("value", sa.String(500), nullable=False),
    )
    op.create_index("ix_thing_fields_thing_id", "thing_fields", ["thing_id"])
    op.create_table(
        "attachments",
        sa.Column("id", sa.String(36), primary_key=True),
        sa.Column(
            "thing_id",
            sa.String(36),
            sa.ForeignKey("things.id", ondelete="CASCADE", name="fk_attachments_thing_id_things"),
            nullable=False,
        ),
        sa.Column(
            "kind", sa.Enum("PHOTO", "MANUAL", "RECEIPT", "WARRANTY", "OTHER", name="attachmentkind"), nullable=False
        ),
        sa.Column("filename", sa.String(200), nullable=False),
        sa.Column("content_type", sa.String(100), nullable=False),
        sa.Column("size", sa.Integer, nullable=False),
        sa.Column("has_thumbnail", sa.Boolean, nullable=False, server_default=sa.false()),
        sa.Column(
            "uploaded_by",
            sa.Integer,
            sa.ForeignKey("users.id", name="fk_attachments_uploaded_by_users"),
            nullable=False,
        ),
        sa.Column("created_at", sa.DateTime, nullable=False),
        sa.Column("deleted_at", sa.DateTime),
    )
    op.create_index("ix_attachments_thing_id", "attachments", ["thing_id"])


def downgrade() -> None:
    op.drop_index("ix_attachments_thing_id", "attachments")
    op.drop_table("attachments")
    op.drop_index("ix_thing_fields_thing_id", "thing_fields")
    op.drop_table("thing_fields")
    op.drop_table("things")
    op.drop_table("users")
