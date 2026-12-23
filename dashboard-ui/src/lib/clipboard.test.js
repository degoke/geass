import { afterEach, describe, expect, it, vi } from "vitest";
import { copyToClipboard } from "@/lib/clipboard";

const setClipboard = (value) => Object.defineProperty(navigator, "clipboard", { value, configurable: true });

afterEach(() => {
  delete navigator.clipboard;
  delete document.execCommand;
});

describe("copyToClipboard", () => {
  it("uses the browser's clipboard when it is allowed", async () => {
    const writeText = vi.fn(async () => {});
    setClipboard({ writeText });
    document.execCommand = vi.fn();
    await copyToClipboard("abc");
    expect(writeText).toHaveBeenCalledWith("abc");
    expect(document.execCommand).not.toHaveBeenCalled();
  });

  it.each([
    ["is denied", { writeText: async () => { throw new DOMException("denied", "NotAllowedError"); } }],
    ["is missing, as over plain HTTP", undefined],
  ])("copies a selection when the clipboard %s", async (_, clipboard) => {
    setClipboard(clipboard);
    let selected = "";
    document.execCommand = vi.fn(() => {
      const area = document.activeElement;
      selected = area.value.slice(area.selectionStart, area.selectionEnd);
      return true;
    });
    await copyToClipboard("curl https://example.com | sudo sh");
    expect(selected).toBe("curl https://example.com | sudo sh");
    expect(document.querySelector("textarea")).toBeNull();
  });

  it("rejects when nothing can copy", async () => {
    setClipboard(undefined);
    document.execCommand = () => false;
    await expect(copyToClipboard("abc")).rejects.toThrow("Could not copy");
    expect(document.querySelector("textarea")).toBeNull();
  });
});
