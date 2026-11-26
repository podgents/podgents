const ICON_COLORS = ["#173F35", "#C9603E", "#3A7FC2", "#2B6A57", "#8A6BB0"];

/** Project icon background, assigned stably from the id so it survives a refresh. */
export function projectColor(id: string): string {
  let hash = 0;
  for (let index = 0; index < id.length; index += 1) hash = (hash * 31 + id.charCodeAt(index)) % 9973;
  return ICON_COLORS[hash % ICON_COLORS.length] ?? ICON_COLORS[0] ?? "#173F35";
}
