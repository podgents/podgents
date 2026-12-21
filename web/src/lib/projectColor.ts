const ICON_COLORS = ["#173F35", "#C9603E", "#3A7FC2", "#2B6A57", "#8A6BB0"];

export function projectColor(id: string): string {
  let hash = 0;
  for (let i = 0; i < id.length; i++) hash = (hash * 31 + id.charCodeAt(i)) % 9973;
  return ICON_COLORS[hash % ICON_COLORS.length]!;
}
