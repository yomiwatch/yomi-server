import type { Profile } from "@core/api/types";

export type { Profile };

export interface WebUser {
  id: number;
  username: string;
  householdId: number;
  profileId: number | null;
  canManage: boolean;
  /** Server administrator. */
  isAdmin: boolean;
  /** A temporary password must be changed first; until then only GET /web/me, PUT /web/me/password and sign-out work. */
  mustChangePassword: boolean;
}

export interface Me {
  user: WebUser;
  household: { id: number; name: string };
  profile: Profile | null;
}

export interface InvitationInfo {
  label: string;
  serverName: string;
  household: { name: string } | null;
  newHouseholdName: string;
  profile: Profile | null;
  invitedBy: string;
  expiresAt: string;
}

/** GET /web/server: rememberUrl is "" while the server is not registered at Yomi Connect. */
export interface WebServer {
  name: string;
  rememberUrl: string;
}

export interface WebDevice {
  id: number;
  name: string;
  kind: "tv" | "browser";
  lockedProfileId: number | null;
  lockedProfileName: string | null;
  lastSeen: string;
  current: boolean;
  username: string | null;
  canRemove: boolean;
  canLock: boolean;
}

export interface ManagedProfile extends Profile {
  maxAge: number | null;
}

export interface ManagedUser {
  id: number;
  username: string;
  profileId: number | null;
  canManage: boolean;
  isAdmin: boolean;
  lastLoginAt: string | null;
  locked: boolean;
  self: boolean;
}

export interface ManagedInvitation {
  id: number;
  label: string;
  profileId: number | null;
  createdBy: string | null;
  expiresAt: string;
}

export interface ManagedHousehold {
  household: { id: number; name: string };
  ages: number[];
  profiles: ManagedProfile[];
  users: ManagedUser[];
  invitations: ManagedInvitation[];
}

export interface ProfileBody {
  name?: string;
  color?: string;
  maxAge?: number | null;
}

export interface NewProfileBody extends ProfileBody {
  pin?: string;
}

export interface ProfileDependents {
  users: { id: number; username: string }[];
  devices: { id: number; name: string }[];
}
