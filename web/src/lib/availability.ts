// Free-time calls (/api/v1/availability/me, /api/v1/songs/:id/availability).
// Types mirror the Go API in api/internal/availability. A week runs Monday to
// Sunday; ?week= may be any day in it. Times are "HH:MM" ("24:00" = end of day).

import type { MemberStatus } from "./members";
import { authRequest } from "./session";

export type TimeRange = { start: string; end: string };

export type DayRanges = { date: string; ranges: TimeRange[] };

export type PlayerWeek = {
  user_id: string;
  nickname: string;
  name: string;
  status: MemberStatus;
  submitted_at: string | null; // null = has not sent this week yet
  days: DayRanges[]; // 7 days, Monday first
};

export type SongWeek = {
  song_id: string;
  event_id: string;
  title: string;
  week_start: string;
  players: PlayerWeek[];
};

export type Day = {
  date: string;
  // Inside the rehearsal dates of an event whose announced songs I play in
  // (Saturday/Sunday only for events that allow weekend rehearsals).
  required: boolean;
  ranges: TimeRange[];
};

export type EventWindow = {
  event_id: string;
  title: string;
  rehearsal_start_date: string;
  performance_date: string;
  weekend_rehearsals: boolean;
};

export type Week = {
  week_start: string;
  locked: boolean; // the week's schedule is made (Monday 06:00): read only
  submitted_at: string | null;
  days: Day[]; // 7 days, Monday first
  events: EventWindow[]; // upcoming events I must fill in free time for
};

/** My free time for the week containing `week` (omit: this week, Bangkok time). */
export function getMyWeek(week?: string): Promise<Week> {
  return authRequest<Week>(`/availability/me${week ? `?week=${week}` : ""}`);
}

/** Saves the whole week; days not sent are "not free". */
export function saveMyWeek(week: string, days: DayRanges[]): Promise<Week> {
  return authRequest<Week>(`/availability/me?week=${week}`, { method: "PUT", body: JSON.stringify({ days }) });
}

/** Management team: when each player of a song is free during one week. */
export function getSongAvailability(songId: string, week: string): Promise<SongWeek> {
  return authRequest<SongWeek>(`/songs/${songId}/availability?week=${week}`);
}

// --- Weeks and times (calendar days as YYYY-MM-DD, read in UTC so they never
// shift on a device in another time zone) ---

export function addDays(day: string, n: number): string {
  const d = new Date(`${day}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + n);
  return d.toISOString().slice(0, 10);
}

/** The Monday of the week a day falls in. */
export function mondayOf(day: string): string {
  const back = (new Date(`${day}T00:00:00Z`).getUTCDay() + 6) % 7; // Monday 0 ... Sunday 6
  return addDays(day, -back);
}

export function isWeekend(day: string): boolean {
  const wd = new Date(`${day}T00:00:00Z`).getUTCDay();
  return wd === 0 || wd === 6;
}

/** "17:30" → minutes after midnight. */
export function toMinutes(clock: string): number {
  const [h, m] = clock.split(":").map(Number);
  return h * 60 + m;
}

/** Minutes after midnight → "17:30". */
export function toClock(minutes: number): string {
  return `${String(Math.floor(minutes / 60)).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;
}

const weekRangeFormat = new Intl.DateTimeFormat("th-TH", { timeZone: "UTC", day: "numeric", month: "short" });

/** "11 ม.ค. – 17 ม.ค." */
export function formatWeek(weekStart: string): string {
  const d = (day: string) => weekRangeFormat.format(new Date(`${day}T00:00:00Z`));
  return `${d(weekStart)} – ${d(addDays(weekStart, 6))}`;
}

/** Thai message for an error from the availability API. */
export function availabilityErrorMessage(code: string): string {
  switch (code) {
    case "song_not_found":
      return "ไม่พบเพลงนี้ (อาจถูกลบไปแล้ว)";
    case "week_locked":
      return "สัปดาห์นี้จัดตารางแล้ว แก้เวลาว่างไม่ได้";
    case "member_inactive":
      return "บัญชีของคุณไม่ได้อยู่ในสถานะใช้งาน";
    case "invalid_input":
      return "ข้อมูลเวลาว่างไม่ถูกต้อง (เวลาจบต้องหลังเวลาเริ่ม ระหว่าง 06:00–24:00)";
    case "forbidden":
      return "คุณไม่มีสิทธิ์ดูข้อมูลนี้";
    case "network_error":
      return "เชื่อมต่อเซิร์ฟเวอร์ไม่สำเร็จ ลองอีกครั้ง";
    default:
      return "เกิดข้อผิดพลาด ลองอีกครั้ง";
  }
}
