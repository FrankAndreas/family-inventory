"""Where a thing was bought in the family budget: booking, line and investment

Revision ID: 0002
Revises: 0001
Create Date: 2026-12-06
"""

import sqlalchemy as sa
from alembic import op

revision = "0002"
down_revision = "0001"
branch_labels = None
depends_on = None


def upgrade() -> None:
    with op.batch_alter_table("things") as batch:
        batch.add_column(sa.Column("budget_transaction_id", sa.String(36)))
        batch.add_column(sa.Column("budget_item_id", sa.String(36)))
        batch.add_column(sa.Column("budget_asset_id", sa.String(36)))
    op.create_index("ix_things_budget_transaction_id", "things", ["budget_transaction_id"])
    op.create_index("ix_things_budget_asset_id", "things", ["budget_asset_id"])
