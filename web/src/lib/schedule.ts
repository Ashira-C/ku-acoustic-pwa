// Rehearsal schedule calls (/api/v1/events/:id/schedule,
// /api/v1/schedule/weeks/status). Types mirror the Go API in
// api/internal/schedule. A week runs Monday to Sunday; ?week= may be any day
// in it. Times are "HH:MM".

import type { MemberStatus } from "./members";
import { authRequest } from "./session";

export type Person = {
  user_id: string;
  nickname: string;
  name: string;
  status: MemberStatus; // account status now (people who left stay listed)
};

export type Session = {
  id: string;
  date: string; // YYYY-MM-DD
  start: string; // "18:00"
  end: string; // always start + 1.5 hours
  room: { id: string; name: string };
  song: { id: string; title: string; important: boolean };
  players: number; // the song's active players when the schedule was made
  attendees: Person[]; // the players booked for this session
  absent: Person[]; // the song's other players, who cannot come (as when the schedule was made)
};

export type EventWeek = {
  event_id: string;
  week_start: string;
  songs_published: boolean; // members see the schedule only after the announcement
  generated: boolean; // the week's schedule is made (for the whole club)
  generated_at: string | null;
  sessions: Session[]; // sorted by day, then time
};

export type WeekState = "NOT_LOCKED" | "WAITING" | "MISSING" | "GENERATED";

export type IssueKind = "NO_ROOMS" | "SONG_WITHOUT_PLAYERS" | "SONG_UNSCHEDULED";

export type Issue = {
  kind: IssueKind;
  song_id: string | null; // null for NO_ROOMS
  song_title: string | null;
  event_id: string | null;
  event_title: string | null;
};

export type WeekStatus = {
  week_start: string;
  locks_at: string; // Monday 06:00 Bangkok, when the schedule is made
  state: WeekState;
  generated_at: string | null;
  sessions: number;
  issues: Issue[]; // NO_ROOMS first
};

/** One event's rehearsal sessions in the week containing `week`. */
export function getEventSchedule(eventId: string, week: string): Promise<EventWeek> {
  return authRequest<EventWeek>(`/events/${eventId}/schedule?week=${week}`);
}

/** Management team: was the week's schedule made, and what went wrong. */
export function getWeekStatus(week?: string): Promise<WeekStatus> {
  return authRequest<WeekStatus>(`/schedule/weeks/status${week ? `?week=${week}` : ""}`);
}

/** Thai message for an error from the schedule API. */
export function scheduleErrorMessage(code: string): string {
  switch (code) {
    case "not_found":
      return "ไม่พบงานนี้ (อาจถูกยกเลิกไปแล้ว)";
    case "invalid_input":
      return "สัปดาห์ไม่ถูกต้อง";
    case "forbidden":
      return "คุณไม่มีสิทธิ์ดูข้อมูลนี้";
    case "network_error":
      return "เชื่อมต่อเซิร์ฟเวอร์ไม่สำเร็จ ลองอีกครั้ง";
    default:
      return "เกิดข้อผิดพลาด ลองอีกครั้ง";
  }
}

// --- Scheduler settings (/api/v1/schedule/settings) ---

export type ScheduleSettings = {
  weights: { availability: number; mark: number; fairness: number; practiced: number };
  thresholds: { normal: number; important: number }; // share of a song's players who must be free (0.5–1)
  limits: { per_week: number; per_day: number }; // most sessions a song gets
};

export type ScheduleSettingsView = {
  settings: ScheduleSettings; // the values in use
  defaults: ScheduleSettings;
  customized: boolean; // false = the defaults apply
  updated_at: string | null;
};

/** Management team: the scheduler's settings and their defaults. */
export function getScheduleSettings(): Promise<ScheduleSettingsView> {
  return authRequest<ScheduleSettingsView>("/schedule/settings");
}

/** ADMIN: replaces every setting. */
export function saveScheduleSettings(settings: ScheduleSettings): Promise<ScheduleSettingsView> {
  return authRequest<ScheduleSettingsView>("/schedule/settings", { method: "PUT", body: JSON.stringify(settings) });
}

/** ADMIN: back to the defaults. */
export function resetScheduleSettings(): Promise<ScheduleSettingsView> {
  return authRequest<ScheduleSettingsView>("/schedule/settings", { method: "DELETE" });
}

/**
 * How many of a song's players must be free: the share rounded up, at least
 * one (same rule as the API's Thresholds.MinFree).
 */
export function minFree(share: number, players: number): number {
  return Math.max(1, Math.ceil(share * players - 1e-9));
}

/** Thai message for an error from the settings API ("<field>: <reason>" for invalid_input). */
export function settingsErrorMessage(code: string, apiMessage: string): string {
  if (code !== "invalid_input") return scheduleErrorMessage(code);
  switch (apiMessage.split(": ")[0]) {
    case "weights.availability":
      return "น้ำหนัก \"คนมาได้\" ต้องมากกว่า 0 และไม่เกิน 1000";
    case "weights.mark":
    case "weights.fairness":
    case "weights.practiced":
      return "น้ำหนักต้องอยู่ระหว่าง 0 ถึง 1000";
    case "thresholds.normal":
      return "เกณฑ์เพลงปกติต้องมากกว่า 50% และไม่เกิน 100%";
    case "thresholds.important":
      return "เกณฑ์เพลงสำคัญต้องมากกว่า 50% และไม่สูงกว่าเกณฑ์เพลงปกติ";
    case "limits.per_week":
      return "จำนวนรอบต่อสัปดาห์ต้องอยู่ระหว่าง 1 ถึง 14";
    case "limits.per_day":
      return "จำนวนรอบต่อวันต้องอยู่ระหว่าง 1 ถึง 4 และไม่เกินรอบต่อสัปดาห์";
    default:
      return "ข้อมูลไม่ถูกต้อง";
  }
}
