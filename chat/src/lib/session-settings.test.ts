import { describe, expect, test } from "bun:test";
import { accountChoices, accountIdentity, accountNameError, accountNote, accountSameAs, effortsOf, hasAccounts, modeMeta, modelChange, modelGroups, modelLabel, modelValue, providerLabel } from "./session-settings";
import type { SettingOptions } from "./chat-api";

const options: SettingOptions = {
  permission_modes: ["bypass", "ask"],
  models: [
    { id: "default", name: "Default (recommended)", efforts: ["low", "high"] },
    { id: "haiku", name: "Haiku" },
  ],
  providers: [
    { id: "kimi", name: "Kimi", host: "gw.example.com", origin: "config", models: [{ id: "Kimi-K3", name: "Kimi K3" }] },
    { id: "empty", name: "Empty", host: "gw.example.com", origin: "hub", models: [] },
  ],
};

describe("session settings", () => {
  test("modes", () => {
    expect(modeMeta("bypass").label).toBe("Bypass");
    expect(modeMeta(undefined).label).toBe("Custom");
    // A mode a newer server added shows by its name.
    expect(modeMeta("dontAsk" as Parameters<typeof modeMeta>[0]).label).toBe("dontAsk");
  });

  test("model labels", () => {
    expect(modelLabel(options, "default")).toBe("Default (recommended)");
    expect(modelLabel(options, "claude-opus-4-1")).toBe("claude-opus-4-1");
    expect(modelLabel(null, "default")).toBe("default");
  });

  test("efforts", () => {
    expect(effortsOf(options, "default")).toEqual(["low", "high"]);
    expect(effortsOf(options, "haiku")).toEqual([]);
    expect(effortsOf(options, "custom")).toEqual([]);
    expect(effortsOf(null, "default")).toEqual([]);
    expect(effortsOf(options, undefined)).toEqual([]);
  });

  test("providers", () => {
    expect(modelLabel(options, "Kimi-K3", "kimi")).toBe("Kimi K3");
    expect(modelLabel(options, "Kimi-K3", "default")).toBe("Kimi-K3");
    expect(providerLabel(options, "kimi")).toBe("Kimi");
    expect(providerLabel(options, "default")).toBe("");
    expect(providerLabel(options, undefined)).toBe("");
    // A provider without models can't be picked from the menu.
    expect(modelGroups(options).map((g) => g.provider)).toEqual(["default", "kimi"]);
    expect(modelGroups(null)).toEqual([]);
  });

  test("a provider's group has its health", () => {
    const health = { requests: 4, failures: 4, client_errors: 0, first_byte_p50_ms: 0, first_byte_p95_ms: 0 };
    const providers = [{ ...options.providers![0]!, health }];
    expect(modelGroups({ ...options, providers })[1]!.health).toEqual(health);
    expect(modelGroups(options)[1]!.health).toBeUndefined();
  });

  test("model changes", () => {
    // Another model of the same provider changes only the model.
    expect(modelChange(modelValue("default", "haiku"), undefined)).toEqual({ model: "haiku" });
    expect(modelChange(modelValue("kimi", "Kimi-K3"), "kimi")).toEqual({ model: "Kimi-K3" });
    // Another provider's switches it too.
    expect(modelChange(modelValue("kimi", "Kimi-K3"), "default")).toEqual({ provider: "kimi", model: "Kimi-K3" });
    expect(modelChange(modelValue(undefined, "default"), "kimi")).toEqual({ provider: "default", model: "default" });
  });

  test("accounts", () => {
    expect(accountChoices(options)).toEqual([]);
    expect(accountChoices({ ...options, accounts: [{ name: "default", signed_in: true }] })).toEqual([]);
    const accounts = [
      { name: "default", signed_in: true },
      { name: "work", signed_in: false },
      { name: "spare", signed_in: true, limited_until: "2026-12-17T15:30:00Z" },
    ];
    expect(accountChoices({ ...options, accounts })).toEqual(accounts);
    const now = Date.parse("2026-12-17T12:00:00Z");
    expect(accountNote(accounts[0]!, now)).toBe("");
    expect(accountNote(accounts[1]!, now)).toContain("Not signed in");
    expect(accountNote(accounts[2]!, now)).toStartWith("Limited until ");
    expect(accountNote(accounts[2]!, Date.parse("2026-12-17T16:00:00Z"))).toBe("");
  });

  test("the Account section shows for an agent with accounts, default alone too", () => {
    expect(hasAccounts(null)).toBe(false);
    expect(hasAccounts(options)).toBe(false);
    expect(hasAccounts({ ...options, accounts: [] })).toBe(false);
    // Only default: Add account… and no choice of account.
    const one = { ...options, accounts: [{ name: "default", signed_in: true }] };
    expect(hasAccounts(one)).toBe(true);
    expect(accountChoices(one)).toEqual([]);
  });

  test("who an account is signed in as", () => {
    const identity = { id: "1", agent: "codex", label: "dev@example.com", email: "dev@example.com", organization: "Example", plan: "team" };
    expect(accountIdentity({ name: "work", signed_in: true, identity })).toBe("dev@example.com · Example · team");
    expect(accountIdentity({ name: "work", signed_in: true, identity: { id: "1", agent: "claude", label: "Example", organization: "Example" } })).toBe("Example");
    expect(accountIdentity({ name: "work", signed_in: true })).toBe("");
    expect(accountSameAs({ name: "work", signed_in: true, identity, same_as: "default" })).toBe("Same login as default: they share one usage limit.");
    expect(accountSameAs({ name: "work", signed_in: true, identity })).toBe("");
  });

  test("an account's name, as the server checks it", () => {
    const existing = ["default", "work"];
    for (const name of ["", "personal", "a", "Side.project_2", "x-1", "9lives", "a".repeat(64)]) {
      expect(accountNameError(name, existing)).toBe("");
    }
    expect(accountNameError("work", existing)).toBe("There is an account named work already.");
    expect(accountNameError("default", [])).toContain("already");
    expect(accountNameError("a".repeat(65), existing)).toBe("At most 64 characters.");
    for (const name of [".", "..", "../x", ".hidden", "-x", "_x", "/etc", "ä"]) {
      expect(accountNameError(name, existing)).toBe("Start with a letter or a digit.");
    }
    for (const name of ["a/../x", "a/b", "a b", "a\\b", "aä", "a\u0000"]) {
      expect(accountNameError(name, existing)).toBe("Use letters, digits, '.', '_' and '-' only.");
    }
  });
});
