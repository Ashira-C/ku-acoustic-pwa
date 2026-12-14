"use client";

import { MoreHorizontalIcon, UserPlusIcon } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { toast } from "sonner";

import { SignupMemberDialog, type SignupTarget } from "@/components/events/signup-member-dialog";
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
import {
  eventErrorMessage,
  formatDeadline,
  listSignups,
  removeSignup,
  signUp,
  withdraw,
  type ClubEvent,
  type Signup,
  type SignupList,
} from "@/lib/events";
import { statusLabels } from "@/lib/members";
import { hasRole, type UserSummary } from "@/lib/session";

type Props = { event: ClubEvent; me: UserSummary };

// An action that waits for the user to confirm it in the dialog.
type Pending = { title: string; description: string; confirmLabel: string; run: () => Promise<SignupList> };

/**
 * The lower half of Event Detail: the sign-up button (parts come from the
 * member's profile) and the sign-up list grouped by part. The management team
 * can also sign people up, change their parts for this event, or remove them.
 */
export function SignupSection({ event, me }: Props) {
  const [list, setList] = useState<SignupList | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<Pending | null>(null);
  const [dialog, setDialog] = useState<{ open: boolean; target: SignupTarget }>({ open: false, target: null });

  const isManager = hasRole(me.role, "MANAGER");
  const cancelled = event.status === "CANCELLED";
  // The event page reloads the event when it changes, so follow its value.
  const open = event.signup_open;

  useEffect(() => {
    let stale = false;
    listSignups(event.id)
      .then((l) => {
        if (!stale) setList(l);
      })
      .catch((err: unknown) => {
        if (!stale) {
          setLoadError(err instanceof ApiError ? eventErrorMessage(err.code, err.message) : "โหลดรายชื่อไม่สำเร็จ");
        }
      });
    return () => {
      stale = true;
    };
  }, [event.id, event.signup_deadline, event.status]);

  async function run(action: () => Promise<SignupList>, success: string) {
    setBusy(true);
    try {
      setList(await action());
      toast.success(success);
    } catch (err) {
      toast.error(err instanceof ApiError ? eventErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
    } finally {
      setBusy(false);
    }
  }

  async function confirm() {
    if (!pending) return;
    await run(pending.run, `${pending.confirmLabel}แล้ว`);
    setPending(null);
  }

  if (loadError) {
    return <p className="py-6 text-center text-muted-foreground">{loadError}</p>;
  }
  if (!list) {
    return <p className="py-6 text-center text-muted-foreground">กำลังโหลดรายชื่อผู้สมัคร...</p>;
  }

  const partName = new Map(list.parts.map((p) => [p.part_id, p.part_name]));
  const names = (ids: string[]) => ids.map((id) => partName.get(id) ?? "?").join(", ");
  const signedUp = list.my_part_ids.length > 0;

  return (
    <section className="flex flex-col gap-4">
      {/* My sign-up */}
      {!cancelled && (
        <div className="flex flex-col gap-2 rounded-xl border p-4">
          {signedUp ? (
            <>
              <p>
                คุณสมัครแล้ว · พาร์ท <span className="font-medium">{names(list.my_part_ids)}</span>
              </p>
              {open ? (
                <Button
                  variant="outline"
                  disabled={busy}
                  onClick={() =>
                    setPending({
                      title: "ถอนตัวจากงานนี้?",
                      description: `สมัครใหม่ได้จนถึง ${formatDeadline(event.signup_deadline)}`,
                      confirmLabel: "ถอนตัว",
                      run: () => withdraw(event.id),
                    })
                  }
                >
                  ถอนตัว
                </Button>
              ) : (
                <p className="text-sm text-muted-foreground">ปิดรับสมัครแล้ว ถ้าต้องการถอนตัว ติดต่อทีมบริหาร</p>
              )}
            </>
          ) : open ? (
            <>
              <Button size="lg" disabled={busy || list.profile_part_ids.length === 0} onClick={() => run(() => signUp(event.id), "สมัครแล้ว")}>
                {busy ? "กำลังสมัคร..." : "สมัครเข้าร่วม"}
              </Button>
              <p className="text-sm text-muted-foreground">
                {list.profile_part_ids.length > 0
                  ? `สมัครในพาร์ท ${names(list.profile_part_ids)} (ตามโปรไฟล์) · ปิดรับสมัคร ${formatDeadline(event.signup_deadline)}`
                  : "ยังไม่มีพาร์ทในโปรไฟล์ ติดต่อทีมบริหารให้เพิ่มพาร์ทก่อน"}
              </p>
            </>
          ) : (
            <p className="text-muted-foreground">ปิดรับสมัครแล้ว</p>
          )}
        </div>
      )}

      {/* Everyone's sign-ups */}
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">
          ผู้สมัคร <span className="text-sm font-normal text-muted-foreground">{list.people_count} คน</span>
        </h2>
        {isManager && !cancelled && (
          <Button variant="outline" size="sm" onClick={() => setDialog({ open: true, target: null })}>
            <UserPlusIcon data-icon="inline-start" />
            สมัครแทน
          </Button>
        )}
      </div>

      <ul className="flex flex-col gap-3">
        {list.parts.map((p) => (
          <li key={p.part_id} className="rounded-xl border">
            <div className="flex items-center justify-between px-3 py-2">
              <span className="font-medium">{p.part_name}</span>
              <span className={p.signups.length === 0 ? "text-sm text-destructive" : "text-sm text-muted-foreground"}>
                {p.signups.length === 0 ? "ยังไม่มีคน" : `${p.signups.length} คน`}
              </span>
            </div>
            {p.signups.length > 0 && (
              <ul className="divide-y border-t">
                {p.signups.map((s) => (
                  <SignupRow
                    key={s.user_id}
                    signup={s}
                    isMe={s.user_id === me.id}
                    actions={
                      isManager && !cancelled ? (
                        <SignupRowMenu
                          signup={s}
                          onEditParts={() =>
                            setDialog({
                              open: true,
                              target: { userId: s.user_id, nickname: s.nickname, partIds: partsOf(list, s.user_id) },
                            })
                          }
                          onRemove={() =>
                            setPending({
                              title: `ลบ ${s.nickname} ออกจากงานนี้?`,
                              description: "ลบการสมัครทุกพาร์ทของคนนี้ในงานนี้ สมัครแทนใหม่ได้ภายหลัง",
                              confirmLabel: "ลบการสมัคร",
                              run: () => removeSignup(event.id, s.user_id),
                            })
                          }
                        />
                      ) : null
                    }
                  />
                ))}
              </ul>
            )}
          </li>
        ))}
      </ul>

      {isManager && (
        <SignupMemberDialog
          open={dialog.open}
          onOpenChange={(o) => setDialog((d) => ({ ...d, open: o }))}
          eventId={event.id}
          parts={list.parts}
          target={dialog.target}
          onSaved={(l) => {
            setList(l);
            setDialog((d) => ({ ...d, open: false }));
          }}
        />
      )}

      <AlertDialog open={pending !== null} onOpenChange={(o) => !o && !busy && setPending(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{pending?.title}</AlertDialogTitle>
            <AlertDialogDescription>{pending?.description}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>ยกเลิก</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={busy}
              onClick={(e) => {
                e.preventDefault(); // keep the dialog open until the request finishes
                void confirm();
              }}
            >
              {busy ? "กำลังดำเนินการ..." : pending?.confirmLabel}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  );
}

function partsOf(list: SignupList, userId: string): string[] {
  return list.parts.filter((p) => p.signups.some((s) => s.user_id === userId)).map((p) => p.part_id);
}

function SignupRow({ signup, isMe, actions }: { signup: Signup; isMe: boolean; actions: ReactNode }) {
  return (
    <li className="flex items-center gap-2 px-3 py-2">
      <div className="flex min-w-0 flex-1 flex-col">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="font-medium">{signup.nickname}</span>
          {isMe && <span className="text-xs text-muted-foreground">(คุณ)</span>}
          {/* People who left the club after signing up stay listed (history). */}
          {signup.status !== "ACTIVE" && <Badge variant="secondary">{statusLabels[signup.status]}</Badge>}
        </div>
        <span className="truncate text-xs text-muted-foreground">{signup.name}</span>
      </div>
      {actions}
    </li>
  );
}

function SignupRowMenu({ signup, onEditParts, onRemove }: { signup: Signup; onEditParts: () => void; onRemove: () => void }) {
  return (
    // modal={false}: the menu opens dialogs (same as the members page).
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={`จัดการการสมัครของ ${signup.nickname}`}>
          <MoreHorizontalIcon />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {signup.status === "ACTIVE" && <DropdownMenuItem onSelect={onEditParts}>แก้พาร์ทในงานนี้</DropdownMenuItem>}
        <DropdownMenuItem variant="destructive" onSelect={onRemove}>
          ลบออกจากงานนี้
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
