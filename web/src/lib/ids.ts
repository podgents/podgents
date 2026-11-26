/**
 * Short identifiers for display.
 * The first 8 characters of a UUID are often identical across a batch, so keep head and tail:
 * enough to tell objects apart without putting a whole UUID in the UI.
 */
export function shortId(id: string | undefined | null): string {
  if (!id) return "";
  if (id.length <= 12) return id;
  return `${id.slice(0, 6)}…${id.slice(-4)}`;
}
