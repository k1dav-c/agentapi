import type {Metadata} from "next";
import {StatsPage} from "@/components/stats/stats-page";

// The organization's statistics, served by agentapi stats serve.
export const metadata: Metadata = {title: "Tendyard statistics", robots: {index: false}, referrer: "no-referrer"};

export default function Page() {
  return <StatsPage />;
}
