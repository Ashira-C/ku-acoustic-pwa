"use client";

import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react";
import { useEffect, useState } from "react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ApiError } from "@/lib/api";
import {
  addDays,
  availabilityErrorMessage,
  formatWeek,
  getSongAvailability,
  isWeekend,
  mondayOf,
  toClock,
  toMinutes,
  type SongWeek,
  type TimeRange,
} from "@/lib/availability";
import { formatDay, todayInBangkok, type ClubEvent } from "@/lib/events";
import { statusLabels } from "@/lib/members";

const SLOT = 30; // minutes; free time is entered in half hours
const SESSION = 90; // a rehearsal is always 1.5 hours

type Props = { songId: string; event: ClubEvent };

/**
 * Management team: when each player of the song is free, one week at a time,
 * and who has not sent that week yet. A day with nobody's free time counts as
 * "not free" (the club's default). Used to arrange rehearsals by hand when the
 * Monday schedule could not be made (Phase 5 builds it automatically).
 */
export function SongAvailability({ songId, event }: Props) {
  const firstWeek = mondayOf(event.rehearsal_start_date);
  const lastWeek = mondayOf(event.performance_date);
  const [week, setWeek] = useState(() => clamp(mondayOf(todayInBangkok()), firstWeek, lastWeek));
  const [data, setData] = useState<SongWeek | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let stale = false;
    getSongAvailability(songId, week)
      .then((d) => {
        if (!stale) {
          setData(d);
          setError(null);
        }
      })
      .catch((err: unknown) => {
        if (!stale) setError(err instanceof ApiError ? availabilityErrorMessage(err.code) : "โหลดเวลาว่างไม่สำเร็จ");
      });
    return () => {
      stale = true;
    };
  }, [songId, week]);

  const loaded = data !== null && data.week_start === week;

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">เวลาว่างของผู้เล่น</h2>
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
          <span className="min-w-32 text-center text-sm">{formatWeek(week)}</span>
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
        <p className="py-4 text-center text-muted-foreground">กำลังโหลดเวลาว่าง...</p>
      ) : data.players.length === 0 ? (
        <p className="rounded-xl border border-dashed p-4 text-center text-sm text-muted-foreground">
          ยังไม่มีคนเล่นในเพลงนี้
        </p>
      ) : (
        <WeekView data={data} event={event} />
      )}
    </section>
  );
}

