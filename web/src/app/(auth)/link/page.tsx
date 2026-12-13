"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, type FormEvent } from "react";

import { ApiError, apiRequest } from "@/lib/api";
import { setSession, type TokenResponse } from "@/lib/session";

const studentIdPattern = /^\d{10}$/;

function messageFor(err: unknown): string {
  if (!(err instanceof ApiError)) {
    return "เกิดข้อผิดพลาด ลองอีกครั้ง";
  }
  switch (err.code) {
    case "student_not_found":
      return "ไม่พบรหัสนิสิตนี้ในรายชื่อสมาชิกชมรม ตรวจรหัสอีกครั้ง หรือติดต่อทีมบริหารชมรม";
    case "student_already_linked":
      return "รหัสนิสิตนี้ผูกกับบัญชี Google อื่นแล้ว ถ้าเป็นรหัสของคุณ ติดต่อแอดมิน";
    case "google_account_taken":
      return "บัญชี Google นี้ผูกกับสมาชิกคนอื่นแล้ว";
    case "account_inactive":
      return "บัญชีสมาชิกนี้ไม่ได้ใช้งานแล้ว ติดต่อทีมบริหารชมรม";
    case "too_many_attempts": {
      const minutes = Math.ceil((err.retryAfterSeconds ?? 3600) / 60);
      return `กรอกผิดหลายครั้งเกินไป ลองใหม่ในอีก ${minutes} นาที หรือติดต่อทีมบริหารชมรม`;
    }
    case "network_error":
      return "เชื่อมต่อเซิร์ฟเวอร์ไม่สำเร็จ ตรวจอินเทอร์เน็ตแล้วลองอีกครั้ง";
    default:
      return "เกิดข้อผิดพลาด ลองอีกครั้ง";
  }
}

// First sign-in only: the API sends the browser here (with a 10-minute link
// ticket cookie) when this Google account is not linked to a member yet.
export default function LinkPage() {
  const router = useRouter();
  const [studentId, setStudentId] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [expired, setExpired] = useState(false);
  const [submitting, setSubmitting] = useState(false);

  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const id = studentId.trim();
    // Checked here first so a typo does not use up one of the 10 attempts per hour.
    if (!studentIdPattern.test(id)) {
      setError("รหัสนิสิตต้องเป็นตัวเลข 10 หลัก");
      return;
    }

    setSubmitting(true);
    setError(null);
    try {
      const tokens = await apiRequest<TokenResponse>("/auth/google/link", {
        method: "POST",
        body: JSON.stringify({ student_id: id }),
      });
      setSession(tokens);
      router.replace("/");
    } catch (err) {
      if (err instanceof ApiError && err.code === "link_expired") {
        setExpired(true);
      } else {
        setError(messageFor(err));
      }
      setSubmitting(false);
    }
  }

  if (expired) {
    return (
      <div className="flex flex-col gap-4 text-center">
        <p>ขั้นตอนนี้หมดเวลาแล้ว (ต้องทำให้เสร็จใน 10 นาที)</p>
        <Link
          href="/login"
          className="rounded-lg border border-zinc-300 px-4 py-3 font-medium hover:bg-zinc-100 dark:border-zinc-700 dark:hover:bg-zinc-900"
        >
          เข้าสู่ระบบด้วย Google อีกครั้ง
        </Link>
      </div>
    );
  }

  return (
    <form onSubmit={onSubmit} className="flex flex-col gap-4" noValidate>
      <div>
        <h1 className="font-medium">เข้าใช้งานครั้งแรก</h1>
        <p className="text-sm text-zinc-500">กรอกรหัสนิสิตเพื่อผูกบัญชี Google นี้กับรายชื่อสมาชิกชมรม (ทำครั้งเดียว)</p>
      </div>

      <label className="flex flex-col gap-1 text-sm">
        รหัสนิสิต
        <input
          value={studentId}
          onChange={(e) => setStudentId(e.target.value)}
          inputMode="numeric"
          autoComplete="off"
          maxLength={10}
          placeholder="6610xxxxxx"
          required
          aria-invalid={error !== null}
          className="rounded-lg border border-zinc-300 px-3 py-2 text-base tracking-wider dark:border-zinc-700 dark:bg-zinc-900"
        />
      </label>

      {error && (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {error}
        </p>
      )}

      <button
        type="submit"
        disabled={submitting}
        className="rounded-lg bg-zinc-900 px-4 py-3 font-medium text-white hover:bg-zinc-700 disabled:opacity-50 dark:bg-zinc-100 dark:text-zinc-900 dark:hover:bg-zinc-300"
      >
        {submitting ? "กำลังตรวจสอบ..." : "ยืนยัน"}
      </button>
    </form>
  );
}
