"use client";

import { ChevronLeftIcon, ChevronRightIcon, StarIcon } from "lucide-react";
import Link from "next/link";
import { useEffect, useState, type ReactNode } from "react";

import { ScheduleIssues } from "@/components/schedule/schedule-issues";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ApiError } from "@/lib/api";
import { addDays, formatWeek, mondayOf } from "@/lib/availability";
import { dayBefore, formatDay, todayInBangkok, type ClubEvent } from "@/lib/events";
import { statusLabels } from "@/lib/members";
import {
  getEventSchedule,
  getWeekStatus,
  scheduleErrorMessage,
  type EventWeek,
  type Session,
  type WeekStatus,
} from "@/lib/schedule";
import { hasRole, type UserSummary } from "@/lib/session";

type Props = { event: ClubEvent; me: UserSummary };

type Loaded = { week: string; schedule: EventWeek; status: WeekStatus | null };

/**
 * The event's rehearsal schedule in Event Detail, one week at a time, made
 * every Monday at 06:00. Weeks run from the first rehearsal to the week
 * before the performance. The management team also sees whether the week's
 * schedule failed or has problems to fix by hand.
 */
export function ScheduleSection({ event, me }: Props) {
  const isManager = hasRole(me.role, "MANAGER");
  const firstWeek = mondayOf(event.rehearsal_start_date);
  const lastWeek = maxDay(firstWeek, mondayOf(dayBefore(event.performance_date)));
  const thisWeek = mondayOf(todayInBangkok());
  const [week, setWeek] = useState(() => clamp(thisWeek, firstWeek, lastWeek));
  const [data, setData] = useState<Loaded | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let stale = false;
    Promise.all([getEventSchedule(event.id, week), isManager ? getWeekStatus(week) : Promise.resolve(null)])
      .then(([schedule, status]) => {
        if (!stale) {
          setData({ week, schedule, status });
          setError(null);
        }
      })
      .catch((err: unknown) => {
        if (!stale) setError(err instanceof ApiError ? scheduleErrorMessage(err.code) : "โหลดตารางซ้อมไม่สำเร็จ");
      });
    return () => {
      stale = true;
    };
  }, [event.id, week, isManager]);

  const loaded = data !== null && data.week === week ? data : null;

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">ตารางซ้อม</h2>
        <div className="flex items-center gap-1">
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="สัปดาห์ก่อน"
            disabled={week <= firstWeek}
            onClick={() => setWeek(addDays(week, -7))}
          >
            <ChevronLeftIcon />
          </Button>
          <span className="min-w-32 text-center text-sm">
            {formatWeek(week)}
            {week === thisWeek && <span className="text-muted-foreground"> (สัปดาห์นี้)</span>}
          </span>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="สัปดาห์ถัดไป"
            disabled={week >= lastWeek}
            onClick={() => setWeek(addDays(week, 7))}
          >
            <ChevronRightIcon />
          </Button>
        </div>
      </div>

      {error ? (
        <p className="py-4 text-center text-muted-foreground">{error}</p>
      ) : !loaded ? (
        <p className="py-4 text-center text-muted-foreground">กำลังโหลดตารางซ้อม...</p>
      ) : (
        <>
          {loaded.status && <ScheduleIssues status={loaded.status} eventId={event.id} />}
          <WeekBody schedule={loaded.schedule} week={week} thisWeek={thisWeek} me={me} isManager={isManager} />
        </>
      )}
    </section>
  );
}

type BodyProps = { schedule: EventWeek; week: string; thisWeek: string; me: UserSummary; isManager: boolean };

function WeekBody({ schedule, week, thisWeek, me, isManager }: BodyProps) {
  if (!schedule.songs_published && !isManager) {
    return <Note>ตารางซ้อมจะแสดงเมื่อทีมบริหารประกาศรายชื่อเพลง</Note>;
  }
  if (!schedule.generated) {
    if (week > thisWeek) {
      return <Note>ตารางสัปดาห์นี้จะออกวันจันทร์ที่ {formatDay(week)} เวลา 06:00</Note>;
    }
    if (week === thisWeek) {
      return <Note>ตารางสัปดาห์นี้ยังไม่ออก (ระบบจัดทุกวันจันทร์ 06:00)</Note>;
    }
    return <Note>สัปดาห์นี้ไม่มีตารางซ้อม</Note>;
  }
  if (schedule.sessions.length === 0) {
    return <Note>สัปดาห์นี้ไม่มีรอบซ้อมของงานนี้</Note>;
  }

  const mine = schedule.sessions.filter((s) => s.attendees.some((a) => a.user_id === me.id));
  const days = [...new Set(schedule.sessions.map((s) => s.date))];

  return (
    <div className="flex flex-col gap-3">
      {mine.length > 0 && (
        <p className="rounded-lg bg-muted p-3 text-sm">
          คุณมีซ้อม {mine.length} รอบในสัปดาห์นี้ (รอบที่มีป้าย &quot;คุณซ้อม&quot;)
        </p>
      )}
      {days.map((day) => (
        <div key={day} className="flex flex-col gap-2">
          <h3 className="text-sm font-medium text-muted-foreground">{formatDay(day, true)}</h3>
          <ul className="flex flex-col gap-2">
            {schedule.sessions
              .filter((s) => s.date === day)
              .map((s) => (
                <SessionCard key={s.id} session={s} me={me} />
              ))}
          </ul>
        </div>
      ))}
    </div>
  );
}

function SessionCard({ session: s, me }: { session: Session; me: UserSummary }) {
  const mine = s.attendees.some((a) => a.user_id === me.id);
  return (
    <li className={mine ? "flex flex-col gap-1 rounded-xl border border-primary p-3" : "flex flex-col gap-1 rounded-xl border p-3"}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="font-medium tabular-nums">
          {s.start}–{s.end}
        </span>
        <span className="text-sm text-muted-foreground">{s.room.name}</span>
        {mine && <Badge>คุณซ้อม</Badge>}
      </div>
      <div className="flex flex-wrap items-center gap-1.5">
        <Link href={`/songs/${s.song.id}`} className="hover:underline">
          {s.song.title}
        </Link>
        {s.song.important && (
          <Badge variant="secondary">
            <StarIcon data-icon="inline-start" />
            เพลงสำคัญ
          </Badge>
        )}
      </div>
      <p className="text-sm text-muted-foreground">
        มาได้ {s.attendees.length}/{s.players} คน
        {s.attendees.length > 0 && ": "}
        {s.attendees.map((a, i) => (
          <span key={a.user_id} className={a.user_id === me.id ? "font-medium text-foreground" : undefined}>
            {i > 0 && ", "}
            {a.nickname}
            {a.status !== "ACTIVE" && ` (${statusLabels[a.status]})`}
          </span>
        ))}
      </p>
    </li>
  );
}

function Note({ children }: { children: ReactNode }) {
  return <p className="rounded-xl border border-dashed p-4 text-center text-sm text-muted-foreground">{children}</p>;
}

function clamp(day: string, min: string, max: string): string {
  return day < min ? min : day > max ? max : day;
}

function maxDay(a: string, b: string): string {
  return a > b ? a : b;
}
