"use client";

import { SearchIcon } from "lucide-react";
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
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
import { ApiError } from "@/lib/api";
import { eventErrorMessage, listSignups, type SignupList } from "@/lib/events";
import { statusLabels } from "@/lib/members";
import { setSongPlayers, songErrorMessage, type Song, type SongList } from "@/lib/songs";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  eventId: string;
  song: Song | null;
  onSaved: (list: SongList) => void;
};

// One seat in a song: a member in one part.
const seat = (userId: string, partId: string) => `${userId}:${partId}`;

/**
 * Management team: choose who plays which part in a song. Only the event's
 * sign-ups are offered, each under the parts they signed up for; a part can
 * have several people, and one person can play several parts.
 */
export function SongPlayersDialog({ open, onOpenChange, eventId, song, onSaved }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>จัดคนเล่น{song ? ` · ${song.title}` : ""}</DialogTitle>
          <DialogDescription>เลือกได้จากผู้สมัครงานนี้ ตามพาร์ทที่สมัคร (แก้พาร์ทของผู้สมัครได้ที่รายชื่อผู้สมัคร)</DialogDescription>
        </DialogHeader>
        {song && <PlayersForm eventId={eventId} song={song} onSaved={onSaved} onCancel={() => onOpenChange(false)} />}
      </DialogContent>
    </Dialog>
  );
}

function PlayersForm({
  eventId,
  song,
  onSaved,
  onCancel,
}: { eventId: string; song: Song; onSaved: (list: SongList) => void; onCancel: () => void }) {
  const [signups, setSignups] = useState<SignupList | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<Set<string>>(
    () => new Set(song.parts.flatMap((p) => p.players.map((pl) => seat(pl.user_id, p.part_id)))),
  );
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  // Loaded fresh each time: sign-ups may have changed since the page opened.
  useEffect(() => {
    let stale = false;
    listSignups(eventId)
      .then((l) => {
        if (!stale) setSignups(l);
      })
      .catch((err: unknown) => {
        if (!stale) {
          setLoadError(err instanceof ApiError ? eventErrorMessage(err.code, err.message) : "โหลดรายชื่อผู้สมัครไม่สำเร็จ");
        }
      });
    return () => {
      stale = true;
    };
  }, [eventId]);

  function toggle(key: string, on: boolean) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (on) next.add(key);
      else next.delete(key);
      return next;
    });
  }

  async function save() {
    const players = [...selected].map((key) => {
      const [user_id, part_id] = key.split(":");
      return { user_id, part_id };
    });
    setSaving(true);
    setError(null);
    try {
      onSaved(await setSongPlayers(song.id, players));
      toast.success("บันทึกคนเล่นแล้ว");
    } catch (err) {
      setError(err instanceof ApiError ? songErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
      setSaving(false);
    }
  }

  if (loadError) return <p className="py-4 text-center text-muted-foreground">{loadError}</p>;
  if (!signups) return <p className="py-4 text-center text-muted-foreground">กำลังโหลดรายชื่อผู้สมัคร...</p>;

  const q = query.trim().toLowerCase();
  const partsWithSignups = signups.parts.filter((p) => p.signups.length > 0);
  const people = new Set([...selected].map((key) => key.split(":")[0])).size;

  return (
    <div className="flex flex-col gap-4">
      <div className="relative">
        <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="ค้นหาชื่อเล่น / ชื่อ"
          aria-label="ค้นหาผู้สมัคร"
          className="pl-8"
        />
      </div>

      {partsWithSignups.length === 0 ? (
        <p className="py-4 text-center text-muted-foreground">ยังไม่มีผู้สมัครงานนี้</p>
      ) : (
        <div className="flex flex-col gap-3">
          {partsWithSignups.map((p) => {
            const shown = p.signups.filter(
              (s) => q === "" || s.nickname.toLowerCase().includes(q) || s.name.toLowerCase().includes(q),
            );
            if (shown.length === 0) return null;
            const count = p.signups.filter((s) => selected.has(seat(s.user_id, p.part_id))).length;
            return (
              <fieldset key={p.part_id} className="rounded-xl border">
                <legend className="sr-only">{p.part_name}</legend>
                <div className="flex items-center justify-between px-3 py-2">
                  <span className="font-medium">{p.part_name}</span>
                  <span className="text-sm text-muted-foreground">{count > 0 ? `เลือก ${count} คน` : "ยังไม่ได้เลือก"}</span>
                </div>
                <ul className="divide-y border-t">
                  {shown.map((s) => {
                    const key = seat(s.user_id, p.part_id);
                    const checked = selected.has(key);
                    // Inactive members cannot be added, but one already in
                    // the song can stay or be taken off.
                    const disabled = s.status !== "ACTIVE" && !checked;
                    const id = `seat-${key}`;
                    return (
                      <li key={key} className="flex items-center gap-2.5 px-3 py-2">
                        <Checkbox id={id} checked={checked} disabled={disabled} onCheckedChange={(v) => toggle(key, v === true)} />
                        <label htmlFor={id} className="flex min-w-0 flex-1 flex-col">
                          <span className="flex flex-wrap items-center gap-1.5">
                            <span className="font-medium">{s.nickname}</span>
                            {s.status !== "ACTIVE" && <Badge variant="secondary">{statusLabels[s.status]}</Badge>}
                          </span>
                          <span className="truncate text-xs text-muted-foreground">{s.name}</span>
                        </label>
                      </li>
                    );
                  })}
                </ul>
              </fieldset>
            );
          })}
        </div>
      )}

      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}

      <p className="text-sm text-muted-foreground">รวม {people} คนในเพลงนี้</p>

      <DialogFooter>
        <Button type="button" variant="outline" onClick={onCancel} disabled={saving}>
          ยกเลิก
        </Button>
        <Button type="button" onClick={save} disabled={saving}>
          {saving ? "กำลังบันทึก..." : "บันทึก"}
        </Button>
      </DialogFooter>
    </div>
  );
}
