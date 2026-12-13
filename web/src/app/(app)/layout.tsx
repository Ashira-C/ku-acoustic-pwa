import type { ReactNode } from "react";

import { RequireSession } from "@/components/auth-provider";

// Every page in the (app) group needs a signed-in member.
// (The group name is not part of the URL: (app)/page.tsx is "/".)
export default function AppLayout({ children }: { children: ReactNode }) {
  return <RequireSession>{children}</RequireSession>;
}
