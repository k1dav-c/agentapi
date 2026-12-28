"use client";

import {cn} from "@/lib/utils";

// Switch is an on/off setting of the hub's settings.
export function Switch({label, on, disabled, onChange}: {label: string; on: boolean; disabled?: boolean; onChange: (on: boolean) => void}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!on)}
      className={cn(
        "relative inline-flex h-6 w-10 shrink-0 items-center rounded-full border outline-none transition-colors focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-60 motion-reduce:transition-none",
        on ? "border-foreground bg-foreground" : "bg-muted",
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "inline-block size-4.5 rounded-full bg-background shadow-xs transition-transform motion-reduce:transition-none",
          on ? "translate-x-[18px]" : "translate-x-[3px]",
        )}
      />
    </button>
  );
}
