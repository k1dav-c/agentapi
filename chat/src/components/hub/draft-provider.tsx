import {useState, type ReactNode} from "react";
import {DraftContext, newDraft} from "./dispatch";

export function DraftProvider({children}: {children: ReactNode}) {
  const [draft] = useState(newDraft);
  return <DraftContext value={draft}>{children}</DraftContext>;
}
