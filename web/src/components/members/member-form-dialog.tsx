"use client";

import { useState, type FormEvent } from "react";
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
import {
  createMember,
  memberErrorMessage,
  updateMember,
  type Member,
  type MemberChange,
  type Part,
} from "@/lib/members";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  parts: Part[];
  member: Member | null; // null = add a new member
  onSaved: (member: Member) => void;
};

/** Add a member, or edit one (student ID, name, nickname, parts). */
export function MemberFormDialog({ open, onOpenChange, parts, member, onSaved }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{member ? `แก้ไขข้อมูล ${member.nickname}` : "เพิ่มสมาชิก"}</DialogTitle>
          <DialogDescription>
            {member
              ? "แก้ได้เฉพาะช่องที่จำเป็น ข้อมูลอื่นไม่เปลี่ยน"
              : "สมาชิกใหม่จะเป็นสมาชิกทั่วไป แล้วเข้าระบบเองด้วยบัญชี @ku.th และรหัสนิสิตนี้"}
          </DialogDescription>
        </DialogHeader>
        {/* The content unmounts when the dialog closes, so the form starts
            fresh every time it opens. */}
        <MemberForm parts={parts} member={member} onSaved={onSaved} onCancel={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

const studentIdPattern = /^\d{10}$/;

function MemberForm({
  parts,
  member,
  onSaved,
  onCancel,
}: Pick<Props, "parts" | "member" | "onSaved"> & { onCancel: () => void }) {
  const [studentId, setStudentId] = useState(member?.student_id ?? "");
  const [name, setName] = useState(member?.name ?? "");
  const [nickname, setNickname] = useState(member?.nickname ?? "");
  const [partIds, setPartIds] = useState<Set<string>>(new Set(member?.parts.map((p) => p.id)));
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  // After linking, the student ID is how the member proved who they are.
  const studentIdLocked = member?.linked ?? false;

  function togglePart(id: string, checked: boolean) {
    setPartIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  }

  // Same rules as the API, checked first so mistakes show at once.
  function validate(): string | null {
    if (!studentIdPattern.test(studentId.trim())) return "รหัสนิสิตต้องเป็นตัวเลข 10 หลัก";
    if (name.trim() === "") return "กรอกชื่อ-นามสกุล";
    if (nickname.trim() === "") return "กรอกชื่อเล่น";
    if (partIds.size === 0) return "เลือกพาร์ทอย่างน้อย 1 พาร์ท";
    return null;
  }

  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const invalid = validate();
    if (invalid) {
      setError(invalid);
      return;
    }

    const input = {
      student_id: studentId.trim(),
      name: name.trim(),
      nickname: nickname.trim(),
      // Keep the club's part order.
      part_ids: parts.filter((p) => partIds.has(p.id)).map((p) => p.id),
    };

    setSaving(true);
    setError(null);
    try {
      let saved: Member;
      if (member === null) {
        saved = await createMember(input);
        toast.success(`เพิ่ม ${saved.nickname} แล้ว`);
      } else {
        const change = changedFields(member, input);
        if (Object.keys(change).length === 0) {
          onCancel(); // nothing to save
          return;
        }
        saved = await updateMember(member.id, change);
        toast.success(`บันทึกข้อมูล ${saved.nickname} แล้ว`);
      }
      onSaved(saved);
    } catch (err) {
      setError(err instanceof ApiError ? memberErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
      setSaving(false);
    }
  }

  return (
    <form onSubmit={onSubmit} noValidate className="flex flex-col gap-4">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="student-id">รหัสนิสิต</Label>
        <Input
          id="student-id"
          value={studentId}
          onChange={(e) => setStudentId(e.target.value)}
          inputMode="numeric"
          maxLength={10}
          autoComplete="off"
          disabled={studentIdLocked}
        />
        {studentIdLocked && (
          <p className="text-xs text-muted-foreground">
            แก้ไม่ได้ เพราะสมาชิกคนนี้ใช้รหัสนิสิตนี้ผูกบัญชี Google แล้ว
          </p>
        )}
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="name">ชื่อ-นามสกุล</Label>
        <Input id="name" value={name} onChange={(e) => setName(e.target.value)} maxLength={100} autoComplete="off" />
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="nickname">ชื่อเล่น</Label>
        <Input
          id="nickname"
          value={nickname}
          onChange={(e) => setNickname(e.target.value)}
          maxLength={50}
          autoComplete="off"
        />
      </div>

      <fieldset className="flex flex-col gap-2">
        <legend className="mb-1.5 text-sm font-medium">พาร์ท</legend>
        <div className="grid grid-cols-2 gap-2">
          {parts.map((p) => (
            <Label key={p.id} className="flex items-center gap-2 font-normal">
              <Checkbox checked={partIds.has(p.id)} onCheckedChange={(c) => togglePart(p.id, c === true)} />
              {p.name}
            </Label>
          ))}
        </div>
      </fieldset>

      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onCancel} disabled={saving}>
          ยกเลิก
        </Button>
        <Button type="submit" disabled={saving}>
          {saving ? "กำลังบันทึก..." : "บันทึก"}
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Only what changed, so PATCH never rewrites fields nobody touched. */
function changedFields(
  member: Member,
  input: { student_id: string; name: string; nickname: string; part_ids: string[] },
): MemberChange {
  const change: MemberChange = {};
  if (input.student_id !== member.student_id) change.student_id = input.student_id;
  if (input.name !== member.name) change.name = input.name;
  if (input.nickname !== member.nickname) change.nickname = input.nickname;
  const before = member.parts.map((p) => p.id);
  const sameParts =
    before.length === input.part_ids.length && before.every((id) => input.part_ids.includes(id));
  if (!sameParts) change.part_ids = input.part_ids;
  return change;
}
