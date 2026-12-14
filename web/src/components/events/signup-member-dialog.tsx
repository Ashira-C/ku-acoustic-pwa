"use client";

import { SearchIcon } from "lucide-react";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ApiError } from "@/lib/api";
import { eventErrorMessage, signUpMember, type SignupList } from "@/lib/events";
import { listMembers, memberErrorMessage, type Member } from "@/lib/members";

// Who the dialog is for: nobody yet (pick a member), or one member whose
// parts for this event are being changed.
export type SignupTarget = { userId: string; nickname: string; partIds: string[] } | null;

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  eventId: string;
  parts: SignupList["parts"]; // every club part, in club order
  target: SignupTarget;
  onSaved: (list: SignupList) => void;
};

/**
 * Management team: sign a member up for the event at any time, with the parts
 * in their profile or with parts chosen for this event only (e.g. a guitarist
 * helping on percussion). The member's profile does not change.
 */
export function SignupMemberDialog({ open, onOpenChange, eventId, parts, target, onSaved }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{target ? `แก้พาร์ทของ ${target.nickname} ในงานนี้` : "สมัครแทนสมาชิก"}</DialogTitle>
          <DialogDescription>ทำได้ทุกเวลา รวมหลังปิดรับสมัคร พาร์ทที่เลือกใช้เฉพาะงานนี้ ไม่เปลี่ยนโปรไฟล์</DialogDescription>
        </DialogHeader>
        <SignupMemberForm
          eventId={eventId}
          parts={parts}
          target={target}
          onSaved={onSaved}
          onCancel={() => onOpenChange(false)}
        />
      </DialogContent>
    </Dialog>
  );
}

type Mode = "profile" | "custom";

function SignupMemberForm({
  eventId,
  parts,
  target,
  onSaved,
  onCancel,
}: Omit<Props, "open" | "onOpenChange"> & { onCancel: () => void }) {
  const [members, setMembers] = useState<Member[] | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [selectedId, setSelectedId] = useState<string | null>(target?.userId ?? null);
  const [mode, setMode] = useState<Mode>(target ? "custom" : "profile");
  const [partIds, setPartIds] = useState<Set<string>>(new Set(target?.partIds));
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  // Active members only: the API refuses sign-ups for anyone else.
  useEffect(() => {
    let cancelled = false;
    listMembers("ACTIVE")
      .then((m) => {
        if (!cancelled) setMembers(m);
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setLoadError(err instanceof ApiError ? memberErrorMessage(err.code, err.message) : "โหลดรายชื่อไม่สำเร็จ");
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const selected = members?.find((m) => m.id === selectedId) ?? null;

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    return (members ?? [])
      .filter(
        (m) =>
          q === "" ||
          m.nickname.toLowerCase().includes(q) ||
          m.name.toLowerCase().includes(q) ||
          m.student_id.includes(q),
      )
      .sort((a, b) => a.nickname.localeCompare(b.nickname, "th"))
      .slice(0, 30); // a short list to tap from; search narrows it down
  }, [members, query]);

  function choose(m: Member) {
    setSelectedId(m.id);
    setPartIds(new Set(m.parts.map((p) => p.id)));
    setError(null);
  }

  function togglePart(id: string, checked: boolean) {
    setPartIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  }

  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!selectedId) {
      setError("เลือกสมาชิกก่อน");
      return;
    }
    if (mode === "custom" && partIds.size === 0) {
      setError("เลือกพาร์ทอย่างน้อย 1 พาร์ท");
      return;
    }
    if (mode === "profile" && selected && selected.parts.length === 0) {
      setError("สมาชิกคนนี้ยังไม่มีพาร์ทในโปรไฟล์ เลือกพาร์ทเฉพาะงานนี้แทน");
      return;
    }

    setSaving(true);
    setError(null);
    try {
      // Keep the club's part order.
      const chosen = mode === "custom" ? parts.filter((p) => partIds.has(p.part_id)).map((p) => p.part_id) : undefined;
      const list = await signUpMember(eventId, selectedId, chosen);
      toast.success(`บันทึกการสมัครของ ${target?.nickname ?? selected?.nickname ?? "สมาชิก"} แล้ว`);
      onSaved(list);
    } catch (err) {
      setError(err instanceof ApiError ? eventErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
      setSaving(false);
    }
  }

  return (
    <form onSubmit={onSubmit} noValidate className="flex flex-col gap-4">
      {!target && (
        <div className="flex flex-col gap-2">
          <div className="relative">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="ค้นหาชื่อเล่น ชื่อ หรือรหัสนิสิต"
              className="pl-8"
              aria-label="ค้นหาสมาชิก"
            />
          </div>
          {loadError ? (
            <p className="text-sm text-destructive">{loadError}</p>
          ) : !members ? (
            <p className="text-sm text-muted-foreground">กำลังโหลดรายชื่อ...</p>
          ) : (
            <ul className="flex max-h-56 flex-col divide-y overflow-y-auto rounded-lg border" role="listbox">
              {visible.length === 0 && <li className="p-3 text-sm text-muted-foreground">ไม่พบสมาชิก</li>}
              {visible.map((m) => (
                <li key={m.id}>
                  <button
                    type="button"
                    role="option"
                    aria-selected={m.id === selectedId}
                    onClick={() => choose(m)}
                    className="flex w-full flex-col items-start px-3 py-2 text-left hover:bg-muted aria-selected:bg-muted"
                  >
                    <span className="font-medium">{m.nickname}</span>
                    <span className="text-xs text-muted-foreground">
                      {m.name} · {m.parts.map((p) => p.name).join(", ") || "ไม่มีพาร์ท"}
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {selectedId && (
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-1.5 text-sm font-medium">พาร์ทในงานนี้</legend>
          <Label className="flex items-center gap-2 font-normal">
            <input
              type="radio"
              name="mode"
              checked={mode === "profile"}
              onChange={() => setMode("profile")}
              className="accent-primary"
            />
            ตามโปรไฟล์
            {selected && (
              <span className="text-muted-foreground">({selected.parts.map((p) => p.name).join(", ") || "ไม่มี"})</span>
            )}
          </Label>
          <Label className="flex items-center gap-2 font-normal">
            <input
              type="radio"
              name="mode"
              checked={mode === "custom"}
              onChange={() => setMode("custom")}
              className="accent-primary"
            />
            เลือกเฉพาะงานนี้
          </Label>
          {mode === "custom" && (
            <div className="grid grid-cols-2 gap-2 pl-6">
              {parts.map((p) => (
                <Label key={p.part_id} className="flex items-center gap-2 font-normal">
                  <Checkbox
                    checked={partIds.has(p.part_id)}
                    onCheckedChange={(c) => togglePart(p.part_id, c === true)}
                  />
                  {p.part_name}
                </Label>
              ))}
            </div>
          )}
        </fieldset>
      )}

      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onCancel} disabled={saving}>
          ยกเลิก
        </Button>
        <Button type="submit" disabled={saving || !selectedId}>
          {saving ? "กำลังบันทึก..." : "บันทึก"}
        </Button>
      </DialogFooter>
    </form>
  );
}
