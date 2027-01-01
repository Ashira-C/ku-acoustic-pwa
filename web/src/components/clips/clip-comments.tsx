"use client";

import { useEffect, useState, type FormEvent } from "react";

import { ConfirmDelete } from "@/components/clips/confirm-delete";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { ApiError } from "@/lib/api";
import {
  addComment,
  clipErrorMessage,
  deleteComment,
  editComment,
  listComments,
  MAX_COMMENT,
  type ClipComment,
  type CommentList,
} from "@/lib/clips";
import { formatDeadline } from "@/lib/events";
import { statusLabels } from "@/lib/members";

type Props = {
  clipId: string;
  editable: boolean; // false on a cancelled event
  onCount: (count: number) => void; // keeps the number on the clip right
};

/** Comments of one clip, loaded when they are opened. */
export function ClipComments({ clipId, editable, onCount }: Props) {
  const [comments, setComments] = useState<ClipComment[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);

  useEffect(() => {
    let stale = false;
    listComments(clipId)
      .then((l) => {
        if (!stale) setComments(l.comments);
      })
      .catch((err: unknown) => {
        if (!stale) {
          setError(err instanceof ApiError ? clipErrorMessage(err.code, err.message) : "โหลดคอมเมนต์ไม่สำเร็จ");
        }
      });
    return () => {
      stale = true;
    };
  }, [clipId]);

  function show(list: CommentList) {
    setComments(list.comments);
    onCount(list.comments.length);
  }

  if (error) return <p className="text-sm text-muted-foreground">{error}</p>;
  if (!comments) return <p className="text-sm text-muted-foreground">กำลังโหลดคอมเมนต์...</p>;

  return (
    <div className="flex flex-col gap-3">
      {comments.length === 0 && <p className="text-sm text-muted-foreground">ยังไม่มีคอมเมนต์</p>}
      <ul className="flex flex-col gap-3">
        {comments.map((c) => (
          <li key={c.id} className="flex flex-col gap-0.5">
            <p className="flex flex-wrap items-center gap-x-1.5 text-sm">
              <span className="font-medium" title={c.author.name}>
                {c.author.nickname}
              </span>
              {c.author.status !== "ACTIVE" && <Badge variant="secondary">{statusLabels[c.author.status]}</Badge>}
              <span className="text-xs text-muted-foreground">
                {formatDeadline(c.created_at)}
                {c.edited_at && " · แก้ไขแล้ว"}
              </span>
            </p>
            {editingId === c.id ? (
              <CommentForm
                label="แก้ไขคอมเมนต์"
                initial={c.content}
                submitLabel="บันทึก"
                onSubmit={async (text) => {
                  show(await editComment(c.id, text));
                  setEditingId(null);
                }}
                onCancel={() => setEditingId(null)}
              />
            ) : (
              <>
                <p className="text-sm break-words whitespace-pre-wrap">{c.content}</p>
                {editable && (c.can_edit || c.can_delete) && (
                  <div className="-ml-2 flex gap-1">
                    {c.can_edit && (
                      <Button variant="ghost" size="xs" onClick={() => setEditingId(c.id)}>
                        แก้ไข
                      </Button>
                    )}
                    {c.can_delete && (
                      <Button variant="ghost" size="xs" onClick={() => setDeletingId(c.id)}>
                        ลบ
                      </Button>
                    )}
                  </div>
                )}
              </>
            )}
          </li>
        ))}
      </ul>

      {editable && (
        <CommentForm
          label="เขียนคอมเมนต์"
          submitLabel="ส่ง"
          onSubmit={async (text) => show(await addComment(clipId, text))}
        />
      )}

      <ConfirmDelete
        open={deletingId !== null}
        title="ลบคอมเมนต์นี้?"
        description="กู้คืนไม่ได้"
        success="ลบคอมเมนต์แล้ว"
        run={async () => {
          if (deletingId) show(await deleteComment(deletingId));
        }}
        onClose={() => setDeletingId(null)}
      />
    </div>
  );
}

type FormProps = {
  label: string;
  initial?: string;
  submitLabel: string;
  onSubmit: (text: string) => Promise<void>;
  onCancel?: () => void;
};

/** Enter makes a new line; only the button sends, so a phone never sends early. */
function CommentForm({ label, initial = "", submitLabel, onSubmit, onCancel }: FormProps) {
  const [text, setText] = useState(initial);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setSaving(true);
    setError(null);
    try {
      await onSubmit(text.trim());
      setText("");
    } catch (err) {
      // The text stays, so nothing typed is lost.
      setError(err instanceof ApiError ? clipErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
    }
    setSaving(false);
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-2">
      <Textarea
        aria-label={label}
        placeholder={label}
        value={text}
        onChange={(e) => setText(e.target.value)}
        maxLength={MAX_COMMENT}
        disabled={saving}
      />
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <div className="flex justify-end gap-2">
        {onCancel && (
          <Button type="button" variant="outline" size="sm" onClick={onCancel} disabled={saving}>
            ยกเลิก
          </Button>
        )}
        <Button type="submit" size="sm" disabled={saving || text.trim() === ""}>
          {saving ? "กำลังบันทึก..." : submitLabel}
        </Button>
      </div>
    </form>
  );
}
