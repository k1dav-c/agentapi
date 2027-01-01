"use client";

import * as React from "react";
import { ThemeProvider as NextThemesProvider } from "next-themes";
import { followBackground } from "@/lib/background";

export function ThemeProvider({
  children,
  ...props
}: React.ComponentProps<typeof NextThemesProvider>) {
  // The theme follows the other pages by itself.
  React.useEffect(followBackground, []);
  return <NextThemesProvider {...props}>{children}</NextThemesProvider>;
}
