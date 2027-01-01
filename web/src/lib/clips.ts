// Practice clip and comment calls (/api/v1/songs/:id/clips, /api/v1/clips/:id,
// /api/v1/comments/:id). Types mirror the Go API in api/internal/clip. Clip
// writes answer with the song's whole clip list, comment writes with the
// clip's whole comment list.

import type { MemberStatus } from "./members";
import { authRequest } from "./session";

export type Person = {
  user_id: string;
  nickname: string;
  name: string;
  status: MemberStatus; // account status now (clips and comments stay after someone leaves)
};

export type Clip = {
  id: string;
  song_id: string;
  type: "LINK" | "UPLOAD";
  url: string | null; // LINK: always an https link
  note: string | null;
  recorded_on: string; // YYYY-MM-DD, the day it was recorded
  uploaded_by: Person;
  created_at: string;
  comment_count: number;
  can_delete: boolean; // worked out by the API for me
};

export type ClipList = { song_id: string; clips: Clip[] }; // newest recording first

export type LinkInput = { url: string; note: string; recorded_on: string };

export type ClipComment = {
  id: string;
  clip_id: string;
  author: Person;
  content: string;
  created_at: string;
  edited_at: string | null;
  can_edit: boolean;
  can_delete: boolean;
};

export type CommentList = { clip_id: string; comments: ClipComment[] }; // oldest first

export const MAX_NOTE = 200;
export const MAX_COMMENT = 1000;
const MAX_URL = 1000;

const json = (body: unknown): RequestInit => ({ body: JSON.stringify(body) });

export function listClips(songId: string): Promise<ClipList> {
  return authRequest<ClipList>(`/songs/${songId}/clips`);
}

export function addClipLink(songId: string, input: LinkInput): Promise<ClipList> {
  return authRequest<ClipList>(`/songs/${songId}/clips`, { method: "POST", ...json(input) });
}

export function deleteClip(id: string): Promise<ClipList> {
  return authRequest<ClipList>(`/clips/${id}`, { method: "DELETE" });
}

export function listComments(clipId: string): Promise<CommentList> {
  return authRequest<CommentList>(`/clips/${clipId}/comments`);
}

export function addComment(clipId: string, content: string): Promise<CommentList> {
  return authRequest<CommentList>(`/clips/${clipId}/comments`, { method: "POST", ...json({ content }) });
}

export function editComment(id: string, content: string): Promise<CommentList> {
  return authRequest<CommentList>(`/comments/${id}`, { method: "PATCH", ...json({ content }) });
}

export function deleteComment(id: string): Promise<CommentList> {
  return authRequest<CommentList>(`/comments/${id}`, { method: "DELETE" });
}

// --- Links ---

/**
 * Turns what was pasted into a link the API accepts, or null. Phones often
 * share "title + link" together, so the first link in the text is used; a link
 * typed without https:// gets one.
 */
export function cleanLink(pasted: string): string | null {
  const text = pasted.trim();
  const found = text.match(/https?:\/\/\S+/i)?.[0] ?? `https://${text}`;
  if (/\s/.test(found)) return null;
  try {
    const url = new URL(found.replace(/^http:/i, "https:"));
    if (!url.hostname.includes(".") || url.username || url.password) return null;
    return url.href.length <= MAX_URL ? url.href : null;
  } catch {
    return null;
  }
}

const SITES: [domain: string, label: string][] = [
  ["youtube.com", "YouTube"],
  ["youtu.be", "YouTube"],
  ["drive.google.com", "Google Drive"],
  ["facebook.com", "Facebook"],
  ["fb.watch", "Facebook"],
  ["instagram.com", "Instagram"],
  ["tiktok.com", "TikTok"],
];

/** Where a link goes, so people know before they tap (its host if unknown). */
export function siteName(link: string): string {
  const host = new URL(link).hostname.replace(/^www\./, "");
  return SITES.find(([d]) => host === d || host.endsWith(`.${d}`))?.[1] ?? host;
}

/**
 * The player address of a YouTube link, or null for anything else (including
 * channels and playlists). Uses the no-cookie domain, and only ever the video
 * ID and start time, never the rest of the pasted link.
 */
export function youtubeEmbed(link: string): string | null {
  const url = new URL(link);
  const host = url.hostname.replace(/^(www|m|music)\./, "");
  const [first, second] = url.pathname.split("/").filter(Boolean);
  let id: string | null | undefined;
  if (host === "youtu.be") {
    id = first;
  } else if (host === "youtube.com") {
    id = first === "watch" ? url.searchParams.get("v") : ["shorts", "live", "embed"].includes(first) ? second : null;
  }
  if (!id || !/^[\w-]{11}$/.test(id)) return null;
  const start = seconds(url.searchParams.get("t") ?? url.searchParams.get("start") ?? "");
  return `https://www.youtube-nocookie.com/embed/${id}?autoplay=1&playsinline=1${start > 0 ? `&start=${start}` : ""}`;
}

/** "90", "90s", "1m30s" and "1h2m3s" in seconds; anything else is 0. */
function seconds(t: string): number {
  const m = t.match(/^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s?)?$/);
  return m ? Number(m[1] ?? 0) * 3600 + Number(m[2] ?? 0) * 60 + Number(m[3] ?? 0) : 0;
}

// --- Messages ---

/** Thai message for an error from the clip or comment API. */
export function clipErrorMessage(code: string, apiMessage: string): string {
  switch (code) {
    case "invalid_input":
      return invalidInputMessage(apiMessage);
    case "song_not_found":
      return "ไม่พบเพลงนี้ (อาจถูกลบหรือซ่อนไปแล้ว) ลองโหลดหน้าใหม่";
    case "clip_not_found":
      return "ไม่พบคลิปนี้ (อาจถูกลบไปแล้ว) ลองโหลดหน้าใหม่";
    case "comment_not_found":
      return "ไม่พบคอมเมนต์นี้ (อาจถูกลบไปแล้ว) ลองโหลดหน้าใหม่";
    case "event_cancelled":
      return "งานนี้ถูกยกเลิกแล้ว ต้องกู้คืนงานก่อน";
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
    case "url":
      return "ลิงก์ไม่ถูกต้อง ลองคัดลอกลิงก์มาวางใหม่ทั้งหมด";
    case "note":
      return `โน้ตยาวเกิน ${MAX_NOTE} ตัวอักษร`;
    case "recorded_on":
      return "วันที่ถ่ายต้องเป็นวันนี้หรือก่อนหน้านี้";
    case "content":
      return `พิมพ์คอมเมนต์ 1–${MAX_COMMENT.toLocaleString("en-US")} ตัวอักษร`;
    default:
      return "ข้อมูลไม่ถูกต้อง";
  }
}
