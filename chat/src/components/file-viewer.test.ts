import {expect, test} from "bun:test";
import {openedAs} from "./file-viewer";

test("a file opened counts by how it shows", () => {
  expect(openedAs("main.go", false)).toBe("text");
  expect(openedAs("README.md", false)).toBe("markdown");
  expect(openedAs("shot.png", false)).toBe("image");
  expect(openedAs("doc.pdf", false)).toBe("pdf");
  expect(openedAs("index.html", false)).toBe("html");
  expect(openedAs("flow.mmd", false)).toBe("other");
  expect(openedAs("README.md", true)).toBe("diff");
});
