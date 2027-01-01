import {unsupportedVersion, versionRelation, versionTitle} from "@/lib/hub-version";
import {cn} from "@/lib/utils";

// OlderMark marks a version older than the hub's, or, unsupported, older
// than the oldest the hub supports.
export function OlderMark({unsupported = false, className, ...props}: React.ComponentProps<"span"> & {unsupported?: boolean}) {
  return (
    <span
      className={cn(
        "shrink-0 rounded-full px-1.5 py-px font-medium",
        unsupported ? "bg-destructive/10 text-destructive" : "bg-muted text-foreground/80",
        className,
      )}
      {...props}
    >
      {unsupported ? "unsupported" : "older"}
    </span>
  );
}

// quietVersion hides a version that is nothing out of the ordinary in a list,
// until its row (group/row) is pointed at or focused; an agent opened shows it.
export const quietVersion = "hidden group-focus-within/row:inline-flex group-hover/row:inline-flex";

// VersionTag is the AgentAPI version an instance runs, marked when it is
// older than the hub's, or than the oldest the hub supports; dimmed when it
// is the one an instance the hub doesn't follow now ran last. quiet hides one without a mark (quietVersion).
// dot leads it with the dot of a line of details.
export function VersionTag({version, hubVersion, lastKnown = false, quiet = false, dot = false, className}: {version: string; hubVersion?: string; lastKnown?: boolean; quiet?: boolean; dot?: boolean; className?: string}) {
  const unsupported = !lastKnown && unsupportedVersion(version);
  const older = unsupported || (!lastKnown && versionRelation(version, hubVersion) === "older");
  const title = versionTitle(version, hubVersion, lastKnown);
  return (
    <span className={cn("flex min-w-0 shrink-0 items-center gap-1 tabular-nums", quiet && !older && quietVersion, lastKnown && "opacity-55", className)} title={title}>
      {dot && (
        <span aria-hidden="true" className="mr-1 text-muted-foreground/40">
          ·
        </span>
      )}
      <span className="sr-only">{title}</span>
      <span aria-hidden="true" className="max-w-[7rem] truncate">
        v{version}
      </span>
      {older && <OlderMark unsupported={unsupported} aria-hidden="true" />}
    </span>
  );
}
