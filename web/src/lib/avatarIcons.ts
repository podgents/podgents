/**
 * shadcn (lucide-react) icons usable as avatars.
 *
 * Avatar values `icon:<name>` accept only these names; `server/internal/avatar/icons.go`
 * is a generated copy of the same list, compared by a Go test,
 * so add or remove icons in both places. Names use lucide kebab-case.
 */
import {
  Activity,
  Anchor,
  Atom,
  Bell,
  BookOpen,
  Bot,
  Boxes,
  Brain,
  Calendar,
  Camera,
  ChartColumn,
  Clock,
  Cloud,
  Code,
  Compass,
  Cpu,
  Crown,
  Database,
  Feather,
  FileText,
  Filter,
  Flag,
  Flame,
  FlaskConical,
  Folder,
  Gauge,
  Gem,
  GitBranch,
  Globe,
  Heart,
  Image,
  Key,
  Layers,
  Leaf,
  Lightbulb,
  Lock,
  Mail,
  MapPin,
  Moon,
  Music,
  Network,
  Package,
  Palette,
  Puzzle,
  Radar,
  Rocket,
  Satellite,
  Search,
  Server,
  Shield,
  Sparkles,
  Sprout,
  Star,
  Sun,
  Target,
  Terminal,
  Trophy,
  Workflow,
  Wrench,
  Zap,
  type LucideIcon,
} from "lucide-react";

interface AvatarIcon {
  /** Name in the value (`icon:<name>`), matching the lucide icon name. */
  name: string;
  /** Chinese name, used as the accessible name and tooltip. */
  label: string;
  labelEn: string;
  Icon: LucideIcon;
}

export const AVATAR_ICONS: readonly AvatarIcon[] = [
  { name: "rocket", label: "火箭", labelEn: "Rocket", Icon: Rocket },
  { name: "sparkles", label: "闪光", labelEn: "Sparkles", Icon: Sparkles },
  { name: "bot", label: "机器人", labelEn: "Bot", Icon: Bot },
  { name: "brain", label: "大脑", labelEn: "Brain", Icon: Brain },
  { name: "zap", label: "闪电", labelEn: "Bolt", Icon: Zap },
  { name: "star", label: "星星", labelEn: "Star", Icon: Star },
  { name: "heart", label: "爱心", labelEn: "Heart", Icon: Heart },
  { name: "flame", label: "火焰", labelEn: "Flame", Icon: Flame },
  { name: "compass", label: "罗盘", labelEn: "Compass", Icon: Compass },
  { name: "globe", label: "地球", labelEn: "Globe", Icon: Globe },
  { name: "cloud", label: "云", labelEn: "Cloud", Icon: Cloud },
  { name: "database", label: "数据库", labelEn: "Database", Icon: Database },
  { name: "server", label: "服务器", labelEn: "Server", Icon: Server },
  { name: "cpu", label: "芯片", labelEn: "Chip", Icon: Cpu },
  { name: "wrench", label: "扳手", labelEn: "Wrench", Icon: Wrench },
  { name: "layers", label: "图层", labelEn: "Layers", Icon: Layers },
  { name: "boxes", label: "箱组", labelEn: "Boxes", Icon: Boxes },
  { name: "package", label: "包裹", labelEn: "Package", Icon: Package },
  { name: "folder", label: "文件夹", labelEn: "Folder", Icon: Folder },
  { name: "file-text", label: "文档", labelEn: "Document", Icon: FileText },
  { name: "code", label: "代码", labelEn: "Code", Icon: Code },
  { name: "terminal", label: "终端", labelEn: "Terminal", Icon: Terminal },
  { name: "git-branch", label: "分支", labelEn: "Branch", Icon: GitBranch },
  { name: "shield", label: "盾牌", labelEn: "Shield", Icon: Shield },
  { name: "lock", label: "锁", labelEn: "Lock", Icon: Lock },
  { name: "key", label: "钥匙", labelEn: "Key", Icon: Key },
  { name: "mail", label: "邮件", labelEn: "Mail", Icon: Mail },
  { name: "bell", label: "铃铛", labelEn: "Bell", Icon: Bell },
  { name: "calendar", label: "日历", labelEn: "Calendar", Icon: Calendar },
  { name: "clock", label: "时钟", labelEn: "Clock", Icon: Clock },
  { name: "map-pin", label: "定位", labelEn: "Location", Icon: MapPin },
  { name: "camera", label: "相机", labelEn: "Camera", Icon: Camera },
  { name: "image", label: "图片", labelEn: "Image", Icon: Image },
  { name: "music", label: "音乐", labelEn: "Music", Icon: Music },
  { name: "palette", label: "调色板", labelEn: "Palette", Icon: Palette },
  { name: "search", label: "放大镜", labelEn: "Search", Icon: Search },
  { name: "filter", label: "筛选", labelEn: "Filter", Icon: Filter },
  { name: "chart-column", label: "柱状图", labelEn: "Chart", Icon: ChartColumn },
  { name: "activity", label: "波形", labelEn: "Activity", Icon: Activity },
  { name: "target", label: "目标", labelEn: "Target", Icon: Target },
  { name: "flag", label: "旗帜", labelEn: "Flag", Icon: Flag },
  { name: "leaf", label: "叶子", labelEn: "Leaf", Icon: Leaf },
  { name: "sprout", label: "新芽", labelEn: "Sprout", Icon: Sprout },
  { name: "moon", label: "月亮", labelEn: "Moon", Icon: Moon },
  { name: "sun", label: "太阳", labelEn: "Sun", Icon: Sun },
  { name: "atom", label: "原子", labelEn: "Atom", Icon: Atom },
  { name: "flask-conical", label: "烧瓶", labelEn: "Flask", Icon: FlaskConical },
  { name: "book-open", label: "书本", labelEn: "Book", Icon: BookOpen },
  { name: "lightbulb", label: "灯泡", labelEn: "Bulb", Icon: Lightbulb },
  { name: "puzzle", label: "拼图", labelEn: "Puzzle", Icon: Puzzle },
  { name: "trophy", label: "奖杯", labelEn: "Trophy", Icon: Trophy },
  { name: "crown", label: "皇冠", labelEn: "Crown", Icon: Crown },
  { name: "gem", label: "宝石", labelEn: "Gem", Icon: Gem },
  { name: "anchor", label: "锚", labelEn: "Anchor", Icon: Anchor },
  { name: "feather", label: "羽毛", labelEn: "Feather", Icon: Feather },
  { name: "network", label: "网络", labelEn: "Network", Icon: Network },
  { name: "workflow", label: "流程", labelEn: "Workflow", Icon: Workflow },
  { name: "gauge", label: "仪表", labelEn: "Gauge", Icon: Gauge },
  { name: "radar", label: "雷达", labelEn: "Radar", Icon: Radar },
  { name: "satellite", label: "卫星", labelEn: "Satellite", Icon: Satellite },
];

const ICONS_BY_NAME = new Map(AVATAR_ICONS.map((icon) => [icon.name, icon]));

export function avatarIcon(name: string): AvatarIcon | undefined {
  return ICONS_BY_NAME.get(name);
}

/** Chinese UI uses the Chinese name, English UI the English name. */
export function avatarIconLabel(name: string, locale: string): string {
  const found = ICONS_BY_NAME.get(name);
  if (!found) return name;
  return locale.startsWith("zh") ? found.label : found.labelEn;
}
