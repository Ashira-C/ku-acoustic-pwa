"use client";

import { CalendarIcon, MapPinIcon, PlusIcon } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useMemo, useState } from "react";

import { useAuth } from "@/components/auth-provider";
import { EventFormDialog } from "@/components/events/event-form-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ApiError } from "@/lib/api";
import {
  eventErrorMessage,
  formatDay,
  formatDeadline,
  isUpcoming,
  listEvents,
  todayInBangkok,
  type ClubEvent,
} from "@/lib/events";
import { hasRole } from "@/lib/session";

type Tab = "upcoming" | "past" | "cancelled";

export default function EventsPage() {
  const { user } = useAuth();
  const router = useRouter();
  const isManager = hasRole(user.role, "MANAGER");

  const [events, setEvents] = useState<ClubEvent[] | null>(null);
  const [cancelled, setCancelled] = useState<ClubEvent[] | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [tab, setTab] = useState<Tab>("upcoming");
  const [formOpen, setFormOpen] = useState(false);

  // Every active event at once (a few dozen a year); tabs filter in the browser.
  useEffect(() => {
    let stale = false;
    listEvents()
      .then((e) => {
        if (!stale) setEvents(e);
      })
      .catch((err: unknown) => {
        if (!stale) setLoadError(errorText(err));
      });
    return () => {
      stale = true;
    };
  }, []);

  // Cancelled events (management team only) load the first time the tab opens.
  function openTab(next: Tab) {
    setTab(next);
    if (next === "cancelled" && cancelled === null) {
      listEvents("CANCELLED")
        .then(setCancelled)
        .catch((err: unknown) => setLoadError(errorText(err)));
    }
  }

  const visible = useMemo(() => {
    if (tab === "cancelled") return cancelled;
    if (!events) return null;
    const today = todayInBangkok();
    const upcoming = tab === "upcoming";
    return events
      .filter((e) => isUpcoming(e, today) === upcoming)
      .sort((a, b) =>
        // Next event first; past events latest first.
        upcoming
          ? a.performance_date.localeCompare(b.performance_date)
          : b.performance_date.localeCompare(a.performance_date),
      );
  }, [events, cancelled, tab]);

  return (
    <main className="mx-auto flex w-full max-w-2xl flex-1 flex-col gap-4 p-4 sm:p-6">
      <header className="flex items-center justify-between gap-2">
        <div>
          <Link href="/" className="text-sm text-muted-foreground hover:underline">
            ← หน้าแรก
          </Link>
          <h1 className="text-2xl font-semibold">งานของชมรม</h1>
        </div>
        {isManager && (
          <Button onClick={() => setFormOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            สร้างงาน
          </Button>
        )}
      </header>

      <Tabs value={tab} onValueChange={(v) => openTab(v as Tab)}>
        <TabsList className="w-full">
          <TabsTrigger value="upcoming">กำลังจะมาถึง</TabsTrigger>
          <TabsTrigger value="past">ผ่านไปแล้ว</TabsTrigger>
          {isManager && <TabsTrigger value="cancelled">ยกเลิกแล้ว</TabsTrigger>}
        </TabsList>
      </Tabs>

      {loadError ? (
        <div className="flex flex-col items-center gap-2 py-10 text-center">
          <p>{loadError}</p>
          <Button variant="outline" onClick={() => window.location.reload()}>
            ลองอีกครั้ง
          </Button>
        </div>
      ) : !visible ? (
        <p className="py-10 text-center text-muted-foreground">กำลังโหลด...</p>
      ) : visible.length === 0 ? (
        <p className="py-10 text-center text-muted-foreground">
          {tab === "upcoming" ? "ยังไม่มีงานที่กำลังจะมาถึง" : tab === "past" ? "ยังไม่มีงานที่ผ่านไปแล้ว" : "ไม่มีงานที่ถูกยกเลิก"}
        </p>
      ) : (
        <ul className="flex flex-col gap-3">
          {visible.map((e) => (
            <li key={e.id}>
              <EventCard event={e} />
            </li>
          ))}
        </ul>
      )}

      {isManager && (
        <EventFormDialog
          open={formOpen}
          onOpenChange={setFormOpen}
          event={null}
          onSaved={(e) => {
            setFormOpen(false);
            router.push(`/events/${e.id}`);
          }}
        />
      )}
    </main>
  );
}

function EventCard({ event: e }: { event: ClubEvent }) {
  return (
    <Link
      href={`/events/${e.id}`}
      className="flex flex-col gap-1.5 rounded-xl border p-4 transition-colors hover:bg-muted/50"
    >
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="font-medium">{e.title}</span>
        {e.status === "CANCELLED" ? (
          <Badge variant="destructive">ยกเลิกแล้ว</Badge>
        ) : e.signup_open ? (
          <Badge>เปิดรับสมัคร</Badge>
        ) : null}
      </div>
      <p className="flex items-center gap-1.5 text-sm text-muted-foreground">
        <CalendarIcon className="size-4" />
        แสดง {formatDay(e.performance_date, true)}
      </p>
      {e.location && (
        <p className="flex items-center gap-1.5 text-sm text-muted-foreground">
          <MapPinIcon className="size-4" />
          {e.location}
        </p>
      )}
      {e.signup_open && <p className="text-xs text-muted-foreground">ปิดรับสมัคร {formatDeadline(e.signup_deadline)}</p>}
    </Link>
  );
}

function errorText(err: unknown): string {
  return err instanceof ApiError ? eventErrorMessage(err.code, err.message) : "โหลดรายการงานไม่สำเร็จ";
}
