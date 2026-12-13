"use client";

import { useRouter } from "next/navigation";
import { createContext, useContext, useEffect, useState, type ReactNode } from "react";

import { ApiError } from "@/lib/api";
import { authRequest, onSessionEnded, signOut, signOutEverywhere, type UserSummary } from "@/lib/session";

type AuthState =
  | { status: "loading" }
  | { status: "signed-in"; user: UserSummary }
  | { status: "signed-out"; expired: boolean }
  | { status: "error" };

type AuthContextValue = {
  user: UserSummary;
  signOut: () => Promise<void>;
  signOutEverywhere: () => Promise<void>;
};

const AuthContext = createContext<AuthContextValue | null>(null);

/** The signed-in user. Only usable inside <RequireSession>. */
export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (ctx === null) {
    throw new Error("useAuth must be used inside <RequireSession>");
  }
  return ctx;
}

/**
 * Wraps every page that needs a signed-in member. On load it gets an access
 * token from the refresh cookie and loads /auth/me; without a session it sends
 * the visitor to /login.
 *
 * This check runs in the browser only: the refresh cookie is sent to
 * /api/v1/auth/* and nowhere else, so the Next.js server cannot see who is
 * signed in. That is fine because the pages hold no data of their own; every
 * piece of data comes from the API, which checks the token on each request.
 */
export function RequireSession({ children }: { children: ReactNode }) {
  const router = useRouter();
  const [state, setState] = useState<AuthState>({ status: "loading" });

  useEffect(() => {
    let cancelled = false;
    authRequest<UserSummary>("/auth/me")
      .then((user) => {
        if (!cancelled) setState({ status: "signed-in", user });
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        const signedOut = err instanceof ApiError && err.status === 401;
        setState(signedOut ? { status: "signed-out", expired: false } : { status: "error" });
      });
    const unsubscribe = onSessionEnded(() => setState({ status: "signed-out", expired: true }));
    return () => {
      cancelled = true;
      unsubscribe();
    };
  }, []);

  useEffect(() => {
    if (state.status === "signed-out") {
      router.replace(state.expired ? "/login?error=session_expired" : "/login");
    }
  }, [state, router]);

  if (state.status === "error") {
    return (
      <CenteredMessage>
        <p>เชื่อมต่อเซิร์ฟเวอร์ไม่สำเร็จ</p>
        <p className="text-sm text-zinc-500">
          ถ้าเพิ่งเปิดแอปหลังไม่มีคนใช้นาน เซิร์ฟเวอร์อาจใช้เวลาตื่นประมาณ 1 นาที
        </p>
        <button
          type="button"
          onClick={() => window.location.reload()}
          className="mt-2 rounded-lg border border-zinc-300 px-4 py-2 text-sm hover:bg-zinc-100 dark:border-zinc-700 dark:hover:bg-zinc-900"
        >
          ลองอีกครั้ง
        </button>
      </CenteredMessage>
    );
  }
  if (state.status !== "signed-in") {
    return <CenteredMessage>กำลังโหลด...</CenteredMessage>;
  }

  const value: AuthContextValue = {
    user: state.user,
    signOut: async () => {
      await signOut();
      router.replace("/login");
    },
    signOutEverywhere: async () => {
      await signOutEverywhere();
      router.replace("/login");
    },
  };
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

function CenteredMessage({ children }: { children: ReactNode }) {
  return (
    <div className="flex flex-1 flex-col items-center justify-center gap-1 p-6 text-center">{children}</div>
  );
}
