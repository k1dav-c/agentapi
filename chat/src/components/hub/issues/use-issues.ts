"use client";

import {useCallback, useEffect, useMemo, useRef, useState} from "react";
import {toast} from "sonner";
import {getErrorMessage} from "@/lib/error-utils";
import {createGitHubAPI, listIssues, type CreateIssueRequest, type GitHubIssue} from "@/lib/hub-issues";
import {useHubSetting} from "@/lib/hub-settings";
import {useHubGitHub} from "../use-hub-github";

// The most repositories whose issues All reads: the latest pushed or
// changed, as the hub lists them.
export const recentRepos = 20;

// A repository whose issues the hub couldn't read, and why.
export interface IssuesFailure {
  repo: string;
  error: string;
}

// useIssues reads the open issues while the Issues page is open: the hub's
// GitHub App, its repositories, and the issues of the one picked or of the
// recent ones; those query finds. The app is the hub settings' too
// (useHubGitHub): a change to it there shows here.
export function useIssues(root: string, query: string) {
  const api = useMemo(() => createGitHubAPI(root), [root]);
  const [scope, setScope] = useHubSetting("issuesRepo");
  const app = useHubGitHub(root);
  const repos = useMemo(() => (app.repos.state === "ready" ? app.repos.data.map((repo) => repo.full_name) : []), [app.repos]);
  const [read, setRead] = useState<ReadonlyMap<string, GitHubIssue[]>>(new Map());
  // The repositories are being read, and those that failed.
  const [reading, setReading] = useState(false);
  const [failed, setFailed] = useState<readonly IssuesFailure[]>([]);
  const [creating, setCreating] = useState(false);

  // The repositories whose issues the scope shows: the same list while the
  // names are, so the app read again (as the page shows again) doesn't read
  // their issues again.
  const scopedNames = (scope && repos.includes(scope) ? [scope] : repos.slice(0, recentRepos)).join("\n");
  const scoped = useMemo(() => (scopedNames ? scopedNames.split("\n") : []), [scopedNames]);
  // The latest read of the issues: an earlier one that answers late is
  // dropped.
  const latest = useRef(0);
  const refresh = useCallback(async () => {
    const seq = ++latest.current;
    setFailed([]);
    // No repositories (none yet, or the app disconnected): no read under
    // way counts any more.
    if (scoped.length === 0) {
      setReading(false);
      return;
    }
    setReading(true);
    const results = await Promise.allSettled(scoped.map((repo) => api.issues(repo)));
    if (seq !== latest.current) return;
    setRead((previous) => {
      const next = new Map(previous);
      results.forEach((result, i) => {
        if (result.status === "fulfilled") next.set(scoped[i], result.value);
      });
      return next;
    });
    setFailed(results.flatMap((result, i) => (result.status === "rejected" ? [{repo: scoped[i], error: getErrorMessage(result.reason)}] : [])));
    setReading(false);
  }, [api, scoped]);
  useEffect(() => void refresh(), [refresh]);

  const issues = useMemo(() => listIssues(read, scoped, query), [read, scoped, query]);
  const total = useMemo(() => scoped.reduce((sum, repo) => sum + (read.get(repo)?.length ?? 0), 0), [read, scoped]);

  // create opens an issue and lists it at once; it resolves to whether it
  // went through, and says so.
  const create = async (request: CreateIssueRequest): Promise<boolean> => {
    setCreating(true);
    try {
      const issue = await api.createIssue(request);
      setRead((all) => new Map(all).set(request.repo, [issue, ...(all.get(request.repo) ?? []).filter(({number}) => number !== issue.number)]));
      toast.success(`Opened ${request.repo}#${issue.number}`);
      return true;
    } catch (error) {
      toast.error(`Couldn't open the issue in ${request.repo}`, {description: getErrorMessage(error)});
      return false;
    } finally {
      setCreating(false);
    }
  };

  // commented counts a comment just written on the issue's card.
  const commented = useCallback((repo: string, number: number) => {
    setRead((all) => new Map(all).set(repo, (all.get(repo) ?? []).map((issue) => (issue.number === number ? {...issue, comments: issue.comments + 1} : issue))));
  }, []);

  return {
    github: app.status,
    retryGitHub: app.read,
    // The repositories are still being listed, or the hub couldn't.
    listing: app.repos.state === "loading",
    reposError: app.repos.state === "error" ? getErrorMessage(app.repos.error) : undefined,
    scope: scope && repos.includes(scope) ? scope : "",
    setScope,
    repos,
    issues,
    total,
    reading,
    failed,
    refresh,
    create,
    creating,
    commented,
  };
}
