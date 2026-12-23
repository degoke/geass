/**
 * copyToClipboard copies text, and rejects when the browser lets nothing copy. A page over plain HTTP has no
 * navigator.clipboard, and an embedded browser can deny it, so the older copy command is tried next: it needs only the
 * click that asked for the copy.
 */
export async function copyToClipboard(text) {
  try {
    await navigator.clipboard.writeText(text);
    return;
  } catch {
    // Fall through to the copy command.
  }
  const focused = document.activeElement;
  const area = document.createElement("textarea");
  area.value = text;
  area.readOnly = true;
  area.style.cssText = "position:fixed;top:0;left:0;opacity:0";
  document.body.append(area);
  let copied = false;
  try {
    area.focus({ preventScroll: true });
    area.select();
    copied = document.execCommand("copy");
  } finally {
    area.remove();
    focused?.focus?.({ preventScroll: true });
  }
  if (!copied) throw new Error("Could not copy");
}
