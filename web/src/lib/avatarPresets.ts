export interface AvatarPreset { name: string; label: string; labelEn: string }
const COLORS = { terra: ["陶土橙", "Terracotta"], sky: ["天青蓝", "Sky"], amber: ["琥珀黄", "Amber"], jade: ["翡翠绿", "Jade"], plum: ["藕荷紫", "Plum"], rose: ["海棠红", "Rose"], teal: ["青碧", "Teal"], pine: ["松石绿", "Pine"] } as const;
type ColorKey = keyof typeof COLORS;
const CYCLE: readonly ColorKey[] = ["terra", "sky", "amber", "jade", "plum", "rose", "teal", "pine"];
const pad = (n: number) => String(n).padStart(2, "0");
const join = (zh: string, en: string, c: ColorKey) => ({ label: zh ? `${zh} · ${COLORS[c][0]}` : COLORS[c][0], labelEn: en ? `${en} · ${COLORS[c][1]}` : COLORS[c][1] });

const AGENTS: readonly [string, string, string, ColorKey, ColorKey][] = [
  ["ball", "圆球天线", "Ball antenna", "terra", "jade"], ["glasses", "圆框眼镜", "Round glasses", "sky", "plum"], ["headset", "耳机", "Headset", "amber", "rose"], ["bolt", "闪电", "Bolt", "jade", "teal"],
  ["beacon", "信标", "Beacon", "plum", "terra"], ["sprout", "新芽", "Sprout", "rose", "terra"], ["star", "星星", "Star", "teal", "sky"], ["heart", "爱心", "Heart", "terra", "amber"],
  ["square-glasses", "方框眼镜", "Square glasses", "terra", "jade"], ["party", "派对帽", "Party hat", "sky", "plum"], ["bowtie", "领结", "Bowtie", "amber", "rose"], ["goggles", "护目镜", "Goggles", "jade", "teal"],
  ["bunny", "双天线", "Twin antenna", "plum", "terra"], ["bulb", "灯泡", "Bulb", "rose", "terra"], ["wifi", "信号", "Signal", "teal", "sky"], ["crown", "皇冠", "Crown", "terra", "amber"],
];
const GROUPS: readonly [string, string, string][] = [["duo", "双人", "Duo"], ["trio", "三人", "Trio"], ["quad", "四人", "Quad"], ["lead", "一主二辅", "Lead plus two"]];
const PROJECTS: readonly [string, string][] = [
  ["", ""], ["外展", "Outward"], ["风车", "Windmill"], ["回旋", "Swirl"], ["圆满", "Completion"], ["四角星", "Four-point star"], ["花瓣", "Petal"], ["交叠", "Overlap"],
  ["四点", "Four dots"], ["方格", "Grid"], ["石与点", "Stone and dot"], ["点与石", "Dot and stone"], ["缺一块", "Missing piece"], ["对角", "Diagonal"], ["对拱", "Twin arch"], ["门洞", "Archway"],
  ["月与星", "Moon and star"], ["方与石", "Square and stone"], ["叶与点", "Leaf and dot"], ["沙漏", "Hourglass"], ["波纹", "Ripple"], ["漩涡", "Vortex"], ["半圆", "Half circle"], ["三点", "Three dots"],
  ["棋盘", "Checkerboard"], ["同向", "Aligned"], ["鳞片", "Scales"], ["斜纹", "Diagonal stripes"], ["四拱", "Four arches"], ["石与弧", "Stone and arc"], ["点与方", "Dot and square"], ["弧与石", "Arc and stone"],
];

export const AVATAR_PRESETS_POOL: readonly AvatarPreset[] = [
  ...AGENTS.flatMap(([s, zh, en, c1, c2], i) => [{ name: `agent-${pad(i * 2 + 1)}-${s}-${c1}`, ...join(zh, en, c1) }, { name: `agent-${pad(i * 2 + 2)}-${s}-${c2}`, ...join(zh, en, c2) }]),
  ...CYCLE.flatMap((c, ci) => GROUPS.map(([s, zh, en], si) => ({ name: `group-${pad(ci * 4 + si + 1)}-${s}-${c}`, ...join(zh, en, c) }))),
  ...PROJECTS.map(([zh, en], i) => ({ name: `project-${pad(i + 1)}-${CYCLE[i % 8]!}`, ...join(zh, en, CYCLE[i % 8]!) })),
];
