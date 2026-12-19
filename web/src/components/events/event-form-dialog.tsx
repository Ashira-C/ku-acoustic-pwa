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
import { Textarea } from "@/components/ui/textarea";
import { ApiError } from "@/lib/api";
import {
  createEvent,
  dayBefore,
  deadlineParts,
  deadlineValue,
  eventErrorMessage,
  updateEvent,
  type ClubEvent,
  type EventChange,
  type EventInput,
} from "@/lib/events";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  event: ClubEvent | null; // null = create a new event
  onSaved: (event: ClubEvent) => void;
};

/** Create an event, or edit its details (management team). */
export function EventFormDialog({ open, onOpenChange, event, onSaved }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{event ? "แก้ไขรายละเอียดงาน" : "สร้างงานใหม่"}</DialogTitle>
          <DialogDescription>
            {event
              ? "ปิดรับสมัครก่อนกำหนดได้ด้วยการตั้งวันเวลาปิดรับสมัครเป็นตอนนี้"
              : "สมาชิกทุกคนจะเห็นงานนี้และสมัครได้ทันทีหลังบันทึก"}
          </DialogDescription>
        </DialogHeader>
        {/* The content unmounts when the dialog closes, so the form starts
            fresh every time it opens. */}
        <EventForm event={event} onSaved={onSaved} onCancel={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

function EventForm({ event, onSaved, onCancel }: Pick<Props, "event" | "onSaved"> & { onCancel: () => void }) {
  const initialDeadline = event ? deadlineParts(event.signup_deadline) : { date: "", time: "23:59" };
  const [title, setTitle] = useState(event?.title ?? "");
  const [description, setDescription] = useState(event?.description ?? "");
  const [location, setLocation] = useState(event?.location ?? "");
  const [rehearsalStart, setRehearsalStart] = useState(event?.rehearsal_start_date ?? "");
  const [dressRehearsal, setDressRehearsal] = useState(event?.dress_rehearsal_date ?? "");
  const [performance, setPerformance] = useState(event?.performance_date ?? "");
  const [deadlineDate, setDeadlineDate] = useState(initialDeadline.date);
  const [deadlineTime, setDeadlineTime] = useState(initialDeadline.time);
  const [weekend, setWeekend] = useState(event?.weekend_rehearsals ?? false);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  // Sign-up must close before rehearsals start, so suggest the day before.
  function onRehearsalStartChange(value: string) {
    setRehearsalStart(value);
    if (value && !deadlineDate) setDeadlineDate(dayBefore(value));
  }

  // Same rules as the API, checked first so mistakes show at once.
  // YYYY-MM-DD strings compare correctly as text.
  function validate(): string | null {
    if (title.trim() === "") return "กรอกชื่องาน";
    if (!rehearsalStart) return "เลือกวันเริ่มซ้อม";
    if (!performance) return "เลือกวันแสดง";
    if (performance < rehearsalStart) return "วันแสดงต้องไม่ก่อนวันเริ่มซ้อม";
    if (dressRehearsal && (dressRehearsal < rehearsalStart || dressRehearsal > performance)) {
      return "วันซ้อมใหญ่ต้องอยู่ระหว่างวันเริ่มซ้อมกับวันแสดง";
    }
    if (!deadlineDate || !deadlineTime) return "เลือกวันและเวลาปิดรับสมัคร";
    if (deadlineDate >= rehearsalStart && !(deadlineDate === rehearsalStart && deadlineTime === "00:00")) {
      return "ต้องปิดรับสมัครก่อนเริ่มซ้อม (ไม่เกิน 00:00 ของวันเริ่มซ้อม)";
    }
    if (event === null && new Date(deadlineValue(deadlineDate, deadlineTime)) <= new Date()) {
      return "วันปิดรับสมัครต้องอยู่ในอนาคต";
    }
    return null;
  }

  async function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const invalid = validate();
    if (invalid) {
      setError(invalid);
      return;
    }

    const input: EventInput = {
      title: title.trim(),
      description: description.trim(),
      location: location.trim(),
      rehearsal_start_date: rehearsalStart,
      dress_rehearsal_date: dressRehearsal,
      performance_date: performance,
      signup_deadline: deadlineValue(deadlineDate, deadlineTime),
      weekend_rehearsals: weekend,
    };

    setSaving(true);
    setError(null);
    try {
      let saved: ClubEvent;
      if (event === null) {
        saved = await createEvent(input);
        toast.success(`สร้างงาน ${saved.title} แล้ว`);
      } else {
        const change = changedFields(event, input);
        if (Object.keys(change).length === 0) {
          onCancel(); // nothing to save
          return;
        }
        saved = await updateEvent(event.id, change);
        toast.success("บันทึกรายละเอียดงานแล้ว");
      }
      onSaved(saved);
    } catch (err) {
      setError(err instanceof ApiError ? eventErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
      setSaving(false);
    }
  }

  return (
    <form onSubmit={onSubmit} noValidate className="flex flex-col gap-4">
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="event-title">ชื่องาน</Label>
        <Input
          id="event-title"
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          maxLength={100}
          autoComplete="off"
        />
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="event-location">สถานที่ (ไม่บังคับ)</Label>
        <Input
          id="event-location"
          value={location}
          onChange={(e) => setLocation(e.target.value)}
          maxLength={200}
          autoComplete="off"
        />
      </div>

      <div className="flex flex-col gap-1.5">
        <Label htmlFor="event-description">รายละเอียด (ไม่บังคับ)</Label>
        <Textarea
          id="event-description"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          maxLength={2000}
          rows={3}
        />
      </div>

      <div className="grid grid-cols-2 gap-3">
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="event-rehearsal-start">วันเริ่มซ้อม</Label>
          <Input
            id="event-rehearsal-start"
            type="date"
            value={rehearsalStart}
            onChange={(e) => onRehearsalStartChange(e.target.value)}
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="event-performance">วันแสดง</Label>
          <Input
            id="event-performance"
            type="date"
            value={performance}
            min={rehearsalStart || undefined}
            onChange={(e) => setPerformance(e.target.value)}
          />
        </div>
        <div className="col-span-2 flex flex-col gap-1.5">
          <Label htmlFor="event-dress">วันซ้อมใหญ่ (ไม่บังคับ)</Label>
          <div className="flex gap-2">
            <Input
              id="event-dress"
              type="date"
              value={dressRehearsal}
              min={rehearsalStart || undefined}
              max={performance || undefined}
              onChange={(e) => setDressRehearsal(e.target.value)}
            />
            {dressRehearsal && (
              <Button type="button" variant="ghost" onClick={() => setDressRehearsal("")}>
                ล้าง
              </Button>
            )}
          </div>
        </div>
      </div>

      <fieldset className="flex flex-col gap-1.5">
        <legend className="mb-1.5 text-sm font-medium">ปิดรับสมัคร (เวลาไทย)</legend>
        <div className="grid grid-cols-[1fr_auto] gap-2">
          <Input
            type="date"
            aria-label="วันปิดรับสมัคร"
            value={deadlineDate}
            max={rehearsalStart || undefined}
            onChange={(e) => setDeadlineDate(e.target.value)}
          />
          <Input
            type="time"
            aria-label="เวลาปิดรับสมัคร"
            value={deadlineTime}
            onChange={(e) => setDeadlineTime(e.target.value)}
            className="w-28"
          />
        </div>
        <p className="text-xs text-muted-foreground">ต้องปิดก่อนวันเริ่มซ้อม เพื่อให้ทีมบริหารจัดเพลงได้ทัน</p>
      </fieldset>

      <div className="flex items-start gap-2">
        <Checkbox
          id="event-weekend"
          checked={weekend}
          onCheckedChange={(v) => setWeekend(v === true)}
          className="mt-0.5"
        />
        <div className="flex flex-col gap-0.5">
          <Label htmlFor="event-weekend">ซ้อมเสาร์–อาทิตย์ได้</Label>
          <p className="text-xs text-muted-foreground">เปิดเฉพาะงานเร่ง ปกติจัดซ้อมแค่จันทร์–ศุกร์</p>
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
function changedFields(event: ClubEvent, input: EventInput): EventChange {
  const change: EventChange = {};
  if (input.title !== event.title) change.title = input.title;
  if (input.description !== event.description) change.description = input.description;
  if (input.location !== (event.location ?? "")) change.location = input.location;
  if (input.rehearsal_start_date !== event.rehearsal_start_date) change.rehearsal_start_date = input.rehearsal_start_date;
  if (input.dress_rehearsal_date !== (event.dress_rehearsal_date ?? "")) {
    change.dress_rehearsal_date = input.dress_rehearsal_date;
  }
  if (input.performance_date !== event.performance_date) change.performance_date = input.performance_date;
  if (new Date(input.signup_deadline).getTime() !== new Date(event.signup_deadline).getTime()) {
    change.signup_deadline = input.signup_deadline;
  }
  if (input.weekend_rehearsals !== event.weekend_rehearsals) change.weekend_rehearsals = input.weekend_rehearsals;
  return change;
}
