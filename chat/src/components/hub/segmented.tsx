"use client";

import {cn} from "@/lib/utils";

// Segmented is a row of choices, one picked.
export function Segmented<T extends string>({label, options, value, onChange, className}: {label: string; options: readonly {key: T; label: string; title?: string}[]; value: T; onChange: (value: T) => void; className?: string}) {
  return (
    <div role="radiogroup" aria-label={label} className={cn("flex max-w-full overflow-x-auto rounded-lg border bg-muted/40 p-0.5 text-xs [scrollbar-width:none]", className)}>
      {options.map((o) => (
        <button
          key={o.key}
          type="button"
          role="radio"
          aria-checked={value === o.key}
          title={o.title}
          onClick={() => onChange(o.key)}
          className={cn(
            "flex-1 rounded-md px-2 py-1 font-medium whitespace-nowrap text-muted-foreground outline-none sm:px-2.5 transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset",
            value === o.key && "bg-background text-foreground shadow-xs",
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}
