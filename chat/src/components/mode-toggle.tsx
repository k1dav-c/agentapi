"use client";

import { Moon, Sun } from "lucide-react";
import { useTheme } from "next-themes";

import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { BACKGROUNDS, parseBackground, setBackground, useBackground } from "@/lib/background";

const THEMES = [
  { id: "light", label: "Light" },
  { id: "dark", label: "Dark" },
  { id: "system", label: "Same as the device" },
];

// ModeToggle picks how the page looks in this browser.
export function ModeToggle() {
  const { resolvedTheme } = useTheme();

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" className="size-8 rounded-full text-muted-foreground" title="Appearance" aria-label="Appearance">
          {resolvedTheme === "dark" ? <Moon className="size-4" /> : <Sun className="size-4" />}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-48">
        <AppearanceItems />
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

// AppearanceItems are the menu's choices: light or dark, and the background.
// Picking leaves the menu open, so looks can be compared.
export function AppearanceItems() {
  const { theme, setTheme } = useTheme();
  const background = useBackground();
  const stay = (event: Event) => event.preventDefault();

  return (
    <>
      <DropdownMenuLabel id="appearance-theme">Theme</DropdownMenuLabel>
      <DropdownMenuRadioGroup aria-labelledby="appearance-theme" value={theme} onValueChange={setTheme}>
        {THEMES.map(({ id, label }) => (
          <DropdownMenuRadioItem key={id} value={id} onSelect={stay}>
            {label}
          </DropdownMenuRadioItem>
        ))}
      </DropdownMenuRadioGroup>
      <DropdownMenuSeparator />
      <DropdownMenuLabel id="appearance-background">Background</DropdownMenuLabel>
      <DropdownMenuRadioGroup aria-labelledby="appearance-background" value={background} onValueChange={(next) => setBackground(parseBackground(next))}>
        {BACKGROUNDS.map(({ id, label }) => (
          <DropdownMenuRadioItem key={id} value={id} onSelect={stay}>
            {label}
          </DropdownMenuRadioItem>
        ))}
      </DropdownMenuRadioGroup>
    </>
  );
}
