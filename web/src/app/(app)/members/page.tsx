"use client";

import { PlusIcon, SearchIcon } from "lucide-react";
import Link from "next/link";
import { useEffect, useMemo, useState } from "react";

import { useAuth } from "@/components/auth-provider";
import { MemberActions } from "@/components/members/member-actions";
import { MemberFormDialog } from "@/components/members/member-form-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ApiError } from "@/lib/api";
import {
  listMembers,
  listParts,
  memberErrorMessage,
  roleLabels,
  statusLabels,
  type Member,
  type MemberStatus,
  type Part,
} from "@/lib/members";
import { hasRole, type UserSummary } from "@/lib/session";

export default function MembersPage() {
  const { user } = useAuth();
  // The API refuses members anyway; this just shows a clear message.
  if (!hasRole(user.role, "MANAGER")) {
    return (
      <main className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
        <p>หน้านี้สำหรับทีมบริหารชมรมเท่านั้น</p>
        <Button variant="outline" asChild>
          <Link href="/">กลับหน้าแรก</Link>
        </Button>
      </main>
    );
  }
  return <MembersView me={user} />;
}

type Tab = MemberStatus | "ALL";
const tabs: Tab[] = ["ACTIVE", "INACTIVE", "ALUMNI", "ALL"];

type Loaded = { members: Member[]; parts: Part[] };

// What the add/edit form shows. Kept after closing so the dialog does not
// change its title while it fades out.
type FormState = { open: boolean; member: Member | null };

function MembersView({ me }: { me: UserSummary }) {
  const [data, setData] = useState<Loaded | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [tab, setTab] = useState<Tab>("ACTIVE");
  const [query, setQuery] = useState("");
  const [form, setForm] = useState<FormState>({ open: false, member: null });

  // Load every member once (a few hundred) and filter in the browser, so
  // switching tabs or searching needs no request.
  useEffect(() => {
    let cancelled = false;
    Promise.all([listMembers(), listParts()])
      .then(([members, parts]) => {
        if (!cancelled) setData({ members, parts });
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setLoadError(
            err instanceof ApiError ? memberErrorMessage(err.code, err.message) : "โหลดรายชื่อไม่สำเร็จ",
          );
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  /** Put the member returned by the API into the list (added or changed). */
  function upsert(member: Member) {
    setData((prev) => {
      if (!prev) return prev;
      const exists = prev.members.some((m) => m.id === member.id);
      const members = exists
        ? prev.members.map((m) => (m.id === member.id ? member : m))
        : [...prev.members, member];
      return { ...prev, members };
    });
  }

  const counts = useMemo(() => {
    const c: Record<Tab, number> = { ACTIVE: 0, INACTIVE: 0, ALUMNI: 0, ALL: 0 };
    for (const m of data?.members ?? []) {
      c[m.status]++;
      c.ALL++;
    }
    return c;
  }, [data]);

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    return (data?.members ?? [])
      .filter((m) => tab === "ALL" || m.status === tab)
      .filter(
        (m) =>
          q === "" ||
          m.nickname.toLowerCase().includes(q) ||
          m.name.toLowerCase().includes(q) ||
          m.student_id.includes(q) ||
          m.parts.some((p) => p.name.toLowerCase().includes(q)),
      )
      .sort((a, b) => a.nickname.localeCompare(b.nickname, "th"));
  }, [data, tab, query]);

  return (
    <main className="mx-auto flex w-full max-w-2xl flex-1 flex-col gap-4 p-4 sm:p-6">
      <header className="flex items-center justify-between gap-2">
        <div>
          <Link href="/" className="text-sm text-muted-foreground hover:underline">
            ← หน้าแรก
          </Link>
          <h1 className="text-2xl font-semibold">สมาชิก</h1>
        </div>
        <Button onClick={() => setForm({ open: true, member: null })} disabled={!data}>
          <PlusIcon data-icon="inline-start" />
          เพิ่มสมาชิก
        </Button>
      </header>

      <Tabs value={tab} onValueChange={(v) => setTab(v as Tab)}>
        <TabsList className="w-full">
          {tabs.map((t) => (
            <TabsTrigger key={t} value={t}>
              {t === "ALL" ? "ทั้งหมด" : statusLabels[t]}
              {data && <span className="text-xs text-muted-foreground">{counts[t]}</span>}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      <div className="relative">
        <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="ค้นหาชื่อเล่น ชื่อ รหัสนิสิต หรือพาร์ท"
          className="pl-8"
          aria-label="ค้นหาสมาชิก"
        />
      </div>

      {loadError ? (
        <div className="flex flex-col items-center gap-2 py-10 text-center">
          <p>{loadError}</p>
          <Button variant="outline" onClick={() => window.location.reload()}>
            ลองอีกครั้ง
          </Button>
        </div>
      ) : !data ? (
        <p className="py-10 text-center text-muted-foreground">กำลังโหลดรายชื่อ...</p>
      ) : visible.length === 0 ? (
        <p className="py-10 text-center text-muted-foreground">ไม่พบสมาชิก</p>
      ) : (
        <ul className="flex flex-col divide-y rounded-xl border">
          {visible.map((m) => (
            <li key={m.id} className="flex items-start gap-3 p-3">
              <div className="flex min-w-0 flex-1 flex-col gap-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="font-medium">{m.nickname}</span>
                  {m.id === me.id && <span className="text-xs text-muted-foreground">(คุณ)</span>}
                  {m.role !== "MEMBER" && <Badge>{roleLabels[m.role]}</Badge>}
                  {m.status !== "ACTIVE" && <Badge variant="secondary">{statusLabels[m.status]}</Badge>}
                  {!m.linked && m.status === "ACTIVE" && <Badge variant="outline">ยังไม่เข้าระบบ</Badge>}
                </div>
                <p className="truncate text-sm text-muted-foreground">
                  {m.name} · {m.student_id}
                </p>
                {m.parts.length > 0 && (
                  <div className="flex flex-wrap gap-1">
                    {m.parts.map((p) => (
                      <Badge key={p.id} variant="outline" className="font-normal">
                        {p.name}
                      </Badge>
                    ))}
                  </div>
                )}
              </div>
              <MemberActions member={m} me={me} onEdit={() => setForm({ open: true, member: m })} onChanged={upsert} />
            </li>
          ))}
        </ul>
      )}

      {data && (
        <MemberFormDialog
          open={form.open}
          onOpenChange={(open) => setForm((f) => ({ ...f, open }))}
          parts={data.parts}
          member={form.member}
          onSaved={(m) => {
            upsert(m);
            setForm((f) => ({ ...f, open: false }));
          }}
        />
      )}
    </main>
  );
}
