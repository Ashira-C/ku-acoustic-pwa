// Rehearsal room calls (/api/v1/rooms). Types mirror the Go API in
// api/internal/room. Rooms are never deleted, only made inactive.

import { authRequest } from "./session";

export type Room = { id: string; name: string; active: boolean };

const json = (body: unknown): RequestInit => ({ body: JSON.stringify(body) });

/** Active rooms; includeInactive (management team) lists every room. */
export function listRooms(includeInactive = false): Promise<Room[]> {
  return authRequest<Room[]>(`/rooms${includeInactive ? "?include_inactive=true" : ""}`);
}

export function createRoom(name: string): Promise<Room> {
  return authRequest<Room>("/rooms", { method: "POST", ...json({ name }) });
}

export function updateRoom(id: string, change: { name?: string; active?: boolean }): Promise<Room> {
  return authRequest<Room>(`/rooms/${id}`, { method: "PATCH", ...json(change) });
}

/** Thai message for an error from the room API. */
export function roomErrorMessage(code: string): string {
  switch (code) {
    case "invalid_input":
      return "กรอกชื่อห้อง (ไม่เกิน 50 ตัวอักษร)";
    case "room_name_taken":
      return "มีห้องชื่อนี้อยู่แล้ว";
    case "not_found":
      return "ไม่พบห้องนี้ ลองโหลดหน้าใหม่";
    case "forbidden":
      return "เฉพาะแอดมินเท่านั้นที่จัดการห้องซ้อมได้";
    case "network_error":
      return "เชื่อมต่อเซิร์ฟเวอร์ไม่สำเร็จ ลองอีกครั้ง";
    default:
      return "เกิดข้อผิดพลาด ลองอีกครั้ง";
  }
}
