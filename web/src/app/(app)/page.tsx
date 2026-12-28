"use client";

import Link from "next/link";
import { useState } from "react";

import { useAuth } from "@/components/auth-provider";
import { ScheduleAlert } from "@/components/schedule/schedule-alert";
import { Button } from "@/components/ui/button";
import { roleLabels } from "@/lib/members";
import { hasRole } from "@/lib/session";

// Placeholder home page until the dashboard is built.
export default function HomePage() {
  const { user, signOut, signOutEverywhere } = useAuth();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function run(action: () => Promise<void>) {
    setBusy(true);
    setError(null);
    try {
      await action();
    } catch {
      setError("ออกจากระบบไม่สำเร็จ ลองอีกครั้ง");
      setBusy(false);
    }
  }

  return (
    <main className="mx-auto flex w-full max-w-md flex-1 flex-col gap-6 p-6">
      <header>
        <h1 className="text-2xl font-semibold">สวัสดี {user.nickname}</h1>
        <p className="text-zinc-500">
          {user.name} · {user.student_id} · {roleLabels[user.role]}
        </p>
      </header>

      {hasRole(user.role, "MANAGER") && <ScheduleAlert />}

      <div className="flex flex-col gap-2">
        <Button asChild size="lg">
          <Link href="/events">งานของชมรม</Link>
        </Button>
        <Button asChild size="lg" variant="outline">
          <Link href="/availability">กรอกเวลาว่าง</Link>
        </Button>
        {hasRole(user.role, "MANAGER") && (
          <Button asChild size="lg" variant="outline">
            <Link href="/members">จัดการสมาชิก</Link>
          </Button>
        )}
        {hasRole(user.role, "ADMIN") && (
          <Button asChild size="lg" variant="outline">
            <Link href="/rooms">จัดการห้องซ้อม</Link>
          </Button>
        )}
        {hasRole(user.role, "ADMIN") && (
          <Button asChild size="lg" variant="outline">
            <Link href="/settings/schedule">ตั้งค่าการจัดตารางซ้อม</Link>
          </Button>
        )}
      </div>

      <div className="flex flex-col gap-2">
        <button
          type="button"
          disabled={busy}
          onClick={() => run(signOut)}
          className="rounded-lg border border-zinc-300 px-4 py-2 hover:bg-zinc-100 disabled:opacity-50 dark:border-zinc-700 dark:hover:bg-zinc-900"
        >
          ออกจากระบบ
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => run(signOutEverywhere)}
          className="rounded-lg px-4 py-2 text-sm text-zinc-500 hover:bg-zinc-100 disabled:opacity-50 dark:hover:bg-zinc-900"
        >
          ออกจากระบบทุกอุปกรณ์
        </button>
        {error && <p className="text-sm text-red-600">{error}</p>}
      </div>
    </main>
  );
}
