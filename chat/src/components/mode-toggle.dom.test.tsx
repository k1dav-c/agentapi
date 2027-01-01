import {afterEach, describe, expect, test} from "bun:test";
import {act} from "react";
import * as DropdownMenuPrimitive from "@radix-ui/react-dropdown-menu";
import {ThemeProvider} from "./theme-provider";
import {AppearanceItems} from "./mode-toggle";
import {BACKGROUND_KEY, BACKGROUND_SCRIPT} from "@/lib/background-script";
import {withDOM} from "@/test/dom";
import {click, mount} from "@/test/render";

withDOM();

const html = () => document.documentElement;

afterEach(() => {
  delete html().dataset.background;
  html().className = "";
});

async function open() {
  await mount(
    <ThemeProvider attribute="class" defaultTheme="light" enableSystem>
      {/* In place: the menu opens in a portal, which the browser checks. */}
      <DropdownMenuPrimitive.Root open modal={false}>
        <DropdownMenuPrimitive.Trigger />
        <DropdownMenuPrimitive.Content forceMount>
          <AppearanceItems />
        </DropdownMenuPrimitive.Content>
      </DropdownMenuPrimitive.Root>
    </ThemeProvider>,
  );
}

const item = (name: string) => [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find((e) => e.textContent === name)!;

async function pick(name: string) {
  await click(item(name));
}

describe("AppearanceItems", () => {
  test("picks the theme and the background, and leaves the menu open", async () => {
    await open();
    expect(item("Gentle").getAttribute("aria-checked")).toBe("true");
    await pick("Paper");
    expect(html().dataset.background).toBe("paper");
    expect(localStorage.getItem(BACKGROUND_KEY)).toBe("paper");
    expect(item("Paper").getAttribute("aria-checked")).toBe("true");
    await pick("Dark");
    expect(html().classList.contains("dark")).toBe(true);
    await pick("Gentle");
    expect(html().dataset.background).toBe("gentle");
  });

  test("follows what another page picks", async () => {
    await open();
    await act(async () => void window.dispatchEvent(new StorageEvent("storage", {key: BACKGROUND_KEY, newValue: "crisp"})));
    expect(html().dataset.background).toBe("crisp");
    expect(item("Crisp").getAttribute("aria-checked")).toBe("true");
  });

  test("the page's script shows the picked one before the page paints, and nothing it doesn't know", () => {
    const run = new Function("localStorage", BACKGROUND_SCRIPT);
    run({getItem: () => "neon"});
    expect(html().dataset.background).toBeUndefined();
    run({getItem: () => "paper"});
    expect(html().dataset.background).toBe("paper");
    expect(() => run(undefined)).not.toThrow();
  });
});
