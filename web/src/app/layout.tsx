import type { Metadata } from "next";
import { IBM_Plex_Sans_Thai } from "next/font/google";
import "./globals.css";

import { Toaster } from "@/components/ui/sonner";

// Covers Thai and Latin. The font files are downloaded at build time and
// served from this app, so visitors never request Google Fonts.
// globals.css maps Tailwind's font-sans (used by shadcn/ui) to this font.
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
    <html lang="th" className={`${plexThai.variable} h-full font-sans antialiased`}>
      <body className="flex min-h-full flex-col">
        {children}
        <Toaster position="top-center" />
      </body>
    </html>
  );
}
