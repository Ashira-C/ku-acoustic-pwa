import type { Metadata } from "next";

export const metadata: Metadata = { title: "เข้าสู่ระบบ" };

// Codes the API puts in /login?error=... after Google sign-in, plus
// session_expired from the app when a session ends while it is open.
const errorMessages: Record<string, string> = {
  google_cancelled: "ยกเลิกการเข้าสู่ระบบด้วย Google แล้ว",
  google_failed: "เข้าสู่ระบบด้วย Google ไม่สำเร็จ ลองอีกครั้ง",
  not_ku_account: "ต้องใช้บัญชี @ku.th ของมหาวิทยาลัยเท่านั้น",
  account_inactive: "บัญชีสมาชิกนี้ไม่ได้ใช้งานแล้ว ติดต่อทีมบริหารชมรม",
  server_error: "ระบบขัดข้อง ลองอีกครั้งในอีกสักครู่",
  session_expired: "หมดเวลาการใช้งาน กรุณาเข้าสู่ระบบอีกครั้ง",
};

export default async function LoginPage({ searchParams }: PageProps<"/login">) {
  const { error } = await searchParams;
  const message =
    typeof error === "string" ? (errorMessages[error] ?? "เข้าสู่ระบบไม่สำเร็จ ลองอีกครั้ง") : null;

  return (
    <div className="flex flex-col gap-4">
      {message && (
        <p role="alert" className="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-950 dark:text-red-300">
          {message}
        </p>
      )}

      {/* A plain link, not <Link>: this URL is an API route that redirects to
          Google, so it needs a full page navigation. */}
      <a
        href="/api/v1/auth/google/start"
        className="flex items-center justify-center gap-2 rounded-lg border border-zinc-300 px-4 py-3 font-medium hover:bg-zinc-100 dark:border-zinc-700 dark:hover:bg-zinc-900"
      >
        เข้าสู่ระบบด้วย Google
      </a>
      <p className="text-center text-sm text-zinc-500">ใช้บัญชี @ku.th ของมหาวิทยาลัย</p>
    </div>
  );
}
