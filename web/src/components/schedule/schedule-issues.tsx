"use client";

import Link from "next/link";

import type { Issue, WeekStatus } from "@/lib/schedule";

type Props = {
  status: WeekStatus;
  // Show only this event's song issues (Event Detail); omit for all events (home page).
  eventId?: string;
};

/**
 * Management team: tells whether the week's schedule failed or has problems
 * to fix by hand. Renders nothing when everything is fine.
 */
export function ScheduleIssues({ status, eventId }: Props) {
  const issues = status.issues.filter((i) => i.kind === "NO_ROOMS" || !eventId || i.event_id === eventId);
  const unscheduled = issues.filter((i) => i.kind === "SONG_UNSCHEDULED");
  const noPlayers = issues.filter((i) => i.kind === "SONG_WITHOUT_PLAYERS");
  const noRooms = issues.some((i) => i.kind === "NO_ROOMS");

  if (status.state === "MISSING") {
    return (
      <div className="flex flex-col gap-1 rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
        <p className="font-medium">ระบบจัดตารางสัปดาห์นี้ไม่สำเร็จ</p>
        <p>
          ทีมบริหารจัดรอบซ้อมเองได้จากหน้าเพลง (ดู &quot;เวลาว่างของผู้เล่น&quot; ว่าช่วงไหนว่างครบทุกคน) แล้วแจ้งสมาชิก
        </p>
      </div>
    );
  }
  if (status.state === "WAITING") {
    return (
      <p className="rounded-lg bg-muted p-3 text-sm text-muted-foreground">
        กำลังจัดตารางสัปดาห์นี้ (ปกติเสร็จหลังจันทร์ 06:00 ไม่นาน)
      </p>
    );
  }
  if (issues.length === 0) return null;

  return (
    <div className="flex flex-col gap-1.5 rounded-lg border border-destructive/40 p-3 text-sm">
      <p className="font-medium">ตารางสัปดาห์นี้มีเรื่องที่ทีมบริหารต้องดู</p>
      {noRooms && <p>ไม่มีห้องซ้อมที่เปิดใช้งาน ระบบจึงจองรอบซ้อมไม่ได้เลย</p>}
      {unscheduled.length > 0 && (
        <IssueLine
          label="ไม่ได้รอบซ้อม (คนว่างพร้อมกันไม่พอ หรือห้องเต็ม)"
          issues={unscheduled}
          showEvent={!eventId}
        />
      )}
      {noPlayers.length > 0 && <IssueLine label="ยังไม่มีผู้เล่น" issues={noPlayers} showEvent={!eventId} />}
    </div>
  );
}

function IssueLine({ label, issues, showEvent }: { label: string; issues: Issue[]; showEvent: boolean }) {
  return (
    <p>
      <span className="text-muted-foreground">{label}: </span>
      {issues.map((i, n) => (
        <span key={i.song_id}>
          {n > 0 && ", "}
          <Link href={`/songs/${i.song_id}`} className="font-medium hover:underline">
            {i.song_title}
          </Link>
          {showEvent && i.event_title && <span className="text-muted-foreground"> ({i.event_title})</span>}
        </span>
      ))}
    </p>
  );
}
