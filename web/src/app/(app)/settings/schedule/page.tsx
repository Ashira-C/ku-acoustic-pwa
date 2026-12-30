"use client";

import Link from "next/link";
import { useEffect, useState, type ReactNode } from "react";
import { toast } from "sonner";

import { useAuth } from "@/components/auth-provider";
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
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ApiError } from "@/lib/api";
import { formatDeadline } from "@/lib/events";
import {
  getScheduleSettings,
  minFree,
  resetScheduleSettings,
  saveScheduleSettings,
  scheduleErrorMessage,
  settingsErrorMessage,
  type ScheduleSettings,
  type ScheduleSettingsView,
} from "@/lib/schedule";
import { hasRole } from "@/lib/session";

// The form keeps what was typed; thresholds are typed as percentages.
type Form = {
  availability: string;
  mark: string;
  fairness: string;
  practiced: string;
  normal: string;
  important: string;
  perWeek: string;
  perDay: string;
};
type Field = keyof Form;
type Errors = Partial<Record<Field, string>>;

const percent = (share: number) => String(Number((share * 100).toFixed(2)));

function toForm(s: ScheduleSettings): Form {
  return {
    availability: String(s.weights.availability),
    mark: String(s.weights.mark),
    fairness: String(s.weights.fairness),
    practiced: String(s.weights.practiced),
    normal: percent(s.thresholds.normal),
    important: percent(s.thresholds.important),
    perWeek: String(s.limits.per_week),
    perDay: String(s.limits.per_day),
  };
}

const sameForm = (a: Form, b: Form) => (Object.keys(a) as Field[]).every((k) => a[k].trim() === b[k].trim());

/** The same rules as the API (schedule.Settings.Validate), with Thai messages per field. */
function check(f: Form): { settings: ScheduleSettings | null; errors: Errors } {
  const errors: Errors = {};
  const num = (k: Field) => (f[k].trim() === "" ? NaN : Number(f[k]));
  const weight = (k: Field, zeroOK: boolean) => {
    const v = num(k);
    if (!Number.isFinite(v) || v > 1000 || v < 0 || (v === 0 && !zeroOK)) {
      errors[k] = zeroOK ? "ใส่ 0 ถึง 1000" : "ใส่มากกว่า 0 ถึง 1000";
    }
    return v;
  };
  const availability = weight("availability", false);
  const mark = weight("mark", true);
  const fairness = weight("fairness", true);
  const practiced = weight("practiced", true);

  const normal = num("normal");
  const important = num("important");
  if (!Number.isFinite(normal) || normal <= 50 || normal > 100) errors.normal = "ใส่มากกว่า 50 ถึง 100";
  if (!Number.isFinite(important) || important <= 50 || important > 100) errors.important = "ใส่มากกว่า 50 ถึง 100";
  else if (!errors.normal && important > normal) errors.important = "ต้องไม่สูงกว่าเกณฑ์เพลงปกติ";

  const perWeek = num("perWeek");
  const perDay = num("perDay");
  if (!Number.isInteger(perWeek) || perWeek < 1 || perWeek > 14) errors.perWeek = "ใส่จำนวนเต็ม 1 ถึง 14";
  if (!Number.isInteger(perDay) || perDay < 1 || perDay > 4) errors.perDay = "ใส่จำนวนเต็ม 1 ถึง 4";
  else if (!errors.perWeek && perDay > perWeek) errors.perDay = "ต้องไม่เกินรอบต่อสัปดาห์";

  if (Object.keys(errors).length > 0) return { settings: null, errors };
  return {
    settings: {
      weights: { availability, mark, fairness, practiced },
      thresholds: { normal: Number((normal / 100).toFixed(4)), important: Number((important / 100).toFixed(4)) },
      limits: { per_week: perWeek, per_day: perDay },
    },
    errors,
  };
}

/**
 * Settings of the weekly rehearsal scheduler. The management team can read
 * them (to understand a schedule); only the ADMIN changes or resets them.
 */
export default function ScheduleSettingsPage() {
  const { user } = useAuth();
  if (!hasRole(user.role, "MANAGER")) {
    return (
      <main className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
        <p>หน้านี้สำหรับทีมบริหารเท่านั้น</p>
        <Button variant="outline" asChild>
          <Link href="/">กลับหน้าแรก</Link>
        </Button>
      </main>
    );
  }
  return <SettingsView canEdit={hasRole(user.role, "ADMIN")} />;
}

