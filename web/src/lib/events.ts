// Event and sign-up calls (/api/v1/events). Types mirror the Go API in
// api/internal/event and api/internal/signup.
//
// Dates: rehearsal/performance dates are calendar days ("YYYY-MM-DD", no time);
// the sign-up deadline is an instant sent with an offset. "Today" and every
// date shown are in Bangkok time, like the API.

import type { MemberStatus } from "./members";
import { authRequest } from "./session";

export type EventStatus = "ACTIVE" | "CANCELLED";

export type ClubEvent = {
  id: string;
  title: string;
  description: string;
  location: string | null;
  rehearsal_start_date: string; // YYYY-MM-DD
  dress_rehearsal_date: string | null;
  performance_date: string;
  signup_deadline: string; // RFC 3339, e.g. 2027-01-10T23:59:00+07:00
  status: EventStatus;
  weekend_rehearsals: boolean; // Sat–Sun rehearsals allowed (urgent events)
  songs_published_at: string | null; // song list announced to members; null = not yet
  signup_open: boolean; // worked out by the API from the deadline
};

export type EventInput = {
  title: string;
  description: string;
  location: string; // "" = none
  rehearsal_start_date: string;
  dress_rehearsal_date: string; // "" = none
  performance_date: string;
  signup_deadline: string;
  weekend_rehearsals: boolean;
};

// Only the fields that are sent change; "" clears location / dress rehearsal.
export type EventChange = Partial<EventInput>;

export type Signup = {
  user_id: string;
  nickname: string;
  name: string;
  status: MemberStatus; // account status now (people who left stay listed)
  signed_up_at: string;
};

export type SignupList = {
  event_id: string;
  signup_open: boolean;
  parts: { part_id: string; part_name: string; signups: Signup[] }[]; // every club part, in club order
  people_count: number;
  my_part_ids: string[]; // empty = not signed up
  profile_part_ids: string[]; // the parts signing up will use
};

const json = (body: unknown): RequestInit => ({ body: JSON.stringify(body) });

export function listEvents(status?: EventStatus): Promise<ClubEvent[]> {
  const query = status ? `?status=${status}` : "";
  return authRequest<ClubEvent[]>(`/events${query}`);
}

export function getEvent(id: string): Promise<ClubEvent> {
  return authRequest<ClubEvent>(`/events/${id}`);
}

export function createEvent(input: EventInput): Promise<ClubEvent> {
  return authRequest<ClubEvent>("/events", { method: "POST", ...json(input) });
}

export function updateEvent(id: string, change: EventChange): Promise<ClubEvent> {
  return authRequest<ClubEvent>(`/events/${id}`, { method: "PATCH", ...json(change) });
}

export function setEventStatus(id: string, status: EventStatus): Promise<ClubEvent> {
  return authRequest<ClubEvent>(`/events/${id}/status`, { method: "PUT", ...json({ status }) });
}

export function listSignups(eventId: string): Promise<SignupList> {
  return authRequest<SignupList>(`/events/${eventId}/signups`);
}

/** Sign up with the parts in my profile. */
export function signUp(eventId: string): Promise<SignupList> {
  return authRequest<SignupList>(`/events/${eventId}/signup`, { method: "PUT" });
}

export function withdraw(eventId: string): Promise<SignupList> {
  return authRequest<SignupList>(`/events/${eventId}/signup`, { method: "DELETE" });
}

/**
 * Management team: sign a member up. partIds undefined = the member's profile
 * parts; otherwise these parts for this event only.
 */
export function signUpMember(eventId: string, userId: string, partIds?: string[]): Promise<SignupList> {
  const body = partIds === undefined ? {} : json({ part_ids: partIds });
  return authRequest<SignupList>(`/events/${eventId}/signups/${userId}`, { method: "PUT", ...body });
}

export function removeSignup(eventId: string, userId: string): Promise<SignupList> {
  return authRequest<SignupList>(`/events/${eventId}/signups/${userId}`, { method: "DELETE" });
}

// --- Dates (Bangkok time) ---

const BANGKOK = "Asia/Bangkok";

// en-CA formats dates as YYYY-MM-DD, which compares correctly as a string.
const isoDayInBangkok = new Intl.DateTimeFormat("en-CA", {
  timeZone: BANGKOK,
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
});
const timeInBangkok = new Intl.DateTimeFormat("en-GB", {
  timeZone: BANGKOK,
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});

/** Today in Bangkok as YYYY-MM-DD. */
export function todayInBangkok(now = new Date()): string {
  return isoDayInBangkok.format(now);
}

/** An event is upcoming until its performance day is over (Bangkok time). */
export function isUpcoming(e: ClubEvent, today = todayInBangkok()): boolean {
  return e.performance_date >= today;
}

