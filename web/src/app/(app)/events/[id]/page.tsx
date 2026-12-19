"use client";

import { MoreHorizontalIcon } from "lucide-react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { useEffect, useState, type ReactNode } from "react";
import { toast } from "sonner";

import { useAuth } from "@/components/auth-provider";
import { EventFormDialog } from "@/components/events/event-form-dialog";
import { SignupSection } from "@/components/events/signup-section";
import { SongSection } from "@/components/songs/song-section";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ApiError } from "@/lib/api";
import {
  deadlineValue,
  eventErrorMessage,
  formatDay,
  formatDeadline,
  getEvent,
  setEventStatus,
  todayInBangkok,
  updateEvent,
  type ClubEvent,
} from "@/lib/events";
import { hasRole } from "@/lib/session";

// An action that waits for the user to confirm it in the dialog.
type Pending = {
  title: string;
  description: string;
  confirmLabel: string;
  destructive?: boolean;
  run: () => Promise<ClubEvent>;
  success: string;
};

/**
 * Event Detail, in two sections: the event's details on top, and below them
 * the sign-up (while open), the songs and the sign-up list. Once sign-up
 * closes the songs come first; the rehearsal schedule joins in Phase 5.
 */
export default function EventDetailPage() {
  const { id } = useParams<{ id: string }>();
  const { user } = useAuth();
  const isManager = hasRole(user.role, "MANAGER");

  const [event, setEvent] = useState<ClubEvent | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [formOpen, setFormOpen] = useState(false);
  const [pending, setPending] = useState<Pending | null>(null);
  const [running, setRunning] = useState(false);

  useEffect(() => {
    let stale = false;
    getEvent(id)
      .then((e) => {
        if (!stale) setEvent(e);
      })
      .catch((err: unknown) => {
        if (!stale) {
          setLoadError(err instanceof ApiError ? eventErrorMessage(err.code, err.message) : "โหลดงานไม่สำเร็จ");
        }
      });
    return () => {
      stale = true;
    };
  }, [id]);

  async function confirm() {
    if (!pending) return;
    setRunning(true);
    try {
      setEvent(await pending.run());
      toast.success(pending.success);
    } catch (err) {
      toast.error(err instanceof ApiError ? eventErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
    } finally {
      setRunning(false);
      setPending(null);
    }
  }

  if (loadError) {
    return (
      <main className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
        <p>{loadError}</p>
        <Button variant="outline" asChild>
          <Link href="/events">กลับไปหน้ารายการงาน</Link>
        </Button>
      </main>
    );
  }
  if (!event) {
    return <p className="py-10 text-center text-muted-foreground">กำลังโหลด...</p>;
  }

  const cancelled = event.status === "CANCELLED";
  const past = event.performance_date < todayInBangkok();

  return (
    <main className="mx-auto flex w-full max-w-2xl flex-1 flex-col gap-6 p-4 sm:p-6">
      {/* Section 1: details */}
      <section className="flex flex-col gap-3">
        <div className="flex items-start justify-between gap-2">
          <div className="flex flex-col gap-1">
            <Link href="/events" className="text-sm text-muted-foreground hover:underline">
              ← งานทั้งหมด
            </Link>
            <h1 className="text-2xl font-semibold">{event.title}</h1>
            <div className="flex flex-wrap gap-1.5">
              {cancelled ? (
                <Badge variant="destructive">ยกเลิกแล้ว</Badge>
              ) : event.signup_open ? (
                <Badge>เปิดรับสมัคร</Badge>
              ) : (
                <Badge variant="secondary">{past ? "จบแล้ว" : "ปิดรับสมัครแล้ว"}</Badge>
              )}
            </div>
          </div>

          {isManager && (
            <DropdownMenu modal={false}>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon" aria-label="จัดการงานนี้">
                  <MoreHorizontalIcon />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-52">
                {cancelled ? (
                  <DropdownMenuItem
                    onSelect={() =>
                      setPending({
                        title: "กู้คืนงานนี้?",
                        description: "สมาชิกจะเห็นงานนี้อีกครั้ง และรายชื่อผู้สมัครเดิมกลับมาด้วย",
                        confirmLabel: "กู้คืน",
                        run: () => setEventStatus(event.id, "ACTIVE"),
                        success: "กู้คืนงานแล้ว",
                      })
                    }
                  >
                    กู้คืนงาน
                  </DropdownMenuItem>
                ) : (
                  <>
                    <DropdownMenuItem onSelect={() => setFormOpen(true)}>แก้ไขรายละเอียด</DropdownMenuItem>
                    {event.signup_open && (
                      <DropdownMenuItem
                        onSelect={() =>
                          setPending({
                            title: "ปิดรับสมัครตอนนี้?",
                            description: "สมาชิกจะสมัครหรือถอนตัวเองไม่ได้อีก (ทีมบริหารยังสมัครแทนได้) เปิดใหม่ได้ด้วยการแก้วันปิดรับสมัคร",
                            confirmLabel: "ปิดรับสมัคร",
                            run: () => updateEvent(event.id, { signup_deadline: nowAsDeadline() }),
                            success: "ปิดรับสมัครแล้ว",
                          })
                        }
                      >
                        ปิดรับสมัครตอนนี้
                      </DropdownMenuItem>
                    )}
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      variant="destructive"
                      onSelect={() =>
                        setPending({
                          title: "ยกเลิกงานนี้?",
                          description: "สมาชิกจะไม่เห็นงานนี้และรายชื่อผู้สมัครอีก ข้อมูลไม่ถูกลบ กู้คืนได้จากแท็บ \"ยกเลิกแล้ว\"",
                          confirmLabel: "ยกเลิกงาน",
                          destructive: true,
                          run: () => setEventStatus(event.id, "CANCELLED"),
                          success: "ยกเลิกงานแล้ว",
                        })
                      }
                    >
                      ยกเลิกงาน
                    </DropdownMenuItem>
                  </>
                )}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>

        {cancelled && (
          <p className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            งานนี้ถูกยกเลิก สมาชิกมองไม่เห็นงานนี้ กู้คืนได้จากเมนู ⋯
          </p>
        )}

        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 rounded-xl border p-4 text-sm">
          {event.location && <Detail label="สถานที่">{event.location}</Detail>}
          <Detail label="เริ่มซ้อม">{formatDay(event.rehearsal_start_date, true)}</Detail>
          {event.dress_rehearsal_date && <Detail label="ซ้อมใหญ่">{formatDay(event.dress_rehearsal_date, true)}</Detail>}
          <Detail label="วันแสดง">{formatDay(event.performance_date, true)}</Detail>
          <Detail label="ปิดรับสมัคร">{formatDeadline(event.signup_deadline)}</Detail>
        </dl>

        {event.description && <p className="whitespace-pre-line">{event.description}</p>}
      </section>

      {/* Section 2: while sign-up is open, the sign-up comes first (the team
          may already start on songs); after it closes, the songs do. */}
      {event.signup_open ? (
        <>
          <SignupSection event={event} me={user} />
          {isManager && <SongSection event={event} me={user} />}
        </>
      ) : (
        <>
          <SongSection event={event} me={user} />
          {!cancelled && (
            <p className="rounded-xl border border-dashed p-4 text-center text-sm text-muted-foreground">
              ตารางซ้อมของงานนี้จะแสดงที่นี่
            </p>
          )}
          <SignupSection event={event} me={user} />
        </>
      )}

      {isManager && (
        <EventFormDialog
          open={formOpen}
          onOpenChange={setFormOpen}
          event={event}
          onSaved={(e) => {
            setEvent(e);
            setFormOpen(false);
          }}
        />
      )}

      <AlertDialog open={pending !== null} onOpenChange={(o) => !o && !running && setPending(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{pending?.title}</AlertDialogTitle>
            <AlertDialogDescription>{pending?.description}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={running}>ไม่ใช่ตอนนี้</AlertDialogCancel>
            <AlertDialogAction
              variant={pending?.destructive ? "destructive" : "default"}
              disabled={running}
              onClick={(e) => {
                e.preventDefault(); // keep the dialog open until the request finishes
                void confirm();
              }}
            >
              {running ? "กำลังดำเนินการ..." : pending?.confirmLabel}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </main>
  );
}

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd>{children}</dd>
    </>
  );
}

/** Now, to the minute, as a deadline (closing sign-up early). */
function nowAsDeadline(): string {
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone: "Asia/Bangkok",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).formatToParts(new Date());
  const get = (type: string) => parts.find((p) => p.type === type)?.value ?? "";
  return deadlineValue(`${get("year")}-${get("month")}-${get("day")}`, `${get("hour")}:${get("minute")}`);
}
