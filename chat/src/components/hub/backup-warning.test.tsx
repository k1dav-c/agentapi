import {describe, expect, test} from "bun:test";
import {renderToStaticMarkup} from "react-dom/server";
import {BackupWarning} from "./backup-warning";

describe("BackupWarning", () => {
  test("says the hub's backups fail, and why", () => {
    const html = renderToStaticMarkup(<BackupWarning backup={{failing_since: "2026-12-18T03:00:00Z", error: "no space left on device"}} />);
    expect(html).toContain("data-backup-warning");
    expect(html).toContain("isn&#x27;t backed up");
    expect(html).toContain("no space left on device");
    expect(html).toContain("It has no snapshot yet.");
  });

  test("shows nothing while they succeed, or before the hub says", () => {
    expect(renderToStaticMarkup(<BackupWarning backup={{last: "2026-12-18T03:00:00Z"}} />)).toBe("");
    expect(renderToStaticMarkup(<BackupWarning backup={undefined} />)).toBe("");
  });
});
