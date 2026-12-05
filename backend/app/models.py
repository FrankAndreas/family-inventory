import enum

from sqlalchemy import Boolean, Column, DateTime, Enum, Integer, String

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
