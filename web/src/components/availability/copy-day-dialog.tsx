"use client";

import { useState } from "react";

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
import { formatDay } from "@/lib/events";

type Props = {
  from: string | null; // the day being copied
  days: string[]; // every day of the week
  onCopy: (to: string[]) => void;
  onClose: () => void;
};

/** Copy one day's free time to other days of the same week. */
export function CopyDayDialog({ from, days, onCopy, onClose }: Props) {
  return (
    <Dialog open={from !== null} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>คัดลอกเวลาว่าง</DialogTitle>
          <DialogDescription>
            {from ? `ใช้เวลาว่างของ${formatDay(from, true)}กับวันที่เลือก (แทนที่ของเดิมในวันนั้น)` : ""}
          </DialogDescription>
        </DialogHeader>
        {from && <CopyForm from={from} days={days} onCopy={onCopy} onCancel={onClose} />}
      </DialogContent>
    </Dialog>
  );
}

function CopyForm({ from, days, onCopy, onCancel }: { from: string; days: string[]; onCopy: (to: string[]) => void; onCancel: () => void }) {
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const others = days.filter((d) => d !== from);

  function toggle(day: string, on: boolean) {
    setPicked((prev) => {
      const next = new Set(prev);
      if (on) next.add(day);
      else next.delete(day);
      return next;
    });
  }

  return (
    <div className="flex flex-col gap-4">
      <ul className="flex flex-col gap-2">
        {others.map((d) => (
          <li key={d} className="flex items-center gap-2.5">
            <Checkbox id={`copy-${d}`} checked={picked.has(d)} onCheckedChange={(v) => toggle(d, v === true)} />
            <label htmlFor={`copy-${d}`}>{formatDay(d, true)}</label>
          </li>
        ))}
      </ul>
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onCancel}>
          ยกเลิก
        </Button>
        <Button type="button" disabled={picked.size === 0} onClick={() => onCopy([...picked])}>
          คัดลอก
        </Button>
      </DialogFooter>
    </div>
  );
}
