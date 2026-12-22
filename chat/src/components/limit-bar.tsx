import {cn} from "@/lib/utils";
import {USAGE_TONE_FILL, type UsageTone, type WindowPace} from "@/lib/usage";

// UsageBar is a bar filled to percent. With the pace of a usage limit's
// window, a tick marks how much of the window passed: a fill short of it
// used less than an even pace would have.
export function UsageBar({percent, tone, pace}: {percent: number; tone: UsageTone; pace?: WindowPace}) {
  return (
    <div className="relative">
      <div className="h-1.5 overflow-hidden rounded-full bg-muted">
        <div
          className={cn("h-full rounded-full motion-safe:transition-[width]", USAGE_TONE_FILL[tone])}
          style={{width: `${percent > 0 ? Math.max(2, percent) : 0}%`}}
        />
      </div>
      {pace && (
        <span
          aria-hidden="true"
          data-usage-now
          className="absolute top-1/2 h-3 w-0.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-foreground ring-2 ring-card"
          style={{left: `${pace.percent}%`}}
        />
      )}
    </div>
  );
}

// LimitTimes is the line under a limit's bar: when it resets, and where in
// its window now is.
export function LimitTimes({resets, title, pace}: {resets: string; title?: string; pace?: WindowPace}) {
  if (!resets && !pace) return null;
  return (
    <div className="flex items-baseline justify-between gap-3 text-[11px] text-muted-foreground">
      <span title={title}>{resets}</span>
      {pace && <span className="shrink-0 tabular-nums">Now: {pace.label}</span>}
    </div>
  );
}
