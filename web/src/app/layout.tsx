import type { Metadata } from "next";
import { IBM_Plex_Sans_Thai, Geist } from "next/font/google";
import "./globals.css";
import { cn } from "@/lib/utils";

const geist = Geist({subsets:['latin'],variable:'--font-sans'});


// Covers Thai and Latin. The font files are downloaded at build time and
// served from this app, so visitors never request Google Fonts.
const plexThai = IBM_Plex_Sans_Thai({
  variable: "--font-plex-thai",
  subsets: ["thai", "latin"],
  weight: ["400", "500", "600"],
});

export const metadata: Metadata = {
  title: { default: "KU Acoustic", template: "%s · KU Acoustic" },
  description: "ระบบจัดการชมรม KU Acoustic",
};

export default function RootLayout({ children }: LayoutProps<"/">) {
  return (
    <html lang="th" className={cn("h-full", "antialiased", plexThai.variable, "font-sans", geist.variable)}>
      <body className="flex min-h-full flex-col">{children}</body>
    </html>
  );
}
