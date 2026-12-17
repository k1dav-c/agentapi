import {describe, expect, test} from "bun:test";
import {isRelativeRef, PREVIEW_CSP, previewFrameURL, previewKind, previewMessage, resolveRelativeRef, withPreviewCSP} from "./file-preview";

describe("previewKind", () => {
  test("by the file's extension", () => {
    expect(previewKind("site/index.html")).toBe("html");
    expect(previewKind("PAGE.HTM")).toBe("html");
    expect(previewKind("docs/README.md")).toBe("markdown");
    expect(previewKind("notes.markdown")).toBe("markdown");
    expect(previewKind("docs/flow.mmd")).toBe("mermaid");
    expect(previewKind("Flow.MERMAID")).toBe("mermaid");
    expect(previewKind("img/logo.PNG")).toBe("image");
    expect(previewKind("icon.svg")).toBe("image");
    expect(previewKind("docs/spec.pdf")).toBe("pdf");
    expect(previewKind("/tmp/Report.PDF")).toBe("pdf");
  });
  test("none for other files", () => {
    expect(previewKind("main.go")).toBeUndefined();
    expect(previewKind("Makefile")).toBeUndefined();
    expect(previewKind("archive.html.gz")).toBeUndefined();
    expect(previewKind("spec.pdf.txt")).toBeUndefined();
  });
});

describe("isRelativeRef", () => {
  test("paths are relative", () => {
    expect(isRelativeRef("img/a.png")).toBe(true);
    expect(isRelativeRef("../a.md")).toBe(true);
    expect(isRelativeRef("/docs/a.md")).toBe(true);
  });
  test("URLs and fragments aren't", () => {
    for (const ref of ["https://example.com/a.png", "mailto:a@b.c", "data:image/png;base64,AA", "//cdn.example.com/a.js", "#usage", ""]) {
      expect(isRelativeRef(ref)).toBe(false);
    }
  });
});

describe("resolveRelativeRef", () => {
  test("a file: URL names its file by absolute path", () => {
    expect(resolveRelativeRef("docs/README.md", "file:///home/me/shots/login.png")).toEqual({path: "/home/me/shots/login.png"});
    expect(resolveRelativeRef("docs/README.md", "file://other-host/a.png")).toBeUndefined();
  });

  test("from the document's directory", () => {
    expect(resolveRelativeRef("docs/guide/README.md", "img/shot.png")).toEqual({path: "docs/guide/img/shot.png"});
    expect(resolveRelativeRef("docs/guide/README.md", "./a.md")).toEqual({path: "docs/guide/a.md"});
    expect(resolveRelativeRef("docs/guide/README.md", "../../LICENSE")).toEqual({path: "LICENSE"});
    expect(resolveRelativeRef("README.md", "docs/a.md")).toEqual({path: "docs/a.md"});
  });
  test("a leading slash is the working directory", () => {
    expect(resolveRelativeRef("docs/README.md", "/img/a.png")).toEqual({path: "img/a.png"});
  });
  test("drops the query, decodes the path, and reads a line fragment", () => {
    expect(resolveRelativeRef("README.md", "my%20file.md?raw=1")).toEqual({path: "my file.md"});
    expect(resolveRelativeRef("README.md", "src/main.go#L42")).toEqual({path: "src/main.go", line: 42});
    expect(resolveRelativeRef("README.md", "docs/a.md#usage")).toEqual({path: "docs/a.md"});
  });
  test("nothing outside the working directory, and no URLs", () => {
    expect(resolveRelativeRef("README.md", "../secret.md")).toBeUndefined();
    expect(resolveRelativeRef("docs/a.md", "../../x.png")).toBeUndefined();
    expect(resolveRelativeRef("README.md", "https://example.com/a.png")).toBeUndefined();
    expect(resolveRelativeRef("README.md", "#usage")).toBeUndefined();
    expect(resolveRelativeRef("README.md", "?raw=1")).toBeUndefined();
  });
});

describe("withPreviewCSP", () => {
  const meta = `<meta http-equiv="Content-Security-Policy" content="${PREVIEW_CSP}">`;

  test("comes first, after the doctype", () => {
    expect(withPreviewCSP("<!DOCTYPE html>\n<html><head><script>1</script></head></html>")).toBe(`<!DOCTYPE html>${meta}\n<html><head><script>1</script></head></html>`);
    expect(withPreviewCSP("<p>hi</p>")).toBe(`${meta}<p>hi</p>`);
    expect(withPreviewCSP("  <!doctype html><p>")).toBe(`  <!doctype html>${meta}<p>`);
  });

  test("blocks sending, not running", () => {
    expect(PREVIEW_CSP).toContain("connect-src 'none'");
    expect(PREVIEW_CSP).toContain("form-action 'none'");
    expect(PREVIEW_CSP).toContain("'unsafe-inline'");
    expect(PREVIEW_CSP).not.toContain('"');
  });
});

describe("the preview frame", () => {
  test("is below the chat's base path, and takes the page with its policy", () => {
    expect(previewFrameURL("/chat")).toBe("/chat/preview-frame.html");
    expect(previewFrameURL("")).toBe("/preview-frame.html");
    expect(previewMessage("<p>hi</p>")).toEqual({source: "agentapi.preview", html: withPreviewCSP("<p>hi</p>")});
  });
});
