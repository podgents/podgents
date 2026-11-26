/**
 * Built-in avatar assets (32 each for agent / group / project, 96 total).
 *
 * Generated from the podgents-avatar-sets.zip README and maps one-to-one to
 * web/public/avatars/<family>/<name>.svg; each asset is 512×512 with its
 * background baked in, so only names and display labels are stored here.
 * Assets are no longer scoped by object type: agents, groups, projects and
 * apps share a single pool (`AVATAR_PRESETS_POOL`).
 */
export interface AvatarPreset {
  /** Asset name (filename under web/public/avatars, without extension) */
  name: string;
  /** Chinese label */
  label: string;
  /** English label */
  labelEn: string;
}

const AVATAR_PRESETS = {
  agent: [
    { name: "agent-01-ball-terra", label: "圆球天线 · 陶土橙", labelEn: "Ball antenna · Terracotta" },
    { name: "agent-02-ball-jade", label: "圆球天线 · 翡翠绿", labelEn: "Ball antenna · Jade" },
    { name: "agent-03-glasses-sky", label: "圆框眼镜 · 天青蓝", labelEn: "Round glasses · Sky" },
    { name: "agent-04-glasses-plum", label: "圆框眼镜 · 藕荷紫", labelEn: "Round glasses · Plum" },
    { name: "agent-05-headset-amber", label: "耳机 · 琥珀黄", labelEn: "Headset · Amber" },
    { name: "agent-06-headset-rose", label: "耳机 · 海棠红", labelEn: "Headset · Rose" },
    { name: "agent-07-bolt-jade", label: "闪电 · 翡翠绿", labelEn: "Bolt · Jade" },
    { name: "agent-08-bolt-teal", label: "闪电 · 青碧", labelEn: "Bolt · Teal" },
    { name: "agent-09-beacon-plum", label: "信标 · 藕荷紫", labelEn: "Beacon · Plum" },
    { name: "agent-10-beacon-terra", label: "信标 · 陶土橙", labelEn: "Beacon · Terracotta" },
    { name: "agent-11-sprout-rose", label: "新芽 · 海棠红", labelEn: "Sprout · Rose" },
    { name: "agent-12-sprout-terra", label: "新芽 · 陶土橙", labelEn: "Sprout · Terracotta" },
    { name: "agent-13-star-teal", label: "星星 · 青碧", labelEn: "Star · Teal" },
    { name: "agent-14-star-sky", label: "星星 · 天青蓝", labelEn: "Star · Sky" },
    { name: "agent-15-heart-terra", label: "爱心 · 陶土橙", labelEn: "Heart · Terracotta" },
    { name: "agent-16-heart-amber", label: "爱心 · 琥珀黄", labelEn: "Heart · Amber" },
    { name: "agent-17-square-glasses-terra", label: "方框眼镜 · 陶土橙", labelEn: "Square glasses · Terracotta" },
    { name: "agent-18-square-glasses-jade", label: "方框眼镜 · 翡翠绿", labelEn: "Square glasses · Jade" },
    { name: "agent-19-party-sky", label: "派对帽 · 天青蓝", labelEn: "Party hat · Sky" },
    { name: "agent-20-party-plum", label: "派对帽 · 藕荷紫", labelEn: "Party hat · Plum" },
    { name: "agent-21-bowtie-amber", label: "领结 · 琥珀黄", labelEn: "Bowtie · Amber" },
    { name: "agent-22-bowtie-rose", label: "领结 · 海棠红", labelEn: "Bowtie · Rose" },
    { name: "agent-23-goggles-jade", label: "护目镜 · 翡翠绿", labelEn: "Goggles · Jade" },
    { name: "agent-24-goggles-teal", label: "护目镜 · 青碧", labelEn: "Goggles · Teal" },
    { name: "agent-25-bunny-plum", label: "双天线 · 藕荷紫", labelEn: "Twin antenna · Plum" },
    { name: "agent-26-bunny-terra", label: "双天线 · 陶土橙", labelEn: "Twin antenna · Terracotta" },
    { name: "agent-27-bulb-rose", label: "灯泡 · 海棠红", labelEn: "Bulb · Rose" },
    { name: "agent-28-bulb-terra", label: "灯泡 · 陶土橙", labelEn: "Bulb · Terracotta" },
    { name: "agent-29-wifi-teal", label: "信号 · 青碧", labelEn: "Signal · Teal" },
    { name: "agent-30-wifi-sky", label: "信号 · 天青蓝", labelEn: "Signal · Sky" },
    { name: "agent-31-crown-terra", label: "皇冠 · 陶土橙", labelEn: "Crown · Terracotta" },
    { name: "agent-32-crown-amber", label: "皇冠 · 琥珀黄", labelEn: "Crown · Amber" },
  ],
  group: [
    { name: "group-01-duo-terra", label: "双人 · 陶土橙", labelEn: "Duo · Terracotta" },
    { name: "group-02-trio-terra", label: "三人 · 陶土橙", labelEn: "Trio · Terracotta" },
    { name: "group-03-quad-terra", label: "四人 · 陶土橙", labelEn: "Quad · Terracotta" },
    { name: "group-04-lead-terra", label: "一主二辅 · 陶土橙", labelEn: "Lead plus two · Terracotta" },
    { name: "group-05-duo-sky", label: "双人 · 天青蓝", labelEn: "Duo · Sky" },
    { name: "group-06-trio-sky", label: "三人 · 天青蓝", labelEn: "Trio · Sky" },
    { name: "group-07-quad-sky", label: "四人 · 天青蓝", labelEn: "Quad · Sky" },
    { name: "group-08-lead-sky", label: "一主二辅 · 天青蓝", labelEn: "Lead plus two · Sky" },
    { name: "group-09-duo-amber", label: "双人 · 琥珀黄", labelEn: "Duo · Amber" },
    { name: "group-10-trio-amber", label: "三人 · 琥珀黄", labelEn: "Trio · Amber" },
    { name: "group-11-quad-amber", label: "四人 · 琥珀黄", labelEn: "Quad · Amber" },
    { name: "group-12-lead-amber", label: "一主二辅 · 琥珀黄", labelEn: "Lead plus two · Amber" },
    { name: "group-13-duo-jade", label: "双人 · 翡翠绿", labelEn: "Duo · Jade" },
    { name: "group-14-trio-jade", label: "三人 · 翡翠绿", labelEn: "Trio · Jade" },
    { name: "group-15-quad-jade", label: "四人 · 翡翠绿", labelEn: "Quad · Jade" },
    { name: "group-16-lead-jade", label: "一主二辅 · 翡翠绿", labelEn: "Lead plus two · Jade" },
    { name: "group-17-duo-plum", label: "双人 · 藕荷紫", labelEn: "Duo · Plum" },
    { name: "group-18-trio-plum", label: "三人 · 藕荷紫", labelEn: "Trio · Plum" },
    { name: "group-19-quad-plum", label: "四人 · 藕荷紫", labelEn: "Quad · Plum" },
    { name: "group-20-lead-plum", label: "一主二辅 · 藕荷紫", labelEn: "Lead plus two · Plum" },
    { name: "group-21-duo-rose", label: "双人 · 海棠红", labelEn: "Duo · Rose" },
    { name: "group-22-trio-rose", label: "三人 · 海棠红", labelEn: "Trio · Rose" },
    { name: "group-23-quad-rose", label: "四人 · 海棠红", labelEn: "Quad · Rose" },
    { name: "group-24-lead-rose", label: "一主二辅 · 海棠红", labelEn: "Lead plus two · Rose" },
    { name: "group-25-duo-teal", label: "双人 · 青碧", labelEn: "Duo · Teal" },
    { name: "group-26-trio-teal", label: "三人 · 青碧", labelEn: "Trio · Teal" },
    { name: "group-27-quad-teal", label: "四人 · 青碧", labelEn: "Quad · Teal" },
    { name: "group-28-lead-teal", label: "一主二辅 · 青碧", labelEn: "Lead plus two · Teal" },
    { name: "group-29-duo-pine", label: "双人 · 松石绿", labelEn: "Duo · Pine" },
    { name: "group-30-trio-pine", label: "三人 · 松石绿", labelEn: "Trio · Pine" },
    { name: "group-31-quad-pine", label: "四人 · 松石绿", labelEn: "Quad · Pine" },
    { name: "group-32-lead-pine", label: "一主二辅 · 松石绿", labelEn: "Lead plus two · Pine" },
  ],
  project: [
    { name: "project-01-terra", label: "陶土橙", labelEn: "Terracotta" },
    { name: "project-02-sky", label: "外展 · 天青蓝", labelEn: "Outward · Sky" },
    { name: "project-03-amber", label: "风车 · 琥珀黄", labelEn: "Windmill · Amber" },
    { name: "project-04-jade", label: "回旋 · 翡翠绿", labelEn: "Swirl · Jade" },
    { name: "project-05-plum", label: "圆满 · 藕荷紫", labelEn: "Completion · Plum" },
    { name: "project-06-rose", label: "四角星 · 海棠红", labelEn: "Four-point star · Rose" },
    { name: "project-07-teal", label: "花瓣 · 青碧", labelEn: "Petal · Teal" },
    { name: "project-08-pine", label: "交叠 · 松石绿", labelEn: "Overlap · Pine" },
    { name: "project-09-terra", label: "四点 · 陶土橙", labelEn: "Four dots · Terracotta" },
    { name: "project-10-sky", label: "方格 · 天青蓝", labelEn: "Grid · Sky" },
    { name: "project-11-amber", label: "石与点 · 琥珀黄", labelEn: "Stone and dot · Amber" },
    { name: "project-12-jade", label: "点与石 · 翡翠绿", labelEn: "Dot and stone · Jade" },
    { name: "project-13-plum", label: "缺一块 · 藕荷紫", labelEn: "Missing piece · Plum" },
    { name: "project-14-rose", label: "对角 · 海棠红", labelEn: "Diagonal · Rose" },
    { name: "project-15-teal", label: "对拱 · 青碧", labelEn: "Twin arch · Teal" },
    { name: "project-16-pine", label: "门洞 · 松石绿", labelEn: "Archway · Pine" },
    { name: "project-17-terra", label: "月与星 · 陶土橙", labelEn: "Moon and star · Terracotta" },
    { name: "project-18-sky", label: "方与石 · 天青蓝", labelEn: "Square and stone · Sky" },
    { name: "project-19-amber", label: "叶与点 · 琥珀黄", labelEn: "Leaf and dot · Amber" },
    { name: "project-20-jade", label: "沙漏 · 翡翠绿", labelEn: "Hourglass · Jade" },
    { name: "project-21-plum", label: "波纹 · 藕荷紫", labelEn: "Ripple · Plum" },
    { name: "project-22-rose", label: "漩涡 · 海棠红", labelEn: "Vortex · Rose" },
    { name: "project-23-teal", label: "半圆 · 青碧", labelEn: "Half circle · Teal" },
    { name: "project-24-pine", label: "三点 · 松石绿", labelEn: "Three dots · Pine" },
    { name: "project-25-terra", label: "棋盘 · 陶土橙", labelEn: "Checkerboard · Terracotta" },
    { name: "project-26-sky", label: "同向 · 天青蓝", labelEn: "Aligned · Sky" },
    { name: "project-27-amber", label: "鳞片 · 琥珀黄", labelEn: "Scales · Amber" },
    { name: "project-28-jade", label: "斜纹 · 翡翠绿", labelEn: "Diagonal stripes · Jade" },
    { name: "project-29-plum", label: "四拱 · 藕荷紫", labelEn: "Four arches · Plum" },
    { name: "project-30-rose", label: "石与弧 · 海棠红", labelEn: "Stone and arc · Rose" },
    { name: "project-31-teal", label: "点与方 · 青碧", labelEn: "Dot and square · Teal" },
    { name: "project-32-pine", label: "弧与石 · 松石绿", labelEn: "Arc and stone · Pine" },
  ],
} as const;

/** Asset family: selects the static asset directory only, not the object type it can be used for. */
type AvatarPresetFamily = keyof typeof AVATAR_PRESETS;

const AVATAR_PRESET_FAMILIES: readonly AvatarPresetFamily[] = ["agent", "group", "project"];

/** Asset pool shown in the picker: all three families merged in Agent → group → project order. */
export const AVATAR_PRESETS_POOL: readonly AvatarPreset[] = AVATAR_PRESET_FAMILIES.flatMap(
  (family) => AVATAR_PRESETS[family] as readonly AvatarPreset[],
);
