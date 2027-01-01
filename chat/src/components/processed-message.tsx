import React from "react";
import {HighlightedText} from "./highlighted-text";
import {Check, Clipboard} from "lucide-react";
import ReactMarkdown, {defaultUrlTransform, type Components, type Options} from "react-markdown";
import remarkBreaks from "remark-breaks";
import remarkGfm from "remark-gfm";
import {linkify, remarkLinkify} from "@/lib/markdown/remark-linkify";
import {remarkOrderedLines} from "@/lib/markdown/remark-ordered-lines";
import {useCopy} from "@/lib/use-copy";
import {fileLinkRef, parseFilePathRef, type FilePathRef} from "@/lib/file-refs";
import {FilePathCode, inlineCodeClass} from "./file-path";
import {MarkdownTable} from "./markdown-table";
import {MermaidPreviewButton} from "./mermaid-preview";
import {isMermaidLanguage} from "@/lib/mermaid";
import {useFileViewer} from "./file-viewer-context";
import {copyMarkdown, rehypeSourceRanges, sourceProps} from "@/lib/markdown/source-copy";
import {track} from "@/lib/insights";
import {codeLanguage, useCodeHighlight} from "@/lib/markdown/lazy-highlight";

// Set inside a link, where code that names a file stays plain: a click
// would open the file and follow the link, and a control can't sit in a
// link.
const InsideLink = React.createContext(false);

