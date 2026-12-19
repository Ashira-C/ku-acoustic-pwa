"use client";

import { ChevronLeftIcon, ChevronRightIcon, CopyIcon, PlusIcon, XIcon } from "lucide-react";
import Link from "next/link";
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { CopyDayDialog } from "@/components/availability/copy-day-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ApiError } from "@/lib/api";
import {
  addDays,
  availabilityErrorMessage,
  formatWeek,
  getMyWeek,
  isWeekend,
  saveMyWeek,
  toClock,
  toMinutes,
  type TimeRange,
  type Week,
} from "@/lib/availability";
import { formatDay, formatDeadline } from "@/lib/events";

// Times are picked in half hours between 06:00 and 24:00 (the API's rule).
const FIRST = 6 * 60;
const LAST = 24 * 60;
const STEP = 30;
const TIMES: string[] = [];
for (let m = FIRST; m <= LAST; m += STEP) TIMES.push(toClock(m));

// The form keeps each day's ranges by date (unsaved changes live here).
type Draft = Record<string, TimeRange[]>;

/**
 * My free time, one week (Monday–Sunday) at a time. One set of free time is
 * shared by every event; a day without ranges means "not free". A week can be
 * changed until Monday 06:00, when its rehearsal schedule is made.
 */
export default function AvailabilityPage() {
  const [week, setWeek] = useState<Week | null>(null);
  const [draft, setDraft] = useState<Draft>({});
  const [loadError, setLoadError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [copyFrom, setCopyFrom] = useState<string | null>(null);

  // First visit: this week, or next week if this one is already locked
  // (from Monday 06:00 people fill in the coming week).
  useEffect(() => {
    let stale = false;
    getMyWeek()
      .then(async (w) => {
        const shown = w.locked ? await getMyWeek(addDays(w.week_start, 7)) : w;
        if (!stale) show(shown);
      })
      .catch((err: unknown) => {
        if (!stale) setLoadError(err instanceof ApiError ? availabilityErrorMessage(err.code) : "โหลดเวลาว่างไม่สำเร็จ");
      })
      .finally(() => {
        if (!stale) setLoading(false);
      });
    return () => {
      stale = true;
    };
  }, []);

  function show(w: Week) {
    setWeek(w);
    setDraft(Object.fromEntries(w.days.map((d) => [d.date, d.ranges])));
  }

  const dirty = week !== null && week.days.some((d) => !sameRanges(d.ranges, draft[d.date] ?? []));

  async function goTo(weekStart: string) {
    if (dirty && !window.confirm("มีการแก้ไขที่ยังไม่บันทึก ต้องการไปสัปดาห์อื่นโดยไม่บันทึก?")) return;
    setLoading(true);
    try {
      show(await getMyWeek(weekStart));
    } catch (err) {
      toast.error(err instanceof ApiError ? availabilityErrorMessage(err.code) : "โหลดเวลาว่างไม่สำเร็จ");
    } finally {
      setLoading(false);
    }
  }

  async function copyLastWeek() {
    if (!week) return;
    try {
      const prev = await getMyWeek(addDays(week.week_start, -7));
      // Same weekday of last week → this week.
      setDraft(Object.fromEntries(week.days.map((d, i) => [d.date, prev.days[i]?.ranges ?? []])));
      toast.success("ใช้เวลาว่างแบบสัปดาห์ที่แล้ว ตรวจแล้วกดบันทึก");
    } catch (err) {
      toast.error(err instanceof ApiError ? availabilityErrorMessage(err.code) : "โหลดสัปดาห์ที่แล้วไม่สำเร็จ");
    }
  }

  async function save() {
    if (!week) return;
    const bad = Object.entries(draft).find(([, rs]) => rs.some((r) => toMinutes(r.end) <= toMinutes(r.start)));
    if (bad) {
      toast.error(`${formatDay(bad[0], true)}: เวลาจบต้องหลังเวลาเริ่ม`);
      return;
    }
    setSaving(true);
    try {
      const days = week.days.map((d) => ({ date: d.date, ranges: draft[d.date] ?? [] }));
      show(await saveMyWeek(week.week_start, days));
      toast.success("บันทึกเวลาว่างแล้ว");
    } catch (err) {
      toast.error(err instanceof ApiError ? availabilityErrorMessage(err.code) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
    } finally {
      setSaving(false);
    }
  }

  function setDay(date: string, ranges: TimeRange[]) {
    setDraft((d) => ({ ...d, [date]: ranges }));
  }

  if (loadError) {
    return (
      <main className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
        <p>{loadError}</p>
        <Button variant="outline" asChild>
          <Link href="/">กลับหน้าแรก</Link>
        </Button>
      </main>
    );
  }
  if (!week) {
    return <p className="py-10 text-center text-muted-foreground">กำลังโหลด...</p>;
  }

  const days = week.days.map((d) => d.date);
  const anyRequired = week.days.some((d) => d.required);

  return (
    <main className="mx-auto flex w-full max-w-2xl flex-1 flex-col gap-4 p-4 pb-28 sm:p-6 sm:pb-28">
      <div className="flex flex-col gap-1">
        <Link href="/" className="text-sm text-muted-foreground hover:underline">
          ← หน้าแรก
        </Link>
        <h1 className="text-2xl font-semibold">เวลาว่างของฉัน</h1>
        <p className="text-sm text-muted-foreground">
          กรอกช่วงที่ว่างซ้อมของแต่ละวัน วันที่ไม่กรอกถือว่าไม่ว่าง · ใช้กับทุกงาน · แก้ได้ถึงวันจันทร์ 06:00 ของสัปดาห์นั้น
        </p>
      </div>

      {week.events.length > 0 ? (
        <div className="rounded-xl border p-3 text-sm">
          <p className="font-medium">งานที่ต้องกรอกเวลาว่าง</p>
          <ul className="mt-1 flex flex-col gap-0.5 text-muted-foreground">
            {week.events.map((e) => (
              <li key={e.event_id}>
                <Link href={`/events/${e.event_id}`} className="text-foreground hover:underline">
                  {e.title}
                </Link>{" "}
                · {formatDay(e.rehearsal_start_date)} – {formatDay(e.performance_date)}
                {e.weekend_rehearsals && " · ซ้อมเสาร์–อาทิตย์ด้วย"}
              </li>
            ))}
          </ul>
        </div>
      ) : (
        <p className="rounded-xl border border-dashed p-3 text-center text-sm text-muted-foreground">
          ตอนนี้ยังไม่มีงานที่คุณต้องกรอก (จะมีเมื่อทีมบริหารประกาศเพลงที่คุณเล่น) แต่กรอกไว้ล่วงหน้าได้
        </p>
      )}

      {/* Week picker */}
      <div className="flex items-center justify-between gap-2">
        <Button variant="ghost" size="icon" aria-label="สัปดาห์ก่อน" disabled={loading} onClick={() => goTo(addDays(week.week_start, -7))}>
          <ChevronLeftIcon />
        </Button>
        <div className="flex flex-col items-center">
          <span className="font-medium">{formatWeek(week.week_start)}</span>
          <span className="text-xs text-muted-foreground">
            {week.locked
              ? "จัดตารางแล้ว แก้ไม่ได้"
              : week.submitted_at
                ? `ส่งแล้ว ${formatDeadline(week.submitted_at)}`
                : anyRequired
                  ? "ยังไม่ส่งสัปดาห์นี้"
                  : "ยังไม่ได้กรอก"}
          </span>
        </div>
        <Button variant="ghost" size="icon" aria-label="สัปดาห์ถัดไป" disabled={loading} onClick={() => goTo(addDays(week.week_start, 7))}>
          <ChevronRightIcon />
        </Button>
      </div>

      {!week.locked && (
        <Button variant="outline" size="sm" className="self-start" onClick={copyLastWeek}>
          ใช้แบบสัปดาห์ที่แล้ว
        </Button>
      )}

      <ul className="flex flex-col gap-3">
        {week.days.map((d) => (
          <DayCard
            key={d.date}
            date={d.date}
            required={d.required}
            ranges={draft[d.date] ?? []}
            locked={week.locked}
            onChange={(rs) => setDay(d.date, rs)}
            onCopy={() => setCopyFrom(d.date)}
          />
        ))}
      </ul>

      {!week.locked && (
        <div className="fixed inset-x-0 bottom-0 border-t bg-background/95 p-3 backdrop-blur">
          <div className="mx-auto flex max-w-2xl items-center gap-3">
            <span className="flex-1 text-sm text-muted-foreground">
              {dirty ? "มีการแก้ไขที่ยังไม่บันทึก" : week.submitted_at ? "บันทึกแล้ว" : "กดบันทึกเพื่อส่งสัปดาห์นี้"}
            </span>
            <Button onClick={save} disabled={saving || (!dirty && week.submitted_at !== null)}>
              {saving ? "กำลังบันทึก..." : "บันทึกสัปดาห์นี้"}
            </Button>
          </div>
        </div>
      )}

      <CopyDayDialog
        from={copyFrom}
        days={days}
        onClose={() => setCopyFrom(null)}
        onCopy={(to) => {
          if (copyFrom) {
            const ranges = draft[copyFrom] ?? [];
            setDraft((dr) => ({ ...dr, ...Object.fromEntries(to.map((day) => [day, ranges])) }));
          }
          setCopyFrom(null);
        }}
      />
    </main>
  );
}

function DayCard({
  date,
  required,
  ranges,
  locked,
  onChange,
  onCopy,
}: {
  date: string;
  required: boolean;
  ranges: TimeRange[];
  locked: boolean;
  onChange: (ranges: TimeRange[]) => void;
  onCopy: () => void;
}) {
  // Weekend days nobody needs stay quieter (normally no weekend rehearsals).
  const quiet = isWeekend(date) && !required && ranges.length === 0;

  function update(i: number, patch: Partial<TimeRange>) {
    onChange(ranges.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  }

  function add() {
    // Start where the last range ends (or 17:00), two hours long.
    const start = ranges.length ? Math.min(toMinutes(ranges[ranges.length - 1].end), LAST - STEP) : 17 * 60;
    onChange([...ranges, { start: toClock(start), end: toClock(Math.min(start + 120, LAST)) }]);
  }

  return (
    <li className={quiet ? "rounded-xl border border-dashed p-3" : "rounded-xl border p-3"}>
      <div className="flex items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className={quiet ? "font-medium text-muted-foreground" : "font-medium"}>{formatDay(date, true)}</span>
          {required && <Badge variant="secondary">ต้องกรอก</Badge>}
        </div>
        {!locked && ranges.length > 0 && (
          <Button variant="ghost" size="sm" onClick={onCopy}>
            <CopyIcon data-icon="inline-start" />
            คัดลอกไปวันอื่น
          </Button>
        )}
      </div>

      {ranges.length === 0 ? (
        <p className="mt-1 text-sm text-muted-foreground">ไม่ว่าง</p>
      ) : (
        <ul className="mt-2 flex flex-col gap-2">
          {ranges.map((r, i) => {
            const bad = toMinutes(r.end) <= toMinutes(r.start);
            return (
              <li key={i} className="flex items-center gap-2">
                <TimeSelect label="เวลาเริ่ม" value={r.start} disabled={locked} options={TIMES.slice(0, -1)} onChange={(v) => update(i, { start: v })} />
                <span className="text-muted-foreground">–</span>
                <TimeSelect label="เวลาจบ" value={r.end} disabled={locked} options={TIMES.slice(1)} invalid={bad} onChange={(v) => update(i, { end: v })} />
                {!locked && (
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label="ลบช่วงเวลานี้"
                    onClick={() => onChange(ranges.filter((_, j) => j !== i))}
                  >
                    <XIcon />
                  </Button>
                )}
              </li>
            );
          })}
        </ul>
      )}

      {!locked && (
        <Button variant="outline" size="sm" className="mt-2" onClick={add}>
          <PlusIcon data-icon="inline-start" />
          เพิ่มช่วงเวลา
        </Button>
      )}
    </li>
  );
}

// A native select: on phones it opens the system picker.
function TimeSelect({
  label,
  value,
  options,
  disabled,
  invalid,
  onChange,
}: {
  label: string;
  value: string;
  options: string[];
  disabled: boolean;
  invalid?: boolean;
  onChange: (v: string) => void;
}) {
  return (
    <select
      aria-label={label}
      aria-invalid={invalid || undefined}
      value={value}
      disabled={disabled}
      onChange={(e) => onChange(e.target.value)}
      className="h-9 rounded-md border bg-background px-2 text-sm tabular-nums disabled:opacity-60 aria-invalid:border-destructive aria-invalid:text-destructive"
    >
      {options.map((t) => (
        <option key={t} value={t}>
          {t}
        </option>
      ))}
    </select>
  );
}

function sameRanges(a: TimeRange[], b: TimeRange[]): boolean {
  return a.length === b.length && a.every((r, i) => r.start === b[i].start && r.end === b[i].end);
}
