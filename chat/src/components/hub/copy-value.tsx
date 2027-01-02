import {Copy} from "lucide-react";
import {toast} from "sonner";
import {copyText} from "@/lib/clipboard";

export function CopyValue({label, value}: {label: string; value: string}) {
  return (
    <button type="button" className="inline-flex max-w-full items-center gap-1 rounded px-1 align-middle font-mono text-xs hover:bg-muted"
      title={value} aria-label={`Copy ${label}: ${value}`}
      onClick={() => void copyText(value).then(() => toast.success(`Copied ${label}`), () => toast.error(`Couldn't copy ${label}`))}>
      <span className="truncate">{value}</span><Copy className="size-3 shrink-0" aria-hidden />
    </button>
  );
}
