// The highlight.js languages the chat highlights, and the one lowlight
// instance that has them, shared by the file viewer (code-highlight.ts)
// and Markdown code blocks (markdown/code-block-highlight.ts). Neither is
// in the page's first load: both import this module only from code loaded
// on demand, so the grammars come in their own chunk.
import {common, createLowlight} from "lowlight";

// lowlight's `common` holds the ~35 most-used languages:
// bash, c, cpp, csharp, css, diff, go, graphql, ini, java, javascript,
// json, kotlin, less, lua, makefile, markdown, objectivec, perl, php,
// php-template, plaintext, python, python-repl, r, ruby, rust, scss,
// shell, sql, swift, typescript, vbnet, wasm, xml, yaml
//
// This covers the vast majority of what coding agents produce, at a
// fraction of the full highlight.js. To add a niche language, import it
// from highlight.js and add it to the record:
//   import haskell from "highlight.js/lib/languages/haskell";
//   export const lowlight = createLowlight({...common, haskell});
export const lowlight = createLowlight(common);
