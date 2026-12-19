"use client";

import { MoreHorizontalIcon, PlusIcon } from "lucide-react";
import Link from "next/link";
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/components/auth-provider";
import { RoomNameDialog } from "@/components/rooms/room-name-dialog";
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
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ApiError } from "@/lib/api";
import { listRooms, roomErrorMessage, updateRoom, type Room } from "@/lib/rooms";
import { hasRole } from "@/lib/session";

export default function RoomsPage() {
  const { user } = useAuth();
  // The API refuses anyone else's changes anyway; this just shows a clear message.
  if (!hasRole(user.role, "ADMIN")) {
    return (
      <main className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
        <p>หน้านี้สำหรับแอดมินเท่านั้น</p>
        <Button variant="outline" asChild>
          <Link href="/">กลับหน้าแรก</Link>
        </Button>
      </main>
    );
  }
  return <RoomsView />;
}

// Active rooms first, then by name (same order as the API).
function sortRooms(rooms: Room[]): Room[] {
  return [...rooms].sort((a, b) => Number(b.active) - Number(a.active) || a.name.localeCompare(b.name, "th"));
}

/** ADMIN: add, rename, deactivate and reactivate rehearsal rooms. */
function RoomsView() {
  const [rooms, setRooms] = useState<Room[] | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [form, setForm] = useState<{ open: boolean; room: Room | null }>({ open: false, room: null });
  const [toggle, setToggle] = useState<Room | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let stale = false;
    listRooms(true)
      .then((r) => {
        if (!stale) setRooms(r);
      })
      .catch((err: unknown) => {
        if (!stale) setLoadError(err instanceof ApiError ? roomErrorMessage(err.code) : "โหลดรายชื่อห้องไม่สำเร็จ");
      });
    return () => {
      stale = true;
    };
  }, []);

  function put(room: Room) {
    setRooms((rs) => sortRooms([...(rs ?? []).filter((r) => r.id !== room.id), room]));
  }

  async function confirmToggle() {
    if (!toggle) return;
    setBusy(true);
    try {
      const saved = await updateRoom(toggle.id, { active: !toggle.active });
      put(saved);
      toast.success(saved.active ? `เปิดใช้${saved.name}แล้ว` : `ปิดใช้${saved.name}แล้ว`);
    } catch (err) {
      toast.error(err instanceof ApiError ? roomErrorMessage(err.code) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
    } finally {
      setBusy(false);
      setToggle(null);
    }
  }

  return (
    <main className="mx-auto flex w-full max-w-2xl flex-1 flex-col gap-4 p-4 sm:p-6">
      <div className="flex items-start justify-between gap-2">
        <div className="flex flex-col gap-1">
          <Link href="/" className="text-sm text-muted-foreground hover:underline">
            ← หน้าแรก
          </Link>
          <h1 className="text-2xl font-semibold">ห้องซ้อม</h1>
          <p className="text-sm text-muted-foreground">ห้องละ 1 เพลงต่อรอบซ้อม (1.5 ชม.) · ห้องที่ปิดใช้จะไม่ถูกจัดลงตารางใหม่</p>
        </div>
        <Button onClick={() => setForm({ open: true, room: null })}>
          <PlusIcon data-icon="inline-start" />
          เพิ่มห้อง
        </Button>
      </div>

      {loadError ? (
        <p className="py-6 text-center text-muted-foreground">{loadError}</p>
      ) : !rooms ? (
        <p className="py-6 text-center text-muted-foreground">กำลังโหลด...</p>
      ) : rooms.length === 0 ? (
        <p className="rounded-xl border border-dashed p-6 text-center text-sm text-muted-foreground">
          ยังไม่มีห้องซ้อม เพิ่มห้องก่อนเริ่มจัดตารางซ้อม
        </p>
      ) : (
        <ul className="divide-y rounded-xl border">
          {rooms.map((r) => (
            <li key={r.id} className="flex items-center gap-2 px-3 py-2.5">
              <span className={r.active ? "flex-1 font-medium" : "flex-1 font-medium text-muted-foreground"}>{r.name}</span>
              {!r.active && <Badge variant="secondary">ปิดใช้</Badge>}
              <DropdownMenu modal={false}>
                <DropdownMenuTrigger asChild>
                  <Button variant="ghost" size="icon-sm" aria-label={`จัดการ${r.name}`}>
                    <MoreHorizontalIcon />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem onSelect={() => setForm({ open: true, room: r })}>เปลี่ยนชื่อ</DropdownMenuItem>
                  <DropdownMenuItem variant={r.active ? "destructive" : "default"} onSelect={() => setToggle(r)}>
                    {r.active ? "ปิดใช้ห้องนี้" : "เปิดใช้อีกครั้ง"}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </li>
          ))}
        </ul>
      )}

      <RoomNameDialog
        open={form.open}
        onOpenChange={(o) => setForm((f) => ({ ...f, open: o }))}
        room={form.room}
        onSaved={(room) => {
          put(room);
          setForm((f) => ({ ...f, open: false }));
        }}
      />

      <AlertDialog open={toggle !== null} onOpenChange={(o) => !o && !busy && setToggle(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{toggle?.active ? `ปิดใช้${toggle.name}?` : `เปิดใช้${toggle?.name ?? ""}อีกครั้ง?`}</AlertDialogTitle>
            <AlertDialogDescription>
              {toggle?.active
                ? "ห้องนี้จะไม่ถูกจัดลงตารางซ้อมใหม่ ตารางเก่ายังแสดงห้องนี้ตามเดิม เปิดใช้อีกครั้งได้ทุกเมื่อ"
                : "ห้องนี้จะถูกใช้จัดตารางซ้อมรอบถัดไป"}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>ไม่ใช่ตอนนี้</AlertDialogCancel>
            <AlertDialogAction
              variant={toggle?.active ? "destructive" : "default"}
              disabled={busy}
              onClick={(e) => {
                e.preventDefault(); // keep the dialog open until the request finishes
                void confirmToggle();
              }}
            >
              {busy ? "กำลังดำเนินการ..." : toggle?.active ? "ปิดใช้" : "เปิดใช้"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </main>
  );
}
