// Member management calls (/api/v1/users, MANAGER and above).
// Types mirror the Go API in api/internal/user.

import type { Role } from "./session";
import { authRequest } from "./session";

export type MemberStatus = "ACTIVE" | "INACTIVE" | "ALUMNI";

export type PartRef = { id: string; name: string };

export type Member = {
  id: string;
  student_id: string;
  name: string;
  nickname: string;
  role: Role;
  status: MemberStatus;
  linked: boolean; // has signed in and linked a Google account
  parts: PartRef[];
};

export type Part = { id: string; name: string; displayOrder: number };

export type NewMember = {
  student_id: string;
  name: string;
  nickname: string;
  part_ids: string[];
};

// Only the fields that are sent change.
export type MemberChange = Partial<NewMember>;

const json = (body: unknown): RequestInit => ({ body: JSON.stringify(body) });

export function listParts(): Promise<Part[]> {
  return authRequest<Part[]>("/parts");
}

export function listMembers(status?: MemberStatus): Promise<Member[]> {
  const query = status ? `?status=${status}` : "";
  return authRequest<Member[]>(`/users${query}`);
}

export function createMember(input: NewMember): Promise<Member> {
  return authRequest<Member>("/users", { method: "POST", ...json(input) });
}

export function updateMember(id: string, change: MemberChange): Promise<Member> {
  return authRequest<Member>(`/users/${id}`, { method: "PATCH", ...json(change) });
}

export function changeRole(id: string, role: Role): Promise<Member> {
  return authRequest<Member>(`/users/${id}/role`, { method: "PUT", ...json({ role }) });
}

export function changeStatus(id: string, status: MemberStatus): Promise<Member> {
  return authRequest<Member>(`/users/${id}/status`, { method: "PUT", ...json({ status }) });
}

export function unlinkGoogle(id: string): Promise<void> {
  return authRequest<void>(`/users/${id}/google-link`, { method: "DELETE" });
}

/** Thai labels shared by the members pages. */
export const roleLabels: Record<Role, string> = {
  MEMBER: "สมาชิก",
  MANAGER: "ทีมบริหาร",
  ADMIN: "แอดมิน",
};

export const statusLabels: Record<MemberStatus, string> = {
  ACTIVE: "ใช้งานอยู่",
  INACTIVE: "พักการใช้งาน",
  ALUMNI: "ศิษย์เก่า",
};

/** Thai message for an error from the member management API. */
export function memberErrorMessage(code: string, apiMessage: string): string {
  switch (code) {
    case "invalid_input":
      return invalidInputMessage(apiMessage);
    case "unknown_part":
      return "มีพาร์ทที่ไม่มีอยู่ในระบบ ลองโหลดหน้าใหม่";
    case "student_id_taken":
      return "รหัสนิสิตนี้เป็นของสมาชิกคนอื่นแล้ว";
    case "student_id_locked":
      return "แก้รหัสนิสิตไม่ได้ เพราะสมาชิกคนนี้ผูกบัญชี Google แล้ว";
    case "last_admin":
      return "ต้องมีแอดมินที่ใช้งานอยู่อย่างน้อย 1 คน";
    case "cannot_change_own_status":
      return "เปลี่ยนสถานะของตัวเองไม่ได้ ให้ทีมบริหารคนอื่นทำแทน";
    case "cannot_unlink_self":
      return "ยกเลิกการผูกบัญชี Google ของตัวเองไม่ได้";
    case "forbidden":
      return "คุณไม่มีสิทธิ์ทำรายการนี้";
    case "not_found":
      return "ไม่พบสมาชิกคนนี้ (อาจถูกเปลี่ยนไปแล้ว) ลองโหลดหน้าใหม่";
    case "network_error":
      return "เชื่อมต่อเซิร์ฟเวอร์ไม่สำเร็จ ลองอีกครั้ง";
    default:
      return "เกิดข้อผิดพลาด ลองอีกครั้ง";
  }
}

// The API sends "<field>: <reason>" for invalid_input.
function invalidInputMessage(apiMessage: string): string {
  const field = apiMessage.split(":")[0];
  switch (field) {
    case "student_id":
      return "รหัสนิสิตต้องเป็นตัวเลข 10 หลัก";
    case "name":
      return "กรอกชื่อ-นามสกุล (ไม่เกิน 100 ตัวอักษร)";
    case "nickname":
      return "กรอกชื่อเล่น (ไม่เกิน 50 ตัวอักษร)";
    case "part_ids":
      return "เลือกพาร์ทอย่างน้อย 1 พาร์ท";
    default:
      return "ข้อมูลไม่ถูกต้อง";
  }
}
