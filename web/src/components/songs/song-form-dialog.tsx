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
  createSong,
  songErrorMessage,
  updateSong,
  type Song,
  type SongChange,
  type SongInput,
  type SongList,
} from "@/lib/songs";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  eventId: string;
  song: Song | null; // null = add a new song
  onSaved: (list: SongList) => void;
};

/** Add a song to the event, or edit its title, artist and importance mark. */
export function SongFormDialog({ open, onOpenChange, eventId, song, onSaved }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{song ? "แก้ไขเพลง" : "เพิ่มเพลง"}</DialogTitle>
          <DialogDescription>จัดคนเล่นได้จากเมนู ⋯ ของเพลงหลังบันทึก</DialogDescription>
        </DialogHeader>
        {/* Unmounts when the dialog closes, so the form starts fresh. */}
        <SongForm eventId={eventId} song={song} onSaved={onSaved} onCancel={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

function SongForm({
  eventId,
  song,
  onSaved,
  onCancel,
}: Pick<Props, "eventId" | "song" | "onSaved"> & { onCancel: () => void }) {
  const [title, setTitle] = useState(song?.title ?? "");
  const [artist, setArtist] = useState(song?.artist ?? "");
  const [important, setImportant] = useState(song?.important ?? false);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (title.trim() === "") {
      setError("กรอกชื่อเพลง");
      return;
    }
    const input: SongInput = { title: title.trim(), artist: artist.trim(), important };

    setSaving(true);
    setError(null);
    try {
      let list: SongList;
      if (song === null) {
        list = await createSong(eventId, input);
        toast.success(`เพิ่มเพลง ${input.title} แล้ว`);
      } else {
        const change = changedFields(song, input);
        if (Object.keys(change).length === 0) {
          onCancel(); // nothing to save
          return;
        }
        list = await updateSong(song.id, change);
        toast.success("บันทึกเพลงแล้ว");
      }
      onSaved(list);
    } catch (err) {
      setError(err instanceof ApiError ? songErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
      setSaving(false);
    }
  }

  return (
    <form onSubmit={onSubmit} noValidate className="flex flex-col gap-4">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="song-title">ชื่อเพลง</Label>
        <Input id="song-title" value={title} onChange={(e) => setTitle(e.target.value)} maxLength={150} autoComplete="off" />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="song-artist">ศิลปิน (ไม่บังคับ)</Label>
        <Input id="song-artist" value={artist} onChange={(e) => setArtist(e.target.value)} maxLength={100} autoComplete="off" />
      </div>
      <div className="flex items-start gap-2">
        <Checkbox id="song-important" checked={important} onCheckedChange={(v) => setImportant(v === true)} className="mt-0.5" />
        <div className="flex flex-col gap-0.5">
          <Label htmlFor="song-important">เพลงสำคัญ</Label>
          <p className="text-xs text-muted-foreground">ระบบจัดตารางจะให้เพลงนี้ได้ซ้อมมากขึ้น</p>
        </div>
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

/** Only what changed, so PATCH never rewrites fields nobody touched. */
function changedFields(song: Song, input: SongInput): SongChange {
  const change: SongChange = {};
  if (input.title !== song.title) change.title = input.title;
  if (input.artist !== (song.artist ?? "")) change.artist = input.artist;
  if (input.important !== song.important) change.important = input.important;
  return change;
}
