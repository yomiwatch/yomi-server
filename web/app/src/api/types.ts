import type { Profile } from "@yomiwatch/sdk/api/types";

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

/** GET /web/server: the server's name, for the sign-in page. */
export interface WebServer {
  name: string;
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
  /** Episodes this profile has not watched show no image or description (default on). */
  hideSpoilers: boolean;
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

/** An age rating system: its labels with the age each stands for (GET /web/household). */
export interface RatingSystem {
  country: string;
  name: string;
  levels: { label: string; age: number }[];
}

export interface ManagedHousehold {
  household: { id: number; name: string };
  /** The age limits a profile can get: those of the server's rating system (as in the admin screen). */
  ages: number[];
  ratingSystem: RatingSystem;
  profiles: ManagedProfile[];
  users: ManagedUser[];
  invitations: ManagedInvitation[];
}

export interface ProfileBody {
  name?: string;
  color?: string;
  maxAge?: number | null;
  hideSpoilers?: boolean;
}

export interface NewProfileBody extends ProfileBody {
  pin?: string;
}

export interface ProfileDependents {
  users: { id: number; username: string }[];
  devices: { id: number; name: string }[];
}
