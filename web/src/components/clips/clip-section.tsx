"use client";

import { ExternalLinkIcon, MessageCircleIcon, PlayIcon, PlusIcon, Trash2Icon } from "lucide-react";
import { useEffect, useState } from "react";

import { ClipComments } from "@/components/clips/clip-comments";
import { ClipFormDialog } from "@/components/clips/clip-form-dialog";
import { ConfirmDelete } from "@/components/clips/confirm-delete";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ApiError } from "@/lib/api";
import { clipErrorMessage, deleteClip, listClips, siteName, youtubeEmbed, type Clip } from "@/lib/clips";
import { formatDay } from "@/lib/events";
import { statusLabels } from "@/lib/members";

type Props = {
  songId: string;
  editable: boolean; // false on a cancelled event
};

/**
 * Practice clips of a song, by the day they were recorded (newest first).
 * Anyone who can see the song may add clips and comment.
 */
export function ClipSection({ songId, editable }: Props) {
  const [clips, setClips] = useState<Clip[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [formOpen, setFormOpen] = useState(false);
  const [deleting, setDeleting] = useState<Clip | null>(null);

  useEffect(() => {
    let stale = false;
    listClips(songId)
      .then((l) => {
        if (!stale) setClips(l.clips);
      })
      .catch((err: unknown) => {
        if (!stale) setError(err instanceof ApiError ? clipErrorMessage(err.code, err.message) : "โหลดคลิปไม่สำเร็จ");
      });
    return () => {
      stale = true;
    };
  }, [songId]);

  function setCount(id: string, count: number) {
    setClips((cs) => cs && cs.map((c) => (c.id === id ? { ...c, comment_count: count } : c)));
  }

  const days = [...new Set(clips?.map((c) => c.recorded_on))];

  return (
    <section className="flex flex-col gap-3">
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">
          คลิปซ้อม{" "}
          {clips && <span className="text-sm font-normal text-muted-foreground">{clips.length} คลิป</span>}
        </h2>
        {editable && clips && (
          <Button size="sm" variant="outline" onClick={() => setFormOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            เพิ่มคลิป
          </Button>
        )}
      </div>

      {error ? (
        <p className="py-4 text-center text-muted-foreground">{error}</p>
      ) : !clips ? (
        <p className="py-4 text-center text-muted-foreground">กำลังโหลดคลิป...</p>
      ) : clips.length === 0 ? (
        <p className="rounded-xl border border-dashed p-4 text-center text-sm text-muted-foreground">
          ยังไม่มีคลิปของเพลงนี้
        </p>
      ) : (
        days.map((day) => (
          <div key={day} className="flex flex-col gap-1.5">
            <h3 className="text-sm font-medium">{formatDay(day, true)}</h3>
            <ul className="flex flex-col gap-2">
              {clips
                .filter((c) => c.recorded_on === day)
                .map((c) => (
                  <ClipCard
                    key={c.id}
                    clip={c}
                    editable={editable}
                    onCount={(n) => setCount(c.id, n)}
                    onDelete={() => setDeleting(c)}
                  />
                ))}
            </ul>
          </div>
        ))
      )}

      <ClipFormDialog
        open={formOpen}
        onOpenChange={setFormOpen}
        songId={songId}
        onSaved={(l) => {
          setClips(l.clips);
          setFormOpen(false);
        }}
      />
      <ConfirmDelete
        open={deleting !== null}
        title="ลบคลิปนี้?"
        description="คอมเมนต์ของคลิปนี้จะถูกลบด้วย กู้คืนไม่ได้ (วิดีโอต้นทางไม่ถูกลบ)"
        success="ลบคลิปแล้ว"
        run={async () => {
          if (deleting) setClips((await deleteClip(deleting.id)).clips);
        }}
        onClose={() => setDeleting(null)}
      />
    </section>
  );
}

type CardProps = { clip: Clip; editable: boolean; onCount: (count: number) => void; onDelete: () => void };

function ClipCard({ clip, editable, onCount, onDelete }: CardProps) {
  const [playing, setPlaying] = useState(false);
  const [commentsOpen, setCommentsOpen] = useState(false);
  const site = clip.url && siteName(clip.url);
  const embed = clip.url && youtubeEmbed(clip.url);
  const title = clip.note ?? `คลิปจาก ${site}`;

  return (
    <li className="flex flex-col gap-2 rounded-xl border p-3">
      <div className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-0.5">
          <p className="font-medium break-words">{title}</p>
          <p className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
            <span title={clip.uploaded_by.name}>เพิ่มโดย {clip.uploaded_by.nickname}</span>
            {clip.uploaded_by.status !== "ACTIVE" && (
              <Badge variant="secondary">{statusLabels[clip.uploaded_by.status]}</Badge>
            )}
          </p>
        </div>
        {editable && clip.can_delete && (
          <Button variant="ghost" size="icon-sm" aria-label={`ลบ ${title}`} onClick={onDelete}>
            <Trash2Icon />
          </Button>
        )}
      </div>

      {/* The player loads only after a tap: a page full of clips stays light,
          and YouTube is not contacted before that. */}
      {playing && embed && (
        <iframe
          src={embed}
          title={title}
          className="aspect-video w-full rounded-lg"
          allow="autoplay; encrypted-media; fullscreen; picture-in-picture"
          allowFullScreen
          referrerPolicy="strict-origin-when-cross-origin"
        />
      )}

      <div className="flex flex-wrap items-center gap-2">
        {embed && !playing && (
          <Button size="sm" onClick={() => setPlaying(true)}>
            <PlayIcon data-icon="inline-start" />
            เล่น
          </Button>
        )}
        {clip.url && (
          <Button size="sm" variant="outline" className="max-w-full" asChild>
            <a href={clip.url} target="_blank" rel="noopener noreferrer">
              <ExternalLinkIcon data-icon="inline-start" />
              <span className="truncate">เปิดใน {site}</span>
            </a>
          </Button>
        )}
        <Button size="sm" variant="ghost" aria-expanded={commentsOpen} onClick={() => setCommentsOpen(!commentsOpen)}>
          <MessageCircleIcon data-icon="inline-start" />
          คอมเมนต์{clip.comment_count > 0 && ` (${clip.comment_count})`}
        </Button>
      </div>

      {commentsOpen && (
        <div className="border-t pt-3">
          <ClipComments clipId={clip.id} editable={editable} onCount={onCount} />
        </div>
      )}
    </li>
  );
}
