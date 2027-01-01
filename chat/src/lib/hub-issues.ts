// The issues of the hub's GitHub App's repositories (lib/hub/issues): what
// it is on, the open issues and their comments, and writing to them as the
// app. The types are the hub's (hub-schema.ts); the calls throw ApiError
// as the rest of the hub's API does, and for an answer that isn't what its
// route sends (each is checked at the door, as the stream's events are).

import {objectsWith, type HubWire} from "./hub";
import {hubCall} from "./hub-api";
import {ApiError, jsonInit, type Fetcher} from "./http";

export type GitHubStatus = HubWire["GitHubStatus"];
export type GitHubRepo = HubWire["GitHubRepo"];
export type GitHubIssue = HubWire["GitHubIssue"];
export type GitHubComment = HubWire["GitHubComment"];
export type CreateIssueRequest = HubWire["GitHubCreateIssueRequest"];

// Issue is an open issue of a repository, as the page lists it.
export interface Issue extends Omit<GitHubIssue, "labels"> {
  key: string;
  repo: string;
  labels: string[];
}

export interface IssueRef {
  repo: string;
  number: number;
}

// The most a comment or an issue's text may be, as GitHub has it.
export const MAX_BODY = 65_536;

export const issueKey = ({repo, number}: IssueRef): string => `${repo}#${number}`;

// listIssues are the issues of scope's repository ("" for every one read),
// the newest first, whose title, number, repository, labels or author have
// each word of query.
export function listIssues(read: ReadonlyMap<string, GitHubIssue[]>, repos: readonly string[], query = ""): Issue[] {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const time = (issue: Issue) => Date.parse(issue.created_at ?? "") || 0;
  return repos
    .flatMap((repo) =>
      (read.get(repo) ?? []).map((issue): Issue => ({...issue, repo, key: issueKey({repo, number: issue.number}), labels: (issue.labels ?? []).map(({name}) => name)})),
    )
    .filter((issue) => {
      const text = [issue.title, issue.key, ...issue.labels, issue.user?.login ?? ""].join("\n").toLowerCase();
      return words.every((word) => text.includes(word));
    })
    .sort((a, b) => time(b) - time(a) || a.repo.localeCompare(b.repo) || b.number - a.number);
}

// issueText is what an issue or a comment says, as its reader sees it:
// without its HTML comments, which GitHub doesn't show, and with the images
// pasted as HTML in Markdown.
export function issueText(body: string): string {
  return body
    .replace(/\r\n?/g, "\n")
    .replace(/<!--[\s\S]*?(-->|$)/g, "")
    .replace(/<img\b[^>]*>/gi, (tag) => {
      const attribute = (name: string) => tag.match(new RegExp(`\\s${name}\\s*=\\s*["']([^"']*)["']`, "i"))?.[1] ?? "";
      const src = attribute("src");
      return src ? `![${attribute("alt").replace(/[[\]]/g, "")}](<${src.replace(/[<>\s]/g, encodeURIComponent)}>)` : "";
    })
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

// handText is the task an issue makes: what it is, its link (by which its
// card on Tasks finds it again, issueIn), and its text as the page showed
// it, so nothing goes along unseen.
export function handText(issue: Pick<Issue, "repo" | "number" | "title" | "html_url" | "body">): string {
  const body = issueText(issue.body ?? "");
  return `Work on the GitHub issue ${issueKey(issue)}: ${issue.title}\n${issue.html_url}\n${body && `\n${body}\n`}`;
}

// issueIn is the first GitHub issue a text links to.
export function issueIn(text: string): IssueRef | undefined {
  const link = text.match(/https:\/\/github\.com\/([\w.-]+\/[\w.-]+)\/issues\/([1-9]\d{0,14})(?![\w-])/);
  return link ? {repo: link[1], number: Number(link[2])} : undefined;
}

// Fields of an answer, unchecked until read.
type Fields<T> = Partial<Record<keyof T, unknown>>;

const isObject = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);
const isIssue = (value: unknown): value is GitHubIssue => isObject(value) && typeof value.number === "number" && typeof value.title === "string";
const isComment = (value: unknown): value is GitHubComment => isObject(value) && typeof value.id === "number" && typeof value.body === "string";

// The hub's answers, read: what each route sends, or undefined.
const read = {
  github: (body: unknown): GitHubStatus | undefined => {
    if (!isObject(body) || typeof body.connected !== "boolean") return undefined;
    return {...(body as GitHubStatus), installations: objectsWith((body as Fields<GitHubStatus>).installations, "account")};
  },
  repos: (body: unknown): GitHubRepo[] | undefined => (isObject(body) ? objectsWith((body as Fields<HubWire["GitHubReposBody"]>).repos, "full_name") : undefined),
  issues: (body: unknown): GitHubIssue[] | undefined => {
    if (!isObject(body)) return undefined;
    const {issues} = body as Fields<HubWire["GitHubIssuesBody"]>;
    return Array.isArray(issues) ? issues.filter(isIssue) : [];
  },
  issue: (body: unknown): GitHubIssue | undefined => (isIssue(body) ? body : undefined),
  comments: (body: unknown): GitHubComment[] | undefined => {
    if (!isObject(body)) return undefined;
    const {comments} = body as Fields<HubWire["GitHubCommentsBody"]>;
    return Array.isArray(comments) ? comments.filter(isComment) : [];
  },
  comment: (body: unknown): GitHubComment | undefined => (isComment(body) ? body : undefined),
};

export function createGitHubAPI(root: string, fetcher: Fetcher = (url, init) => fetch(url, init)) {
  const fetchHub = hubCall(root, fetcher);
  // call reads the answer to path with parse; one it can't read throws.
  const call = async <T>(path: string, parse: (body: unknown) => T | undefined, init: RequestInit = {}): Promise<T> => {
    const response = await fetchHub(path, init);
    const value = parse(await response.json().catch(() => undefined));
    if (value === undefined) throw new ApiError(`The hub's answer to ${path.split("?")[0]} isn't one the page can read.`, response.status);
    return value;
  };
  return {
    github: () => call("/api/github", read.github),
    repos: () => call("/api/github/repos", read.repos),
    issues: (repo: string) => call(`/api/github/issues?repo=${encodeURIComponent(repo)}`, read.issues),
    createIssue: (request: CreateIssueRequest) => call("/api/github/issues", read.issue, jsonInit("POST", request)),
    comments: ({repo, number}: IssueRef) => call(`/api/github/comments?repo=${encodeURIComponent(repo)}&issue=${number}`, read.comments),
    // comment writes on an issue, as the hub's app.
    comment: ({repo, number}: IssueRef, body: string) =>
      call("/api/github/comments", read.comment, jsonInit("POST", {repo, issue: number, body} satisfies HubWire["GitHubCommentRequest"])),
    // The hub forgets its GitHub App.
    disconnect: async () => void (await fetchHub("/api/github", {method: "DELETE"})),
  };
}
