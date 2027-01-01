"use client";

import { ChevronDownIcon, ChevronUpIcon, MoreHorizontalIcon, PlusIcon, StarIcon } from "lucide-react";
import Link from "next/link";
import { Fragment, useEffect, useState } from "react";
import { toast } from "sonner";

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
import type { ClubEvent } from "@/lib/events";
import { statusLabels } from "@/lib/members";
import { hasRole, type UserSummary } from "@/lib/session";
import { deleteSong, listSongs, publishSongs, songErrorMessage, type Song, type SongList } from "@/lib/songs";

type Props = { event: ClubEvent; me: UserSummary };

// An action that waits for the user to confirm it in the dialog.
type Pending = {
  title: string;
  description: string;
  confirmLabel: string;
  destructive?: boolean;
  run: () => Promise<SongList>;
  success: string;
};

/**
 * The songs of an event as a compact table (an event can have a dozen songs);
 * a row opens to show who plays which part, one part per line. Members see
 * the list once the management team announces it; the team builds the list
 * (add, edit, delete, choose players) and announces or hides it.
 */
export function SongSection({ event, me }: Props) {
  const [list, setList] = useState<SongList | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [form, setForm] = useState<{ open: boolean; song: Song | null }>({ open: false, song: null });
  const [players, setPlayers] = useState<{ open: boolean; song: Song | null }>({ open: false, song: null });
  const [pending, setPending] = useState<Pending | null>(null);
  const [busy, setBusy] = useState(false);
  const [mineOnly, setMineOnly] = useState(false);
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());

  const isManager = hasRole(me.role, "MANAGER");
  const editable = isManager && event.status !== "CANCELLED";

  useEffect(() => {
    let stale = false;
    listSongs(event.id)
      .then((l) => {
        if (!stale) setList(l);
      })
      .catch((err: unknown) => {
        if (!stale) {
          setLoadError(err instanceof ApiError ? songErrorMessage(err.code, err.message) : "โหลดรายชื่อเพลงไม่สำเร็จ");
        }
      });
    return () => {
      stale = true;
    };
  }, [event.id, event.status]);

  async function confirm() {
    if (!pending) return;
    setBusy(true);
    try {
      setList(await pending.run());
      toast.success(pending.success);
    } catch (err) {
      toast.error(err instanceof ApiError ? songErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
    } finally {
      setBusy(false);
      setPending(null);
    }
  }

  if (loadError) return <p className="py-6 text-center text-muted-foreground">{loadError}</p>;
  if (!list) return <p className="py-6 text-center text-muted-foreground">กำลังโหลดรายชื่อเพลง...</p>;

  // Members: nothing to show until the team announces the songs.
  if (!isManager && !list.published) {
    return (
      <p className="rounded-xl border border-dashed p-4 text-center text-sm text-muted-foreground">
        ทีมบริหารกำลังจัดเพลง รายชื่อเพลงและคนเล่นจะแสดงที่นี่เมื่อประกาศ
      </p>
    );
  }

  const mine = (s: Song) => s.parts.some((p) => p.players.some((pl) => pl.user_id === me.id));
  const toggle = (id: string) =>
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">
          เพลง <span className="text-sm font-normal text-muted-foreground">{list.songs.length} เพลง</span>
        </h2>
        {editable && (
          <div className="flex gap-2">
            <Button variant="outline" size="sm" onClick={() => setForm({ open: true, song: null })}>
              <PlusIcon data-icon="inline-start" />
              เพิ่มเพลง
            </Button>
            {list.published ? (
              <Button
                variant="outline"
                size="sm"
                onClick={() =>
                  setPending({
                    title: "ซ่อนรายชื่อเพลงจากสมาชิก?",
                    description: "สมาชิกจะไม่เห็นเพลงและคนเล่นจนกว่าจะประกาศอีกครั้ง",
                    confirmLabel: "ซ่อน",
                    destructive: true,
                    run: () => publishSongs(event.id, false),
                    success: "ซ่อนรายชื่อเพลงแล้ว",
                  })
                }
              >
                ยกเลิกประกาศ
              </Button>
            ) : (
              <Button
                size="sm"
                disabled={list.songs.length === 0}
                onClick={() =>
                  setPending({
                    title: "ประกาศรายชื่อเพลง?",
                    description:
                      "สมาชิกจะเห็นทุกเพลงและคนเล่น และคนที่อยู่ในเพลงต้องกรอกเวลาว่าง แก้เพลงต่อได้หลังประกาศ (สมาชิกเห็นทันที)",
                    confirmLabel: "ประกาศ",
                    run: () => publishSongs(event.id, true),
                    success: "ประกาศรายชื่อเพลงแล้ว",
                  })
                }
              >
                ประกาศ
              </Button>
            )}
          </div>
        )}
      </div>

      {list.published && list.songs.some(mine) && (
        <p className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-muted p-3 text-sm">
          คุณเล่นในงานนี้ อย่าลืมกรอกเวลาว่างทุกสัปดาห์
          <Button size="sm" variant="outline" asChild>
            <Link href="/availability">กรอกเวลาว่าง</Link>
          </Button>
        </p>
      )}

      {isManager && !list.published && (
        <p className="rounded-lg bg-muted p-3 text-sm text-muted-foreground">
          ยังไม่ประกาศ — สมาชิกยังมองไม่เห็นเพลง จัดเพลงและคนเล่นให้เสร็จแล้วกด &quot;ประกาศ&quot;
        </p>
      )}

      {list.songs.length === 0 ? (
        <p className="rounded-xl border border-dashed p-4 text-center text-sm text-muted-foreground">ยังไม่มีเพลง</p>
      ) : (
        <>
          {list.songs.some(mine) && (
            <div className="flex gap-1" role="group" aria-label="แสดงเพลง">
              <Button size="sm" variant={mineOnly ? "ghost" : "secondary"} aria-pressed={!mineOnly} onClick={() => setMineOnly(false)}>
                ทั้งหมด
              </Button>
              <Button size="sm" variant={mineOnly ? "secondary" : "ghost"} aria-pressed={mineOnly} onClick={() => setMineOnly(true)}>
                เฉพาะที่ฉันเล่น ({list.songs.filter(mine).length})
              </Button>
            </div>
          )}
          <table className="w-full table-fixed text-sm">
            <colgroup>
              <col className="w-8" />
              <col />
              <col className="w-20" />
              <col className={editable ? "w-18" : "w-9"} />
            </colgroup>
            <thead>
              <tr className="border-b text-left text-xs text-muted-foreground">
                <th className="px-1 py-1.5 font-medium">#</th>
                <th className="px-1 py-1.5 font-medium">เพลง</th>
                <th className="px-1 py-1.5 font-medium">คนเล่น</th>
                <th className="px-1 py-1.5">
                  <span className="sr-only">ดูคนเล่นและจัดการ</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.songs.map((s, i) => {
                if (mineOnly && !mine(s)) return null;
                const open = expanded.has(s.id);
                const rowClass = mine(s) ? "bg-primary/5" : undefined;
                return (
                  <Fragment key={s.id}>
                    <tr className={open ? rowClass : `border-b ${rowClass ?? ""}`}>
                      <td className="px-1 py-2 align-top text-muted-foreground">{i + 1}</td>
                      <td className="px-1 py-2 align-top">
                        <div className="flex flex-wrap items-center gap-1">
                          <Link href={`/songs/${s.id}`} className="font-medium hover:underline">
                            {s.title}
                          </Link>
                          {s.important && <StarIcon className="size-3.5 text-muted-foreground" aria-label="เพลงสำคัญ" />}
                          {mine(s) && <Badge>คุณเล่น</Badge>}
                        </div>
                        {s.artist && <div className="text-xs text-muted-foreground">{s.artist}</div>}
                      </td>
                      <td className="px-1 py-2 align-top">
                        {s.people_count === 0 ? (
                          <span className="text-destructive">ยังไม่มี</span>
                        ) : (
                          `${s.people_count} คน`
                        )}
                      </td>
                      <td className="px-0 py-1 align-top">
                        <div className="flex justify-end">
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            aria-expanded={open}
                            aria-label={`${open ? "ซ่อน" : "ดู"}คนเล่นเพลง ${s.title}`}
                            onClick={() => toggle(s.id)}
                          >
                            {open ? <ChevronUpIcon /> : <ChevronDownIcon />}
                          </Button>
                          {editable && (
                            <SongMenu
                              song={s}
                              onEdit={() => setForm({ open: true, song: s })}
                              onPlayers={() => setPlayers({ open: true, song: s })}
                              onDelete={() =>
                                setPending({
                                  title: `ลบเพลง ${s.title}?`,
                                  description: "รายชื่อคนเล่น รอบซ้อม คลิป และคอมเมนต์ของเพลงนี้จะถูกลบด้วย กู้คืนไม่ได้",
                                  confirmLabel: "ลบเพลง",
                                  destructive: true,
                                  run: () => deleteSong(s.id),
                                  success: "ลบเพลงแล้ว",
                                })
                              }
                            />
                          )}
                        </div>
                      </td>
                    </tr>
                    {open && (
                      <tr className={`border-b ${rowClass ?? ""}`}>
                        <td />
                        <td colSpan={3} className="px-1 pb-2">
                          {s.parts.length === 0 ? (
                            <span className="text-destructive">ยังไม่มีคนเล่น</span>
                          ) : (
                            <dl className="flex flex-col gap-0.5">
                              {s.parts.map((p) => (
                                <div key={p.part_id} className="flex gap-2">
                                  <dt className="w-24 shrink-0 text-muted-foreground">{p.part_name}</dt>
                                  <dd className="min-w-0">
                                    {p.players.map((pl, n) => (
                                      <span key={pl.user_id}>
                                        {n > 0 && ", "}
                                        <span className={pl.user_id === me.id ? "font-medium" : undefined}>{pl.nickname}</span>
                                        {pl.status !== "ACTIVE" && (
                                          <span className="text-xs text-muted-foreground"> ({statusLabels[pl.status]})</span>
                                        )}
                                      </span>
                                    ))}
                                  </dd>
                                </div>
                              ))}
                            </dl>
                          )}
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </>
      )}

      {editable && (
        <>
          <SongFormDialog
            open={form.open}
            onOpenChange={(o) => setForm((f) => ({ ...f, open: o }))}
            eventId={event.id}
            song={form.song}
            onSaved={(l) => {
              setList(l);
              setForm((f) => ({ ...f, open: false }));
            }}
          />
          <SongPlayersDialog
            open={players.open}
            onOpenChange={(o) => setPlayers((p) => ({ ...p, open: o }))}
            eventId={event.id}
            song={players.song}
            onSaved={(l) => {
              setList(l);
              setPlayers((p) => ({ ...p, open: false }));
            }}
          />
        </>
      )}

      <AlertDialog open={pending !== null} onOpenChange={(o) => !o && !busy && setPending(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{pending?.title}</AlertDialogTitle>
            <AlertDialogDescription>{pending?.description}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>ไม่ใช่ตอนนี้</AlertDialogCancel>
            <AlertDialogAction
              variant={pending?.destructive ? "destructive" : "default"}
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

function SongMenu({ song, onEdit, onPlayers, onDelete }: { song: Song; onEdit: () => void; onPlayers: () => void; onDelete: () => void }) {
  return (
    // modal={false}: the menu opens dialogs (same as the members page).
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={`จัดการเพลง ${song.title}`}>
          <MoreHorizontalIcon />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-44">
        <DropdownMenuItem onSelect={onPlayers}>จัดคนเล่น</DropdownMenuItem>
        <DropdownMenuItem onSelect={onEdit}>แก้ไขเพลง</DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" onSelect={onDelete}>
          ลบเพลง
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
