import type { Schemas } from './apiTypes';

export type User = Schemas['MeOut'];
export type Person = Schemas['PersonOut'];
export type Role = User['role'];
export type Language = User['language'];
export type ThingSummary = Schemas['ThingSummary'];
export type Thing = Schemas['ThingOut'];
export type Attachment = Schemas['AttachmentOut'];
export type AttachmentKind = Attachment['kind'];
export type Home = Schemas['HomeOut'];