function SettingsView({ canEdit }: { canEdit: boolean }) {
  const [view, setView] = useState<ScheduleSettingsView | null>(null);
  const [form, setForm] = useState<Form | null>(null);
  const [errors, setErrors] = useState<Errors>({});
  const [loadError, setLoadError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [confirmReset, setConfirmReset] = useState(false);

  useEffect(() => {
    let stale = false;
    getScheduleSettings()
      .then((v) => {
        if (!stale) {
          setView(v);
          setForm(toForm(v.settings));
        }
      })
      .catch((err: unknown) => {
        if (!stale) setLoadError(err instanceof ApiError ? scheduleErrorMessage(err.code) : "โหลดการตั้งค่าไม่สำเร็จ");
      });
    return () => {
      stale = true;
    };
  }, []);

  function applied(v: ScheduleSettingsView) {
    setView(v);
    setForm(toForm(v.settings));
    setErrors({});
  }

  async function save() {
    if (!form) return;
    const { settings, errors: errs } = check(form);
    setErrors(errs);
    if (!settings) {
      // The first wrong field may be off screen (the save bar sits at the bottom).
      const first = (Object.keys(form) as Field[]).find((k) => errs[k]);
      if (first) document.getElementById(first)?.focus();
      return;
    }
    setSaving(true);
    try {
      applied(await saveScheduleSettings(settings));
      toast.success("บันทึกการตั้งค่าแล้ว มีผลกับตารางที่จัดครั้งถัดไป");
    } catch (err) {
      toast.error(err instanceof ApiError ? settingsErrorMessage(err.code, err.message) : "บันทึกไม่สำเร็จ ลองอีกครั้ง");
    } finally {
      setSaving(false);
    }
  }

  async function reset() {
    setSaving(true);
    try {
      applied(await resetScheduleSettings());
      toast.success("กลับไปใช้ค่าเริ่มต้นแล้ว");
    } catch (err) {
      toast.error(err instanceof ApiError ? settingsErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
    } finally {
      setSaving(false);
      setConfirmReset(false);
    }
  }

  if (loadError) return <p className="py-10 text-center text-muted-foreground">{loadError}</p>;
  if (!view || !form) return <p className="py-10 text-center text-muted-foreground">กำลังโหลด...</p>;

  const defaults = toForm(view.defaults);
  const dirty = !sameForm(form, toForm(view.settings));
  const preview = check(form).settings ?? view.settings;
  const field = (k: Field, label: string, unit: string, help: string) => (
    <NumberField
      id={k}
      label={label}
      unit={unit}
      help={help}
      value={form[k]}
      defaultValue={defaults[k]}
      error={errors[k]}
      readOnly={!canEdit}
      onChange={(v) => {
        setForm({ ...form, [k]: v });
        if (errors[k]) setErrors({ ...errors, [k]: undefined });
      }}
    />
  );

  return (
    <main className="mx-auto flex w-full max-w-2xl flex-1 flex-col gap-6 p-4 pb-28 sm:p-6 sm:pb-28">
      <header className="flex flex-col gap-1">
        <Link href="/" className="text-sm text-muted-foreground hover:underline">
          ← หน้าแรก
        </Link>
        <h1 className="text-2xl font-semibold">ตั้งค่าการจัดตารางซ้อม</h1>
        <p className="text-sm text-muted-foreground">
          ระบบจัดตารางทุกวันจันทร์ 06:00 ค่าที่แก้มีผลกับตารางที่จัดครั้งถัดไป ตารางที่ออกแล้วไม่เปลี่ยน
        </p>
        <p className="text-sm text-muted-foreground">
          {view.customized && view.updated_at
            ? `แก้ล่าสุด ${formatDeadline(view.updated_at)}`
            : "ตอนนี้ใช้ค่าเริ่มต้นทั้งหมด"}
          {!canEdit && " · แอดมินเท่านั้นที่แก้ค่าได้"}
        </p>
      </header>

      <Section
        title="คะแนนของแต่ละรอบ"
        description="ระบบให้คะแนนทุกช่วงเวลาที่ซ้อมได้ แล้วจองรอบที่คะแนนสูงสุดก่อนทีละรอบ ตัวเลขยิ่งมาก ปัจจัยนั้นยิ่งมีผล"
      >
        {field("availability", "คนมาได้", "คะแนน", "ได้เต็มเมื่อทุกคนในเพลงมาได้ มาได้ครึ่งเดียวได้ครึ่งเดียว")}
        {field("mark", "เพลงสำคัญ", "คะแนน", "บวกให้เพลงที่ทีมบริหาร mark ว่าสำคัญ")}
        {field("fairness", "ชดเชยเพลงที่ซ้อมน้อย", "คะแนน", "บวกให้เพลงที่สัปดาห์ก่อนๆ ได้ซ้อมน้อยกว่าเพลงอื่นในงาน")}
        {field("practiced", "หักเมื่อซ้อมแล้วในสัปดาห์", "คะแนน/รอบ", "หักต่อรอบที่เพลงได้ไปแล้วในสัปดาห์นี้ ให้เพลงอื่นได้เวลาดีๆ บ้าง")}
      </Section>

      <Section
        title="ต้องมากี่คนถึงจะจองรอบ"
        description="สัดส่วนของคนในเพลงที่ต้องว่างพร้อมกันตลอด 1.5 ชม. ต้องมากกว่าครึ่งเสมอ ปัดขึ้นเป็นจำนวนคน"
      >
        {field("normal", "เพลงปกติ", "%", "")}
        {field("important", "เพลงสำคัญ", "%", "ตั้งต่ำกว่าเพลงปกติได้ จะได้ซ้อมแม้คนว่างไม่ครบ")}
        <ThresholdPreview normal={preview.thresholds.normal} important={preview.thresholds.important} />
      </Section>

      <Section title="จำนวนรอบสูงสุดต่อเพลง" description="รอบละ 1.5 ชม. ซ้อมต่อเนื่อง 2 รอบในวันเดียว = 3 ชม. (รอบที่สองย้ายห้อง)">
        {field("perWeek", "ต่อสัปดาห์", "รอบ", "")}
        {field("perDay", "ต่อวัน", "รอบ", "")}
      </Section>

      {canEdit && (
        <div className="fixed inset-x-0 bottom-0 border-t bg-background/95 p-3 backdrop-blur">
          <div className="mx-auto flex w-full max-w-2xl flex-wrap items-center justify-end gap-2">
            {view.customized && !dirty && (
              <Button variant="ghost" disabled={saving} onClick={() => setConfirmReset(true)}>
                คืนค่าเริ่มต้น
              </Button>
            )}
            {dirty && (
              <Button
                variant="ghost"
                disabled={saving}
                onClick={() => {
                  setForm(toForm(view.settings));
                  setErrors({});
                }}
              >
                ยกเลิกการแก้
              </Button>
            )}
            <Button disabled={!dirty || saving} onClick={() => void save()}>
              {saving ? "กำลังบันทึก..." : "บันทึก"}
            </Button>
          </div>
        </div>
      )}

      <AlertDialog open={confirmReset} onOpenChange={(o) => !o && !saving && setConfirmReset(false)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>คืนค่าเริ่มต้นทั้งหมด?</AlertDialogTitle>
            <AlertDialogDescription>
              ทุกค่าจะกลับเป็นค่าเริ่มต้นของระบบ มีผลกับตารางที่จัดครั้งถัดไป ตารางที่ออกแล้วไม่เปลี่ยน
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={saving}>ไม่ใช่ตอนนี้</AlertDialogCancel>
            <AlertDialogAction
              disabled={saving}
              onClick={(e) => {
                e.preventDefault(); // keep the dialog open until the request finishes
                void reset();
              }}
            >
              {saving ? "กำลังดำเนินการ..." : "คืนค่าเริ่มต้น"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </main>
  );
}

function Section({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3">
      <div>
        <h2 className="text-lg font-semibold">{title}</h2>
        <p className="text-sm text-muted-foreground">{description}</p>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">{children}</div>
    </section>
  );
}

type FieldProps = {
  id: string;
  label: string;
  unit: string;
  help: string;
  value: string;
  defaultValue: string;
  error?: string;
  readOnly: boolean;
  onChange: (v: string) => void;
};

function NumberField({ id, label, unit, help, value, defaultValue, error, readOnly, onChange }: FieldProps) {
  const changed = value.trim() !== defaultValue;
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <div className="flex items-center gap-2">
        <Input
          id={id}
          type="number"
          inputMode="decimal"
          className="w-28"
          value={value}
          readOnly={readOnly}
          aria-invalid={error ? true : undefined}
          aria-describedby={`${id}-hint`}
          onChange={(e) => onChange(e.target.value)}
        />
        <span className="text-sm text-muted-foreground">{unit}</span>
      </div>
      <p id={`${id}-hint`} className={error ? "text-xs text-destructive" : "text-xs text-muted-foreground"}>
        {error ?? (
          <>
            {help && `${help} · `}
            {changed ? `ค่าเริ่มต้น ${defaultValue}` : "ค่าเริ่มต้น"}
          </>
        )}
      </p>
    </div>
  );
}

/** How many players must be free for songs of each size, with the shares typed. */
function ThresholdPreview({ normal, important }: { normal: number; important: number }) {
  const sizes = [2, 3, 4, 5, 6, 8];
  return (
    <div className="sm:col-span-2">
      <table className="w-full table-fixed text-sm">
        <thead>
          <tr className="border-b text-left text-xs text-muted-foreground">
            <th className="w-28 px-1 py-1.5 font-medium">คนในเพลง</th>
            {sizes.map((n) => (
              <th key={n} className="px-1 py-1.5 text-center font-medium">
                {n}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {[
            { label: "เพลงปกติต้องมา", share: normal },
            { label: "เพลงสำคัญต้องมา", share: important },
          ].map((row) => (
            <tr key={row.label} className="border-b">
              <td className="px-1 py-1.5 text-muted-foreground">{row.label}</td>
              {sizes.map((n) => {
                const need = minFree(row.share, n);
                return (
                  <td key={n} className={need === n ? "px-1 py-1.5 text-center font-medium" : "px-1 py-1.5 text-center"}>
                    {need}
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
      <p className="mt-1 text-xs text-muted-foreground">ตัวหนา = ต้องมาครบทุกคน</p>
    </div>
  );
}
