import type { ReactNode } from "react";

// Sign-in pages: a centered card, no session needed.
export default function AuthLayout({ children }: { children: ReactNode }) {
  return (
    <main className="flex flex-1 items-center justify-center p-6">
      <div className="w-full max-w-sm rounded-2xl border border-zinc-200 bg-white p-8 shadow-sm dark:border-zinc-800 dark:bg-zinc-950">
        <p className="mb-6 text-center text-xl font-semibold">KU Acoustic</p>
        {children}
      </div>
    </main>
  );
}
