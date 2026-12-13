// The Tendyard build this page is: the program that served it fills its
// version into the page's meta tag (lib/httpmw/fileserver.go, magicVersion),
// so a page knows which release its code came with. The hub's page tells
// its frames by it which build they loaded, and sees when the hub it talks
// to runs another (hub-frames.ts).

const META = 'meta[name="tendyard-version"]';

// appVersion is the version the page was served with: "" when no program
// filled it in (bun run dev, the GitHub Pages build) or outside a browser.
// A filled-in version starts with a digit; the placeholder doesn't, and
// isn't named here, or the program would fill in this module's copy too.
export function appVersion(doc: Pick<Document, "querySelector"> | undefined = typeof document === "undefined" ? undefined : document): string {
  const content = doc?.querySelector<HTMLMetaElement>(META)?.content.trim() ?? "";
  return /^v?\d/.test(content) ? content : "";
}

// buildChanged reports whether the program now serving runs another build
// than loaded, the one a page (or a frame's chat) came with; false when
// either is unknown, which tells nothing.
export function buildChanged(loaded: string, serving: string): boolean {
  return loaded !== "" && serving !== "" && loaded !== serving;
}
