// Song calls (/api/v1/events/:id/songs, /api/v1/songs/:id). Types mirror the
// Go API in api/internal/song. Every write answers with the event's whole
// song list.

import type { MemberStatus } from "./members";
import { authRequest } from "./session";

export type Player = {
  user_id: string;
  nickname: string;
  name: string;
  status: MemberStatus; // account status now (people who left stay listed)
};

export type Song = {
  id: string;
  event_id: string;
  title: string;
  artist: string | null;
  important: boolean; // importance mark: more rehearsals (Phase 5)
  parts: { part_id: string; part_name: string; players: Player[] }[]; // only parts with players, club order
  people_count: number;
};

export type SongList = {
  event_id: string;
  published: boolean;
  published_at: string | null;
  songs: Song[]; // empty for members until published
};

export type SongInput = { title: string; artist: string; important: boolean };

// Only the fields that are sent change; "" clears the artist.
export type SongChange = Partial<SongInput>;

export type Assignment = { user_id: string; part_id: string };

const json = (body: unknown): RequestInit => ({ body: JSON.stringify(body) });

export function listSongs(eventId: string): Promise<SongList> {
  return authRequest<SongList>(`/events/${eventId}/songs`);
}

export function getSong(id: string): Promise<Song> {
  return authRequest<Song>(`/songs/${id}`);
}

export function createSong(eventId: string, input: SongInput): Promise<SongList> {
  return authRequest<SongList>(`/events/${eventId}/songs`, { method: "POST", ...json(input) });
}

export function updateSong(id: string, change: SongChange): Promise<SongList> {
  return authRequest<SongList>(`/songs/${id}`, { method: "PATCH", ...json(change) });
}

export function deleteSong(id: string): Promise<SongList> {
  return authRequest<SongList>(`/songs/${id}`, { method: "DELETE" });
}

/** Replaces who plays which part ([] takes everyone off the song). */
export function setSongPlayers(id: string, players: Assignment[]): Promise<SongList> {
  return authRequest<SongList>(`/songs/${id}/players`, { method: "PUT", ...json({ players }) });
}

/** Announce the song list to members, or hide it again. */
export function publishSongs(eventId: string, published: boolean): Promise<SongList> {
  return authRequest<SongList>(`/events/${eventId}/songs/publication`, { method: "PUT", ...json({ published }) });
}

/** Thai message for an error from the song API. */
export function songErrorMessage(code: string, apiMessage: string): string {
  switch (code) {
    case "invalid_input":
      return invalidInputMessage(apiMessage);
    case "not_found":
      return "ไม่พบงานนี้ (อาจถูกยกเลิกไปแล้ว)";
    case "song_not_found":
      return "ไม่พบเพลงนี้ (อาจถูกลบไปแล้ว) ลองโหลดหน้าใหม่";
    case "event_cancelled":
      return "งานนี้ถูกยกเลิกแล้ว ต้องกู้คืนงานก่อน";
    case "not_signed_up":
      return "มีคนที่ไม่ได้สมัครงานนี้ในพาร์ทนั้น ลองโหลดหน้าใหม่";
    case "member_inactive":
      return "มีสมาชิกที่ไม่ได้อยู่ในสถานะใช้งาน เพิ่มเข้าเพลงไม่ได้";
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
  switch (apiMessage.split(": ")[0]) {
    case "title":
      return "กรอกชื่อเพลง (ไม่เกิน 150 ตัวอักษร)";
    case "artist":
      return "ชื่อศิลปินยาวเกิน 100 ตัวอักษร";
    case "players":
      return "จัดคนเล่นได้ไม่เกิน 40 ตำแหน่งต่อเพลง";
    default:
      return "ข้อมูลไม่ถูกต้อง";
  }
}