// The Markdown pipelines, made once rather than on every render. A
// message keeps its line breaks (remark-breaks), as the agent wrote them,
// and its numbered lines after text start a list (remarkOrderedLines); a
// Markdown file (MarkdownDocument) renders as Markdown does.
const MESSAGE_REMARK_PLUGINS: Options["remarkPlugins"] = [remarkLinkify, remarkGfm, remarkOrderedLines, remarkBreaks];
const DOCUMENT_REMARK_PLUGINS: Options["remarkPlugins"] = [remarkLinkify, remarkGfm];
// rehypeSourceRanges marks each element with where it came from, so a copy
// takes the Markdown (copyMarkdown). Code blocks are highlighted by
// CodeBlockCopy, with a highlighter loaded on demand (lazy-highlight.ts).
const REHYPE_PLUGINS: Options["rehypePlugins"] = [rehypeSourceRanges];
// Links keep their file: URLs, which the file viewer opens (fileURLRef;
// agy writes its links so); react-markdown's default drops them as unsafe.
const urlTransform: Options["urlTransform"] = (url) => (/^file:\/\//i.test(url) ? url : defaultUrlTransform(url));

interface ProcessedMessageProps {
  messageContent: string;
  isUser: boolean;
  renderMode?: "raw" | "markdown";
  searchQuery?: string;
  // Inline code that names a file opens it in the file viewer (Markdown
  // mode; for the agent's own messages).
  linkFilePaths?: boolean;
}

function linkifyTerminalText(content: string) {
  const matches = linkify.match(content);
  if (!matches) return content;

  const parts: React.ReactNode[] = [];
  let cursor = 0;

  for (const match of matches) {
    if (match.index > cursor) {
      parts.push(content.slice(cursor, match.index));
    }
    parts.push(
      <a
        key={`${match.index}-${match.lastIndex}`}
        href={match.url}
        target="_blank"
        rel="noopener noreferrer"
        className="underline decoration-current/30 underline-offset-4 transition hover:decoration-current"
      >
        {match.text}
      </a>,
    );
    cursor = match.lastIndex;
  }

  if (cursor < content.length) {
    parts.push(content.slice(cursor));
  }
  return parts;
}

function getCodeString(node: React.ReactNode): string {
  if (typeof node === "string") return node;
  if (Array.isArray(node)) return node.map(getCodeString).join("");
  if (React.isValidElement(node) && node.props) {
    return getCodeString((node.props as { children?: React.ReactNode }).children ?? "");
  }
  return "";
}

type CodeElement = React.ReactElement<{className?: string; children?: React.ReactNode}>;

// codeElement is a fenced block's code element, whose class names its
// language.
function codeElement(node: React.ReactNode): CodeElement | undefined {
  const elements = React.Children.toArray(node).filter(React.isValidElement);
  return elements.length === 1 ? (elements[0] as CodeElement) : undefined;
}

const codeButtonClass =
  "grid size-8 place-items-center rounded-md border border-code-block-border bg-code-block-bg text-code-block-text opacity-0 transition hover:bg-code-block-border focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring group-hover/code:opacity-100";

// A fenced code block with a copy button; a mermaid block also gets a
// button that opens the diagram. A block that names its language is
// highlighted once the highlighter has loaded, plain until then.
function CodeBlockCopy({children, ...props}: {children: React.ReactNode; "data-md"?: string}) {
  const {copied, copy} = useCopy();
  const preRef = React.useRef<HTMLPreElement>(null);
  const code = codeElement(children);
  const className = code?.props.className;
  const mermaid = isMermaidLanguage(className);
  const language = codeLanguage(className);
  const text = getCodeString(children);
  const highlighted = useCodeHighlight(preRef, language, text);
  // The code element as rehype-highlight made it: "hljs" before its
  // language's class from the start, so only the colors change when the
  // spans come; its other props (the source mark) stay.
  const content =
    code && typeof language === "string"
      ? React.cloneElement(code, {className: `hljs ${className}`, ...(highlighted ? {children: highlighted} : {})})
      : children;

  // Clipboard access may be blocked: the button stays as it is.
  const handleCopy = () => copy(text);

  return (
    // flow-root: beside the message's floated actions the block narrows as
    // a whole (the pre scrolls, so it would narrow alone), and its buttons
    // stay on it.
    <div className="group/code relative my-3 flow-root">
      <pre {...props} ref={preRef} className="max-w-full overflow-x-auto rounded-lg border border-code-block-border bg-code-block-bg p-4 text-code-block-text shadow-inner whitespace-pre [&>code]:border-0 [&>code]:bg-transparent [&>code]:p-0 [&>code]:font-normal [&>code]:text-inherit">
        {content}
      </pre>
      <div className="absolute right-2 top-2 flex gap-1">
        {/* Always shown, also on touch screens, which don't hover. */}
        {mermaid && <MermaidPreviewButton source={text} className={`${codeButtonClass} opacity-100`} />}
        <button
          type="button"
          onClick={() => void handleCopy()}
          className={codeButtonClass}
          aria-label={copied ? "Copied" : "Copy code"}
        >
          {copied ? <Check className="size-3.5" /> : <Clipboard className="size-3.5" />}
        </button>
      </div>
    </div>
  );
}


// copiedMarkdown copies a selection of rendered Markdown as its source
// (copyMarkdown), and counts it for the insights when it did.
function copiedMarkdown(event: Parameters<typeof copyMarkdown>[0], source: string) {
  if (copyMarkdown(event, source)) track("copy.markdown");
}
export const ProcessedMessage = React.memo(function ProcessedMessage({
  messageContent,
  isUser,
  renderMode = isUser ? "markdown" : "raw",
  searchQuery = "",
  linkFilePaths = false,
}: ProcessedMessageProps) {
  if (renderMode === "markdown" && searchQuery.trim()) {
    return (
      <div className="min-w-0 whitespace-pre-wrap text-left text-sm leading-6">
        {highlightTerminalText(messageContent, searchQuery)}
      </div>
    );
  }

  if (renderMode === "raw") {
    return (
      <div className="min-w-0 whitespace-pre-wrap break-words text-left font-mono text-[13px] leading-5 [overflow-wrap:anywhere] [tab-size:4]">
        {searchQuery
          ? highlightTerminalText(messageContent, searchQuery)
          : linkifyTerminalText(messageContent)}
      </div>
    );
  }

  return (
    <div className="prose-transcript min-w-0 text-left text-[15px] leading-[1.7]" onCopy={(event) => copiedMarkdown(event, messageContent)}>
      <ReactMarkdown
        remarkPlugins={MESSAGE_REMARK_PLUGINS}
        rehypePlugins={REHYPE_PLUGINS}
        urlTransform={urlTransform}
        components={linkFilePaths ? linkingComponents : plainComponents}
      >
        {messageContent}
      </ReactMarkdown>
    </div>
  );
});

// How Markdown elements render in the chat. With linkFilePaths, inline code
// that names a file opens it in the file viewer.
function markdownComponents(linkFilePaths: boolean): Components {
  return {
    a: (properties) => {
      const {children, ...anchorProps} = properties;
      delete anchorProps.node;
      const fileRef = linkFilePaths && typeof anchorProps.href === "string" ? fileLinkRef(anchorProps.href) : null;
      if (fileRef) return <FileLink {...sourceProps(anchorProps)} fileRef={fileRef}>{children}</FileLink>;
      return (
        <a
          {...anchorProps}
          target="_blank"
          rel="noopener noreferrer"
          className="break-words underline decoration-current/30 underline-offset-4 transition [overflow-wrap:anywhere] hover:decoration-current focus-visible:rounded-sm focus-visible:outline-2 focus-visible:outline-offset-2"
        >
          <InsideLink.Provider value={true}>{children}</InsideLink.Provider>
        </a>
      );
    },
    p: ({children, ...props}) => <p {...sourceProps(props)} className="my-2.5 first:mt-0 last:mb-0">{children}</p>,
    blockquote: ({children, ...props}) => (
      <blockquote {...sourceProps(props)} className="my-3 border-l-2 border-border pl-4 text-muted-foreground [&>p]:my-1">
        {children}
      </blockquote>
    ),
    ul: ({children, ...props}) => (
      <ul {...sourceProps(props)} className="my-3 list-outside list-disc space-y-1 pl-6 marker:text-muted-foreground">
        {children}
      </ul>
    ),
    // start: a list that doesn't begin at 1 (5. after other text) keeps
    // its numbers.
    ol: ({children, start, ...props}) => (
      <ol {...sourceProps(props)} start={start} className="my-3 list-outside list-decimal space-y-1 pl-6 marker:font-mono marker:text-[0.8em] marker:text-muted-foreground">
        {children}
      </ol>
    ),
    li: ({children, ...props}) => (
      <li {...sourceProps(props)} className="pl-1 [&>p]:my-0">{children}</li>
    ),
    code: ({children, className, ...props}) => (
      <InlineCode {...sourceProps(props)} className={className} linkFilePaths={linkFilePaths}>
        {children}
      </InlineCode>
    ),
    table: ({children, ...props}) => <MarkdownTable {...sourceProps(props)}>{children}</MarkdownTable>,
    thead: ({children, ...props}) => (
      <thead {...sourceProps(props)} className="bg-muted/70">{children}</thead>
    ),
    // style: a column's alignment (| :-: |) comes as text-align.
    th: ({children, style, ...props}) => (
      <th {...sourceProps(props)} style={style} className="border-b border-r px-3 py-2 font-semibold last:border-r-0">
        {children}
      </th>
    ),
    td: ({children, style, ...props}) => (
      <td {...sourceProps(props)} style={style} className="border-b border-r px-3 py-2 align-top last:border-r-0">
        {children}
      </td>
    ),
    tr: ({children, ...props}) => (
      <tr {...sourceProps(props)} className="last:[&>td]:border-b-0">{children}</tr>
    ),
    pre: ({children, ...props}) => <CodeBlockCopy {...sourceProps(props)}>{children}</CodeBlockCopy>,
  };
}

const plainComponents = markdownComponents(false);
const linkingComponents = markdownComponents(true);

const headingClass = "font-semibold leading-tight first:mt-0";

// A Markdown file, as a document: lines that wrap in the source aren't
// broken, headings stand out, and relative images and links are resolved
// from the file. imageURL returns where a relative image loads from;
// openLink opens a relative link (in the file viewer), or returns false to
// leave it to the browser. With imageLinks, an image is a link to it, which
// loads nothing until it is opened.
export const MarkdownDocument = React.memo(function MarkdownDocument({
  content,
  imageURL,
  openLink,
  imageLinks = false,
}: {
  content: string;
  imageURL: (ref: string) => string | undefined;
  openLink: (ref: string) => boolean;
  imageLinks?: boolean;
}) {
  const components = React.useMemo<Components>(
    () => ({
      ...linkingComponents,
      h1: ({children, ...props}) => <h1 {...sourceProps(props)} className={`mb-3 mt-7 border-b pb-2 text-2xl ${headingClass}`}>{children}</h1>,
      h2: ({children, ...props}) => <h2 {...sourceProps(props)} className={`mb-3 mt-7 border-b pb-1.5 text-xl ${headingClass}`}>{children}</h2>,
      h3: ({children, ...props}) => <h3 {...sourceProps(props)} className={`mb-2 mt-6 text-lg ${headingClass}`}>{children}</h3>,
      h4: ({children, ...props}) => <h4 {...sourceProps(props)} className={`mb-2 mt-5 text-base ${headingClass}`}>{children}</h4>,
      h5: ({children, ...props}) => <h5 {...sourceProps(props)} className={`mb-2 mt-5 text-sm ${headingClass}`}>{children}</h5>,
      h6: ({children, ...props}) => <h6 {...sourceProps(props)} className={`mb-2 mt-5 text-sm text-muted-foreground ${headingClass}`}>{children}</h6>,
      hr: (props) => <hr {...sourceProps(props)} className="my-6 border-border" />,
      img: ({src, alt, title, ...props}) => {
        const url = typeof src === "string" ? (imageURL(src) ?? src) : undefined;
        if (imageLinks) return <ImageLink href={url} alt={alt} />;
        // eslint-disable-next-line @next/next/no-img-element -- served by AgentAPI, not optimizable
        return <img {...sourceProps(props)} src={url} alt={alt ?? ""} title={title} loading="lazy" className="inline-block max-w-full rounded-sm align-middle" />;
      },
      a: ({children, href, title, ...props}) => (
        <a
          {...sourceProps(props)}
          href={href}
          title={title}
          target="_blank"
          rel="noopener noreferrer"
          onClick={(event) => {
            if (href && openLink(href)) event.preventDefault();
          }}
          className="break-words text-primary underline decoration-current/30 underline-offset-4 transition [overflow-wrap:anywhere] hover:decoration-current focus-visible:rounded-sm focus-visible:outline-2 focus-visible:outline-offset-2"
        >
          <InsideLink.Provider value={true}>{children}</InsideLink.Provider>
        </a>
      ),
    }),
    [imageURL, openLink, imageLinks],
  );
  return (
    <div className="prose-transcript min-w-0 text-left text-[15px] leading-[1.7]" onCopy={(event) => copiedMarkdown(event, content)}>
      <ReactMarkdown
        remarkPlugins={DOCUMENT_REMARK_PLUGINS}
        rehypePlugins={REHYPE_PLUGINS}
        urlTransform={urlTransform}
        components={components}
      >
        {content}
      </ReactMarkdown>
    </div>
  );
});

// ImageLink is an image as a link to it; in a link already, its text.
function ImageLink({href, alt}: {href?: string; alt?: string}) {
  const text = alt ? `Image: ${alt}` : "Image";
  if (React.useContext(InsideLink) || !href) return <span>{text}</span>;
  return (
    <a href={href} target="_blank" rel="noopener noreferrer" className="text-primary underline decoration-current/30 underline-offset-4 hover:decoration-current">
      {text}
    </a>
  );
}

function highlightTerminalText(content: string, query: string) {
  return <HighlightedText content={content} query={query} renderText={linkifyTerminalText} />;
}

// Inline or fenced code. Inline code that names a file opens it, unless it
// sits in a link.
// FileLink is a Markdown link to a file (fileLinkRef), which opens it in
// the file viewer; without one it stays plain text, the target being no
// page to go to.
function FileLink({fileRef, children, ...props}: {fileRef: FilePathRef; children: React.ReactNode; "data-md"?: string}) {
  const viewer = useFileViewer();
  if (!viewer) return <span {...props}>{children}</span>;
  const open = () => viewer.open(fileRef.line ? {path: fileRef.path, line: fileRef.line, tab: "file"} : {path: fileRef.path});
  // A button, not a link: opened in a tab of its own, its target would be
  // the page's address again.
  return (
    <button
      {...props}
      type="button"
      onClick={open}
      aria-haspopup="dialog"
      title={fileRef.line ? `Open ${fileRef.path} at line ${fileRef.line}` : `Open ${fileRef.path}`}
      className="inline cursor-pointer break-words border-0 bg-transparent p-0 text-left font-[inherit] text-[length:inherit] underline decoration-current/30 decoration-dotted underline-offset-4 transition [overflow-wrap:anywhere] hover:decoration-current hover:decoration-solid focus-visible:rounded-sm focus-visible:outline-2 focus-visible:outline-offset-2"
    >
      <InsideLink.Provider value={true}>{children}</InsideLink.Provider>
    </button>
  );
}

function InlineCode({children, className, linkFilePaths, ...props}: {children?: React.ReactNode; className?: string; linkFilePaths?: boolean; "data-md"?: string}) {
  const insideLink = React.useContext(InsideLink);
  // Only inline code: a fenced block has a language class or ends in a
  // newline, which no path has.
  const fileRef = linkFilePaths && !insideLink && !className && typeof children === "string" ? parseFilePathRef(children) : null;
  if (fileRef) return <FilePathCode {...props} text={children as string} fileRef={fileRef} />;
  return <code {...props} className={`${className ?? ""} ${inlineCodeClass}`}>{children}</code>;
}
