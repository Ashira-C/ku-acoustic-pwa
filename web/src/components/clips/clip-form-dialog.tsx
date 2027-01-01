"use client";

import { useState, type FormEvent } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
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
import { addClipLink, cleanLink, clipErrorMessage, MAX_NOTE, type ClipList } from "@/lib/clips";
import { todayInBangkok } from "@/lib/events";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  songId: string;
  onSaved: (list: ClipList) => void;
};

/** Add a practice clip as a link. Clips are not edited, only deleted. */
export function ClipFormDialog({ open, onOpenChange, songId, onSaved }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>เพิ่มคลิปซ้อม</DialogTitle>
          <DialogDescription>
            วางลิงก์จาก YouTube, Google Drive หรือเว็บอื่น และเปิดสิทธิ์ให้คนที่มีลิงก์ดูได้
          </DialogDescription>
        </DialogHeader>
        {/* Unmounts when the dialog closes, so the form starts fresh. */}
        <ClipForm songId={songId} onSaved={onSaved} onCancel={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

function ClipForm({ songId, onSaved, onCancel }: Pick<Props, "songId" | "onSaved"> & { onCancel: () => void }) {
  const today = todayInBangkok();
  const [link, setLink] = useState("");
  const [recordedOn, setRecordedOn] = useState(today);
  const [note, setNote] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const url = cleanLink(link);
    if (url === null) {
      setError(link.trim() === "" ? "วางลิงก์ของคลิป" : "ลิงก์ไม่ถูกต้อง ลองคัดลอกลิงก์มาวางใหม่ทั้งหมด");
      return;
    }
    if (recordedOn === "" || recordedOn > today) {
      setError("วันที่ถ่ายต้องเป็นวันนี้หรือก่อนหน้านี้");
      return;
    }

    setSaving(true);
    setError(null);
    try {
      const list = await addClipLink(songId, { url, note: note.trim(), recorded_on: recordedOn });
      toast.success("เพิ่มคลิปแล้ว");
      onSaved(list);
    } catch (err) {
      setError(err instanceof ApiError ? clipErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
      setSaving(false);
    }
  }

  return (
    <form onSubmit={onSubmit} noValidate className="flex flex-col gap-4">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="clip-link">ลิงก์</Label>
        <Input
          id="clip-link"
          inputMode="url"
          placeholder="https://"
          value={link}
          onChange={(e) => setLink(e.target.value)}
          autoComplete="off"
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="clip-date">วันที่ถ่าย</Label>
        <Input id="clip-date" type="date" max={today} value={recordedOn} onChange={(e) => setRecordedOn(e.target.value)} />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="clip-note">โน้ต (ไม่บังคับ)</Label>
        <Input
          id="clip-note"
          placeholder="เช่น รอบ 2 ท่อนโซโล่"
          value={note}
          onChange={(e) => setNote(e.target.value)}
          maxLength={MAX_NOTE}
          autoComplete="off"
        />
      </div>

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
          {saving ? "กำลังบันทึก..." : "เพิ่มคลิป"}
        </Button>
      </DialogFooter>
    </form>
  );
}