/** Day before a YYYY-MM-DD date (the default sign-up deadline day). */
export function dayBefore(day: string): string {
  const d = new Date(`${day}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() - 1);
  return d.toISOString().slice(0, 10);
}

/** Splits a deadline into the date and time inputs (Bangkok time). */
export function deadlineParts(deadline: string): { date: string; time: string } {
  const d = new Date(deadline);
  return { date: isoDayInBangkok.format(d), time: timeInBangkok.format(d) };
}

/** Joins the date and time inputs into the deadline the API expects. */
export function deadlineValue(date: string, time: string): string {
  return `${date}T${time}:00+07:00`;
}

// th-TH uses the Buddhist year (พ.ศ.), as the club does.
const dayFormat = new Intl.DateTimeFormat("th-TH", { timeZone: "UTC", day: "numeric", month: "short", year: "numeric" });
const weekdayDayFormat = new Intl.DateTimeFormat("th-TH", {
  timeZone: "UTC",
  weekday: "short",
  day: "numeric",
  month: "short",
  year: "numeric",
});
const dateTimeFormat = new Intl.DateTimeFormat("th-TH", {
  timeZone: BANGKOK,
  day: "numeric",
  month: "short",
  year: "numeric",
  hour: "2-digit",
  minute: "2-digit",
});

// A calendar day is read as midnight UTC and shown in UTC, so it never moves
// to the day before or after on a device in another time zone.
export function formatDay(day: string, withWeekday = false): string {
  const d = new Date(`${day}T00:00:00Z`);
  return (withWeekday ? weekdayDayFormat : dayFormat).format(d);
}

export function formatDeadline(deadline: string): string {
  return `${dateTimeFormat.format(new Date(deadline))} น.`;
}

// --- Messages ---

/** Thai message for an error from the event or sign-up API. */
export function eventErrorMessage(code: string, apiMessage: string): string {
  switch (code) {
    case "invalid_input":
      return invalidInputMessage(apiMessage);
    case "not_found":
      return "ไม่พบงานนี้ (อาจถูกยกเลิกไปแล้ว)";
    case "event_cancelled":
      return "งานนี้ถูกยกเลิกแล้ว ต้องกู้คืนงานก่อน";
    case "signup_closed":
      return "ปิดรับสมัครแล้ว ถ้าต้องการเปลี่ยนแปลง ติดต่อทีมบริหาร";
    case "member_inactive":
      return "สมาชิกคนนี้ไม่ได้อยู่ในสถานะใช้งาน";
    case "member_not_found":
      return "ไม่พบสมาชิกคนนี้ ลองโหลดหน้าใหม่";
    case "no_parts":
      return "ยังไม่มีพาร์ทในโปรไฟล์ ติดต่อทีมบริหารให้เพิ่มพาร์ทก่อน";
    case "unknown_part":
      return "มีพาร์ทที่ไม่มีอยู่ในระบบ ลองโหลดหน้าใหม่";
    case "assigned_to_song":
      return "คนนี้ยังเล่นพาร์ทนั้นอยู่ในเพลงของงานนี้ เอาออกจากเพลงก่อน";
    case "forbidden":
      return "คุณไม่มีสิทธิ์ทำรายการนี้";
    case "network_error":
      return "เชื่อมต่อเซิร์ฟเวอร์ไม่สำเร็จ ลองอีกครั้ง";
    default:
      return "เกิดข้อผิดพลาด ลองอีกครั้ง";
  }
}

// The API sends "<field>: <reason>" for invalid_input.
function invalidInputMessage(apiMessage: string): string {
  const [field, reason = ""] = apiMessage.split(": ");
  switch (field) {
    case "title":
      return "กรอกชื่องาน (ไม่เกิน 100 ตัวอักษร)";
    case "description":
      return "รายละเอียดยาวเกิน 2,000 ตัวอักษร";
    case "location":
      return "สถานที่ยาวเกิน 200 ตัวอักษร";
    case "rehearsal_start_date":
      return "วันเริ่มซ้อมไม่ถูกต้อง";
    case "performance_date":
      return reason.includes("after") ? "วันแสดงต้องไม่ก่อนวันเริ่มซ้อม" : "วันแสดงไม่ถูกต้อง";
    case "dress_rehearsal_date":
      return "วันซ้อมใหญ่ต้องอยู่ระหว่างวันเริ่มซ้อมกับวันแสดง";
    case "signup_deadline":
      if (reason.includes("future")) return "วันปิดรับสมัครต้องอยู่ในอนาคต";
      if (reason.includes("rehearsal")) return "ต้องปิดรับสมัครก่อนเริ่มซ้อม (ไม่เกิน 00:00 ของวันเริ่มซ้อม)";
      return "วันเวลาปิดรับสมัครไม่ถูกต้อง";
    case "part_ids":
      return "เลือกพาร์ทอย่างน้อย 1 พาร์ท";
    default:
      return "ข้อมูลไม่ถูกต้อง";
  }
}
