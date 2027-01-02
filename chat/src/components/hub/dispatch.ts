import {createContext, useContext, useState} from "react";
import {suggested, type Project, type SimilarTask} from "@/lib/hub-assign";
import type {namedRepo} from "@/lib/hub-assign";

export type Picked = {project?: string; agent?: string};

// A draft belongs to one signed-in hub. Keep explicit choices across page changes.
export function newDraft() {
  return {
    text: "", handed: "", arrived: false, picked: {} as Picked,
    handOver(text: string) {
      const typed = (this.handed && this.text.startsWith(this.handed) ? this.text.slice(this.handed.length) : this.text).trim();
      this.text = typed ? text + "\n" + typed : text;
      this.handed = text;
      this.arrived = true;
      this.picked = {};
    },
  };
}

export const DraftContext = createContext<ReturnType<typeof newDraft> | null>(null);

export function useDraft() {
  const shared = useContext(DraftContext);
  const [local] = useState(newDraft);
  return shared ?? local;
}

export function targetOf(picked: Picked, projects: Project[], text: string, named: ReturnType<typeof namedRepo>, similar: SimilarTask[], last: string) {
  const project = picked.project
    ? projects.find(({key}) => key === picked.project)
    : suggested(text, projects, named, similar) ?? projects.find(({key}) => key === last) ?? (projects.length === 1 ? projects[0] : undefined);
  const agent = picked.agent ? project?.agents.find(({id}) => id === picked.agent) : project?.agents[0];
  return {project, agent};
}
