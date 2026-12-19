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
import { createRoom, roomErrorMessage, updateRoom, type Room } from "@/lib/rooms";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  room: Room | null; // null = add a new room
  onSaved: (room: Room) => void;
};

/** Add a rehearsal room, or rename one (ADMIN). */
export function RoomNameDialog({ open, onOpenChange, room, onSaved }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{room ? "เปลี่ยนชื่อห้อง" : "เพิ่มห้องซ้อม"}</DialogTitle>
          <DialogDescription>ชื่อห้องต้องไม่ซ้ำกัน (ไม่สนตัวพิมพ์เล็ก-ใหญ่)</DialogDescription>
        </DialogHeader>
        {/* Unmounts when the dialog closes, so the form starts fresh. */}
        <NameForm room={room} onSaved={onSaved} onCancel={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

function NameForm({ room, onSaved, onCancel }: Pick<Props, "room" | "onSaved"> & { onCancel: () => void }) {
  const [name, setName] = useState(room?.name ?? "");
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const trimmed = name.trim();
    if (trimmed === "") {
      setError("กรอกชื่อห้อง");
      return;
    }
    if (room && trimmed === room.name) {
      onCancel(); // nothing to save
      return;
    }
    setSaving(true);
    setError(null);
    try {
      const saved = room ? await updateRoom(room.id, { name: trimmed }) : await createRoom(trimmed);
      toast.success(room ? "เปลี่ยนชื่อห้องแล้ว" : `เพิ่ม${saved.name}แล้ว`);
      onSaved(saved);
    } catch (err) {
      setError(err instanceof ApiError ? roomErrorMessage(err.code) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
      setSaving(false);
    }
  }

  return (
    <form onSubmit={onSubmit} noValidate className="flex flex-col gap-4">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="room-name">ชื่อห้อง</Label>
        <Input id="room-name" value={name} onChange={(e) => setName(e.target.value)} maxLength={50} autoComplete="off" />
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
          {saving ? "กำลังบันทึก..." : "บันทึก"}
        </Button>
      </DialogFooter>
    </form>
  );
}
