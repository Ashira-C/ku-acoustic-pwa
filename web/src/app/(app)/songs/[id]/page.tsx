"use client";

import { MoreHorizontalIcon, StarIcon } from "lucide-react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { useAuth } from "@/components/auth-provider";
import { SongAvailability } from "@/components/songs/song-availability";
import { SongFormDialog } from "@/components/songs/song-form-dialog";
import { SongPlayersDialog } from "@/components/songs/song-players-dialog";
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
import { getEvent, type ClubEvent } from "@/lib/events";
import { statusLabels } from "@/lib/members";
import { hasRole } from "@/lib/session";
import { deleteSong, getSong, songErrorMessage, type Song, type SongList } from "@/lib/songs";

/**
 * Song Detail: who plays which part. Practice clips and comments join this
 * page in Phase 6. The management team can edit the song, choose its players
 * and see when the players are free.
 */
export default function SongDetailPage() {
  const { id } = useParams<{ id: string }>();
  const router = useRouter();
  const { user } = useAuth();
  const isManager = hasRole(user.role, "MANAGER");

  const [song, setSong] = useState<Song | null>(null);
  const [event, setEvent] = useState<ClubEvent | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [formOpen, setFormOpen] = useState(false);
  const [playersOpen, setPlayersOpen] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);

  useEffect(() => {
    let stale = false;
    getSong(id)
      .then(async (s) => {
        const e = await getEvent(s.event_id);
        if (!stale) {
          setSong(s);
          setEvent(e);
        }
      })
      .catch((err: unknown) => {
        if (!stale) {
          setLoadError(err instanceof ApiError ? songErrorMessage(err.code, err.message) : "โหลดเพลงไม่สำเร็จ");
        }
      });
    return () => {
      stale = true;
    };
  }, [id]);

  // Writes answer with the event's whole song list; keep this song from it.
  function fromList(list: SongList) {
    const s = list.songs.find((x) => x.id === id);
    if (s) setSong(s);
  }

  async function remove() {
    if (!song) return;
    setDeleting(true);
    try {
      await deleteSong(song.id);
      toast.success(`ลบเพลง ${song.title} แล้ว`);
      router.replace(`/events/${song.event_id}`);
    } catch (err) {
      toast.error(err instanceof ApiError ? songErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
      setDeleting(false);
      setConfirmDelete(false);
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
  if (!song || !event) {
    return <p className="py-10 text-center text-muted-foreground">กำลังโหลด...</p>;
  }

  const editable = isManager && event.status !== "CANCELLED";
  const iPlay = song.parts.some((p) => p.players.some((pl) => pl.user_id === user.id));

  return (
    <main className="mx-auto flex w-full max-w-2xl flex-1 flex-col gap-6 p-4 sm:p-6">
      <section className="flex flex-col gap-3">
        <div className="flex items-start justify-between gap-2">
          <div className="flex min-w-0 flex-col gap-1">
            <Link href={`/events/${event.id}`} className="truncate text-sm text-muted-foreground hover:underline">
              ← {event.title}
            </Link>
            <h1 className="text-2xl font-semibold">{song.title}</h1>
            {song.artist && <p className="text-muted-foreground">{song.artist}</p>}
            <div className="flex flex-wrap gap-1.5">
              {song.important && (
                <Badge variant="secondary">
                  <StarIcon data-icon="inline-start" />
                  เพลงสำคัญ
                </Badge>
              )}
              {iPlay && <Badge>คุณเล่น</Badge>}
            </div>
          </div>

          {editable && (
            <DropdownMenu modal={false}>
              <DropdownMenuTrigger asChild>
                <Button variant="ghost" size="icon" aria-label="จัดการเพลงนี้">
                  <MoreHorizontalIcon />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-44">
                <DropdownMenuItem onSelect={() => setPlayersOpen(true)}>จัดคนเล่น</DropdownMenuItem>
                <DropdownMenuItem onSelect={() => setFormOpen(true)}>แก้ไขเพลง</DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onSelect={() => setConfirmDelete(true)}>
                  ลบเพลง
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>

        {isManager && event.songs_published_at === null && (
          <p className="rounded-lg bg-muted p-3 text-sm text-muted-foreground">
            ยังไม่ประกาศรายชื่อเพลง — สมาชิกยังมองไม่เห็นเพลงนี้
          </p>
        )}
      </section>

      <section className="flex flex-col gap-3">
        <h2 className="text-lg font-semibold">
          คนเล่น <span className="text-sm font-normal text-muted-foreground">{song.people_count} คน</span>
        </h2>
        {song.parts.length === 0 ? (
          <p className="rounded-xl border border-dashed p-4 text-center text-sm text-destructive">ยังไม่มีคนเล่น</p>
        ) : (
          <ul className="flex flex-col gap-3">
            {song.parts.map((p) => (
              <li key={p.part_id} className="rounded-xl border">
                <div className="flex items-center justify-between px-3 py-2">
                  <span className="font-medium">{p.part_name}</span>
                  <span className="text-sm text-muted-foreground">{p.players.length} คน</span>
                </div>
                <ul className="divide-y border-t">
                  {p.players.map((pl) => (
                    <li key={pl.user_id} className="flex flex-col px-3 py-2">
                      <span className="flex flex-wrap items-center gap-1.5">
                        <span className="font-medium">{pl.nickname}</span>
                        {pl.user_id === user.id && <span className="text-xs text-muted-foreground">(คุณ)</span>}
                        {pl.status !== "ACTIVE" && <Badge variant="secondary">{statusLabels[pl.status]}</Badge>}
                      </span>
                      <span className="truncate text-xs text-muted-foreground">{pl.name}</span>
                    </li>
                  ))}
                </ul>
              </li>
            ))}
          </ul>
        )}
      </section>

      {isManager && <SongAvailability songId={song.id} event={event} />}

      <p className="rounded-xl border border-dashed p-4 text-center text-sm text-muted-foreground">
        คลิปซ้อมและคอมเมนต์ของเพลงนี้จะแสดงที่นี่
      </p>

      {editable && (
        <>
          <SongFormDialog
            open={formOpen}
            onOpenChange={setFormOpen}
            eventId={event.id}
            song={song}
            onSaved={(l) => {
              fromList(l);
              setFormOpen(false);
            }}
          />
          <SongPlayersDialog
            open={playersOpen}
            onOpenChange={setPlayersOpen}
            eventId={event.id}
            song={song}
            onSaved={(l) => {
              fromList(l);
              setPlayersOpen(false);
            }}
          />
        </>
      )}

      <AlertDialog open={confirmDelete} onOpenChange={(o) => !o && !deleting && setConfirmDelete(false)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>ลบเพลง {song.title}?</AlertDialogTitle>
            <AlertDialogDescription>รายชื่อคนเล่นของเพลงนี้จะถูกลบด้วย กู้คืนไม่ได้</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>ไม่ใช่ตอนนี้</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deleting}
              onClick={(e) => {
                e.preventDefault(); // keep the dialog open until the request finishes
                void remove();
              }}
            >
              {deleting ? "กำลังลบ..." : "ลบเพลง"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </main>
  );
}