function WeekView({ data, event }: { data: SongWeek; event: ClubEvent }) {
  const missing = data.players.filter((p) => p.submitted_at === null);
  const days = data.players[0].days.map((d) => d.date);
  // Saturday and Sunday only for events that allow weekend rehearsals: free
  // time on other weekends is someone's, but not usable for this event.
  const shownDays = days.filter((d) => !isWeekend(d) || event.weekend_rehearsals);

  // One time axis for the shown days: whole hours around everyone's free time.
  const all = data.players.flatMap((p) => p.days.filter((d) => shownDays.includes(d.date)).flatMap((d) => d.ranges));
  let from = all.length ? Math.min(...all.map((r) => toMinutes(r.start))) : 17 * 60;
  let to = all.length ? Math.max(...all.map((r) => toMinutes(r.end))) : 21 * 60;
  from = Math.floor(from / 60) * 60;
  to = Math.ceil(to / 60) * 60;
  if (to - from < 4 * 60) to = Math.min(24 * 60, from + 4 * 60);

  return (
    <div className="flex flex-col gap-3">
      <p className={missing.length ? "text-sm text-destructive" : "text-sm text-muted-foreground"}>
        {missing.length
          ? `ยังไม่ส่งสัปดาห์นี้ (${missing.length}/${data.players.length}): ${missing.map((p) => p.nickname).join(", ")}`
          : `ส่งครบทุกคนแล้ว (${data.players.length} คน)`}
      </p>

      {shownDays.map((day) => {
        const outside = day < event.rehearsal_start_date || day > event.performance_date;
        const rows = data.players.map((p) => ({ player: p, ranges: p.days.find((d) => d.date === day)?.ranges ?? [] }));
        const windows = everyoneFree(rows.map((r) => r.ranges), from, to);
        return (
          <div key={day} className={outside ? "rounded-xl border p-3 opacity-60" : "rounded-xl border p-3"}>
            <div className="mb-2 flex flex-wrap items-center justify-between gap-1">
              <span className="font-medium">{formatDay(day, true)}</span>
              {outside ? (
                <span className="text-xs text-muted-foreground">นอกช่วงซ้อม</span>
              ) : (
                <span className={windows.length ? "text-xs text-primary" : "text-xs text-muted-foreground"}>
                  {windows.length
                    ? `ว่างครบทุกคน: ${windows.map((w) => `${toClock(w.start)}–${toClock(w.end)}`).join(", ")}`
                    : "ไม่มีช่วงที่ว่างครบทุกคน 1.5 ชม."}
                </span>
              )}
            </div>

            <Axis from={from} to={to} />
            <HeatRow rows={rows.map((r) => r.ranges)} from={from} to={to} />
            <ul className="mt-1 flex flex-col gap-1">
              {rows.map(({ player, ranges }) => (
                <li key={player.user_id} className="flex items-center gap-2">
                  <span className="flex w-16 shrink-0 items-center gap-1 truncate text-xs">
                    <span className="truncate">{player.nickname}</span>
                  </span>
                  <Track ranges={ranges} from={from} to={to} />
                </li>
              ))}
            </ul>
            {rows.some((r) => r.player.status !== "ACTIVE") && (
              <div className="mt-2 flex flex-wrap gap-1">
                {rows
                  .filter((r) => r.player.status !== "ACTIVE")
                  .map((r) => (
                    <Badge key={r.player.user_id} variant="secondary">
                      {r.player.nickname} · {statusLabels[r.player.status]}
                    </Badge>
                  ))}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

// Labels for the whole hours between from and to, above the bars.
function Axis({ from, to }: { from: number; to: number }) {
  const hours: number[] = [];
  for (let m = from; m <= to; m += 60) hours.push(m);
  const step = hours.length > 7 ? 2 : 1; // keep labels readable on a phone
  return (
    <div className="flex items-center gap-2">
      <span className="w-16 shrink-0" />
      <div className="relative h-4 flex-1 text-[10px] text-muted-foreground">
        {hours.map((m, i) =>
          i % step === 0 ? (
            <span key={m} className="absolute -translate-x-1/2" style={{ left: `${pct(m, from, to)}%` }}>
              {m / 60}
            </span>
          ) : null,
        )}
      </div>
    </div>
  );
}

// How many players are free in each half hour (darker = more people).
function HeatRow({ rows, from, to }: { rows: TimeRange[][]; from: number; to: number }) {
  const slots: { start: number; free: number }[] = [];
  for (let t = from; t < to; t += SLOT) slots.push({ start: t, free: rows.filter((rs) => covers(rs, t)).length });
  return (
    <div className="flex items-center gap-2">
      <span className="w-16 shrink-0 text-xs text-muted-foreground">รวม</span>
      <div className="flex h-4 flex-1 overflow-hidden rounded">
        {slots.map((s) => (
          <div
            key={s.start}
            className="h-full flex-1 bg-primary"
            style={{ opacity: s.free === 0 ? 0.06 : 0.15 + 0.85 * (s.free / rows.length) }}
            title={`${toClock(s.start)} ว่าง ${s.free}/${rows.length} คน`}
          />
        ))}
      </div>
    </div>
  );
}

function Track({ ranges, from, to }: { ranges: TimeRange[]; from: number; to: number }) {
  return (
    <div className="relative h-4 flex-1 rounded bg-muted">
      {ranges.map((r) => {
        const s = Math.max(from, toMinutes(r.start));
        const e = Math.min(to, toMinutes(r.end));
        return (
          <div
            key={r.start}
            className="absolute inset-y-0 rounded bg-primary/70"
            style={{ left: `${pct(s, from, to)}%`, width: `${pct(e, from, to) - pct(s, from, to)}%` }}
            title={`${r.start}–${r.end}`}
          />
        );
      })}
    </div>
  );
}

function pct(m: number, from: number, to: number): number {
  return ((m - from) / (to - from)) * 100;
}

function covers(ranges: TimeRange[], t: number): boolean {
  return ranges.some((r) => toMinutes(r.start) <= t && t + SLOT <= toMinutes(r.end));
}

/** Stretches of at least one rehearsal (1.5 h) when every player is free. */
function everyoneFree(rows: TimeRange[][], from: number, to: number): { start: number; end: number }[] {
  const out: { start: number; end: number }[] = [];
  let start: number | null = null;
  for (let t = from; t <= to; t += SLOT) {
    const free = t < to && rows.every((rs) => covers(rs, t));
    if (free && start === null) start = t;
    if (!free && start !== null) {
      if (t - start >= SESSION) out.push({ start, end: t });
      start = null;
    }
  }
  return out;
}

function clamp(week: string, first: string, last: string): string {
  if (week < first) return first;
  if (week > last) return last;
  return week;
}
