"use client";

import { MoreHorizontalIcon } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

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
  changeRole,
  changeStatus,
  memberErrorMessage,
  statusLabels,
  unlinkGoogle,
  type Member,
  type MemberStatus,
} from "@/lib/members";
import { hasRole, type Role, type UserSummary } from "@/lib/session";

type Props = {
  member: Member;
  me: UserSummary;
  onEdit: () => void;
  onChanged: (member: Member) => void;
};

// An action that waits for the user to confirm it in the dialog.
type Pending = {
  title: string;
  description: string;
  confirmLabel: string;
  destructive?: boolean;
  run: () => Promise<string>; // returns the success message
};

const statuses: MemberStatus[] = ["ACTIVE", "INACTIVE", "ALUMNI"];

/**
 * The ⋯ menu of one member. It only shows what the signed-in user may do,
 * following the same rules as the API (which still checks every action).
 */
export function MemberActions({ member, me, onEdit, onChanged }: Props) {
  const [pending, setPending] = useState<Pending | null>(null);
  const [running, setRunning] = useState(false);

  const isSelf = member.id === me.id;
  const iAmAdmin = me.role === "ADMIN";
  // Only an admin may touch an admin's role or status.
  const canManageTarget = iAmAdmin || member.role !== "ADMIN";

  function roleAction(to: Role, title: string, description: string, confirmLabel: string) {
    setPending({
      title,
      description,
      confirmLabel,
      run: async () => {
        onChanged(await changeRole(member.id, to));
        return `${title}แล้ว`;
      },
    });
  }

  function statusAction(to: MemberStatus) {
    const leaving = to !== "ACTIVE";
    setPending({
      title: `เปลี่ยนสถานะ ${member.nickname} เป็น "${statusLabels[to]}"`,
      description: leaving
        ? `${member.nickname} จะถูกออกจากระบบทุกอุปกรณ์ทันที และเข้าระบบไม่ได้จนกว่าจะเปลี่ยนกลับเป็น "${statusLabels.ACTIVE}" (ข้อมูลยังอยู่ครบ)`
        : `${member.nickname} จะเข้าระบบได้อีกครั้งด้วยบัญชี Google เดิม`,
      confirmLabel: "เปลี่ยนสถานะ",
      destructive: leaving,
      run: async () => {
        onChanged(await changeStatus(member.id, to));
        return `เปลี่ยนสถานะ ${member.nickname} แล้ว`;
      },
    });
  }

  function unlinkAction() {
    setPending({
      title: `ยกเลิกการผูกบัญชี Google ของ ${member.nickname}`,
      description:
        "ใช้เมื่อมีคนอื่นผูกรหัสนิสิตนี้แทนเจ้าของ: บัญชีนี้จะออกจากระบบทุกอุปกรณ์ และรหัสนิสิตนี้จะว่างให้ผูกใหม่ — บอกเจ้าของตัวจริงให้เข้าระบบและผูกใหม่ทันที เพราะระหว่างนั้นใครที่มีบัญชี @ku.th ก็ผูกได้",
      confirmLabel: "ยกเลิกการผูก",
      destructive: true,
      run: async () => {
        await unlinkGoogle(member.id);
        onChanged({ ...member, linked: false });
        return `ยกเลิกการผูกบัญชี Google ของ ${member.nickname} แล้ว`;
      },
    });
  }

  async function confirm() {
    if (!pending) return;
    setRunning(true);
    try {
      toast.success(await pending.run());
    } catch (err) {
      toast.error(err instanceof ApiError ? memberErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
    } finally {
      setRunning(false);
      setPending(null);
    }
  }

  return (
    <>
      {/* modal={false}: the menu opens dialogs, and a modal menu would still be
          blocking the page while the dialog takes focus. */}
      <DropdownMenu modal={false}>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon-sm" aria-label={`จัดการ ${member.nickname}`}>
            <MoreHorizontalIcon />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-56">
          <DropdownMenuItem onSelect={onEdit}>แก้ไขข้อมูล</DropdownMenuItem>

          {canManageTarget && (
            <>
              <DropdownMenuSeparator />
              {member.role === "MEMBER" && (
                <DropdownMenuItem
                  onSelect={() =>
                    roleAction(
                      "MANAGER",
                      `แต่งตั้ง ${member.nickname} เป็นทีมบริหาร`,
                      "ทีมบริหารจัดการสมาชิกและงานต่างๆ ของชมรมได้ สิทธิ์ใหม่มีผลภายใน 15 นาที",
                      "แต่งตั้ง",
                    )
                  }
                >
                  แต่งตั้งเป็นทีมบริหาร
                </DropdownMenuItem>
              )}
              {member.role === "MANAGER" && (
                <DropdownMenuItem
                  onSelect={() =>
                    roleAction(
                      "MEMBER",
                      `ถอด ${member.nickname} จากทีมบริหาร`,
                      isSelf
                        ? "คุณจะกลับเป็นสมาชิกทั่วไป และจัดการสมาชิกไม่ได้อีก"
                        : `${member.nickname} จะกลับเป็นสมาชิกทั่วไป`,
                      "ถอด",
                    )
                  }
                >
                  {isSelf ? "ลาออกจากทีมบริหาร" : "ถอดจากทีมบริหาร"}
                </DropdownMenuItem>
              )}
              {iAmAdmin && member.role !== "ADMIN" && (
                <DropdownMenuItem
                  onSelect={() =>
                    roleAction(
                      "ADMIN",
                      `ตั้ง ${member.nickname} เป็นแอดมิน`,
                      "แอดมินมีสิทธิ์ทุกอย่าง รวมถึงตั้งและถอดแอดมินคนอื่น",
                      "ตั้งเป็นแอดมิน",
                    )
                  }
                >
                  ตั้งเป็นแอดมิน
                </DropdownMenuItem>
              )}
              {iAmAdmin && member.role === "ADMIN" && (
                <DropdownMenuItem
                  onSelect={() =>
                    roleAction(
                      "MANAGER",
                      `ถอด ${member.nickname} จากแอดมิน`,
                      `${member.nickname} จะเหลือสิทธิ์ทีมบริหาร (ต้องมีแอดมินที่ใช้งานอยู่อย่างน้อย 1 คนเสมอ)`,
                      "ถอด",
                    )
                  }
                >
                  ถอดจากแอดมิน
                </DropdownMenuItem>
              )}

              {!isSelf && (
                <>
                  <DropdownMenuSeparator />
                  {statuses
                    .filter((s) => s !== member.status)
                    .map((s) => (
                      <DropdownMenuItem key={s} onSelect={() => statusAction(s)}>
                        เปลี่ยนสถานะเป็น &quot;{statusLabels[s]}&quot;
                      </DropdownMenuItem>
                    ))}
                </>
              )}
            </>
          )}

          {hasRole(me.role, "ADMIN") && member.linked && !isSelf && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem variant="destructive" onSelect={unlinkAction}>
                ยกเลิกการผูกบัญชี Google
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>

      <AlertDialog open={pending !== null} onOpenChange={(open) => !open && !running && setPending(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{pending?.title}</AlertDialogTitle>
            <AlertDialogDescription>{pending?.description}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={running}>ยกเลิก</AlertDialogCancel>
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
    </>
  );
}
