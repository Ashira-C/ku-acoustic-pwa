// The signed-in session on the browser side.
//
// - The access token lives only in this module's memory (never localStorage),
//   so a script injected into the page cannot read it from storage, and it is
//   gone when the tab closes.
// - The refresh token is an HttpOnly cookie that JavaScript cannot see at all;
//   the browser sends it to /api/v1/auth/* by itself.
// - On page load there is no access token yet, so the first API call refreshes.

import { ApiError, apiRequest } from "./api";

export type Role = "MEMBER" | "MANAGER" | "ADMIN";

export type UserSummary = {
  id: string;
  student_id: string;
  name: string;
  nickname: string;
  role: Role;
};

export type TokenResponse = {
  access_token: string;
  access_expires_at: string; // RFC 3339
  user?: UserSummary;
};

// Refresh a little before the token expires, so a request never leaves with a
// token that runs out on the way (also covers small clock differences).
const EXPIRY_MARGIN_MS = 30_000;

// After "refresh_token_rotated", wait for the other tab's response (which
// carries the new cookie) to land before trying again.
const ROTATED_RETRY_DELAY_MS = 1_000;

let accessToken: string | null = null;
let expiresAt = 0;
let refreshing: Promise<string | null> | null = null;
const endedListeners = new Set<() => void>();

/** Stores the tokens from /auth/refresh or /auth/google/link. */
export function setSession(tokens: TokenResponse): void {
  accessToken = tokens.access_token;
  expiresAt = Date.parse(tokens.access_expires_at);
}

function clearSession(): void {
  accessToken = null;
  expiresAt = 0;
}

/** The session ended on its own (expired, revoked): tell the UI. */
function endSession(): void {
  const wasSignedIn = accessToken !== null;
  clearSession();
  if (wasSignedIn) {
    endedListeners.forEach((fn) => fn());
  }
}

/** Subscribe to "the session ended while the app was open". Returns unsubscribe. */
export function onSessionEnded(fn: () => void): () => void {
  endedListeners.add(fn);
  return () => {
    endedListeners.delete(fn);
  };
}

function currentToken(): string | null {
  return accessToken !== null && Date.now() < expiresAt - EXPIRY_MARGIN_MS ? accessToken : null;
}

/**
 * Gets a new access token with the refresh cookie. Only one refresh runs at a
 * time: callers that arrive while one is running wait for the same result,
 * because sending the same refresh token twice looks like token theft to the API.
 *
 * Resolves to null when there is no valid session (signed out).
 * Rejects on network or server errors, which do not mean "signed out".
 */
export function refreshSession(): Promise<string | null> {
  refreshing ??= runRefresh().finally(() => {
    refreshing = null;
  });
  return refreshing;
}

async function runRefresh(): Promise<string | null> {
  for (let attempt = 1; ; attempt++) {
    try {
      const tokens = await apiRequest<TokenResponse>("/auth/refresh", { method: "POST" });
      setSession(tokens);
      return tokens.access_token;
    } catch (err) {
      if (!(err instanceof ApiError) || err.status !== 401) {
        throw err;
      }
      if (err.code === "refresh_token_rotated") {
        if (attempt === 1) {
          // Another tab refreshed a moment ago. Its response sets the new
          // cookie, which every tab shares, so one retry normally works.
          await new Promise((resolve) => setTimeout(resolve, ROTATED_RETRY_DELAY_MS));
          continue;
        }
        // Still "rotated": someone else may hold a copy of this session.
        // Logging out with this cookie ends the whole session family on the
        // API, so a stolen copy stops working too.
        await apiRequest("/auth/logout", { method: "POST" }).catch(() => {});
      }
      endSession();
      return null;
    }
  }
}

/** Returns a usable access token (refreshing if needed), or null if signed out. */
export async function getAccessToken(): Promise<string | null> {
  return currentToken() ?? refreshSession();
}

function withBearer(init: RequestInit, token: string): RequestInit {
  const headers = new Headers(init.headers);
  headers.set("Authorization", `Bearer ${token}`);
  return { ...init, headers };
}

/**
 * apiRequest for endpoints that need a signed-in user. If the API rejects the
 * token (401), it refreshes once and retries once.
 */
export async function authRequest<T>(path: string, init: RequestInit = {}): Promise<T> {
  const token = await getAccessToken();
  if (token === null) {
    throw new ApiError(401, "not_signed_in", "not signed in");
  }
  try {
    return await apiRequest<T>(path, withBearer(init, token));
  } catch (err) {
    if (!(err instanceof ApiError) || err.status !== 401) {
      throw err;
    }
    const fresh = await refreshSession();
    if (fresh === null) {
      throw err;
    }
    return apiRequest<T>(path, withBearer(init, fresh));
  }
}

/** Signs out this browser only. */
export async function signOut(): Promise<void> {
  await apiRequest("/auth/logout", { method: "POST" }).catch(() => {});
  clearSession();
}

/** Ends every session of this user (all devices), then this one. */
export async function signOutEverywhere(): Promise<void> {
  await authRequest("/auth/logout-all", { method: "POST" });
  clearSession();
}

const roleRank: Record<Role, number> = { MEMBER: 1, MANAGER: 2, ADMIN: 3 };

/**
 * Whether role includes every permission of min (ADMIN ⊇ MANAGER ⊇ MEMBER).
 * Only for showing or hiding UI: the API checks every action again.
 */
export function hasRole(role: Role, min: Role): boolean {
  return roleRank[role] >= roleRank[min];
}
