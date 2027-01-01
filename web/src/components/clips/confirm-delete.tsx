"use client";

import { useState } from "react";
import { toast } from "sonner";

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
import { ApiError } from "@/lib/api";
import { clipErrorMessage } from "@/lib/clips";

type Props = {
  open: boolean;
  title: string;
  description: string;
  success: string;
  run: () => Promise<void>; // deletes and updates the list
  onClose: () => void;
};

/** Asks before deleting a clip or a comment, which cannot be undone. */
export function ConfirmDelete({ open, title, description, success, run, onClose }: Props) {
  const [deleting, setDeleting] = useState(false);

  async function confirm() {
    setDeleting(true);
    try {
      await run();
      toast.success(success);
    } catch (err) {
      toast.error(err instanceof ApiError ? clipErrorMessage(err.code, err.message) : "เกิดข้อผิดพลาด ลองอีกครั้ง");
    }
    setDeleting(false);
    onClose();
  }

  return (
    <AlertDialog open={open} onOpenChange={(o) => !o && !deleting && onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={deleting}>ไม่ใช่ตอนนี้</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={deleting}
            onClick={(e) => {
              e.preventDefault(); // keep the dialog open until the request finishes
              void confirm();
            }}
          >
            {deleting ? "กำลังลบ..." : "ลบ"}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
