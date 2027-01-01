"use client";

import {MarkdownDocument} from "@/components/processed-message";
import {issueText} from "@/lib/hub-issues";

const noImage = () => undefined;
// A relative link points into the repository, which the hub doesn't read.
const relative = (ref: string) => !/^[a-z][a-z0-9+.-]*:/i.test(ref);

// IssueText is what an issue or a comment says. Anyone can write one on a
// public repository, so its images are links: opening it loads nothing of
// theirs.
export function IssueText({body}: {body: string}) {
  return <MarkdownDocument content={issueText(body)} imageURL={noImage} openLink={relative} imageLinks />;
}
