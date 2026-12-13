"use client";

import {useEffect, useRef} from "react";
import {toast} from "sonner";
import {appVersion, buildChanged} from "@/lib/app-version";
import {parseVersion} from "@/lib/hub-version";

const TOAST_ID = "hub-updated";

// A release as v5.18.0, a development build as it is.
const label = (version: string) => (parseVersion(version) ? `v${version}` : version);

// useHubUpdated offers to reload the hub's page when the hub it talks to
// runs another build than the page came with: the hub restarted on another
// release while the page stayed open (hubVersion is what its stream says
// now). The page's build is the one it was served with (lib/app-version.ts),
// else the first the stream said. A toast that stays until dismissed or
// used, not a reload: someone may be typing in the chat beside it. The
// kept chats load again as they show (lib/hub-frames.ts reloadOnShow), so
// the page works on meanwhile.
export function useHubUpdated(hubVersion: string) {
  const loaded = useRef(appVersion());
  useEffect(() => {
    if (!hubVersion) return;
    if (!loaded.current) loaded.current = hubVersion;
    if (!buildChanged(loaded.current, hubVersion)) {
      toast.dismiss(TOAST_ID);
      return;
    }
    toast(`The hub was updated to ${label(hubVersion)}`, {
      id: TOAST_ID,
      description: `This page is still ${label(loaded.current)}. Reload it to use the new one; the chats load it as you open them.`,
      duration: Infinity,
      action: {label: "Reload", onClick: () => window.location.reload()},
    });
  }, [hubVersion]);
}
