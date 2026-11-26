import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";

import { AvatarPicker } from "@/components/avatars/AvatarPicker";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { GroupMark, ProjectMark } from "@/components/avatars/EntityMarks";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import {
  avatarPresets,
  emojiAvatar,
  iconAvatar,
  isValidEmoji,
  parseAvatar,
  presetAvatar,
} from "@/lib/avatar";

/**
 * Avatar encoding, parsing, and rendering checks:
 * - The five value forms match the backend; invalid values are treated as "unset" and never rendered as assets.
 * - Assets are not scoped by object type: one pool of presets and shadcn icons is available to all four object types.
 * - Unset values fall back to the object's default mark; set values render by source (preset/icon/emoji/upload).
 * - The picker previews in place in a popover, writes changes immediately, and rejects non-image files.
 */

function wrap(node: ReactNode) {
  return (
    <SessionProvider baseUrl="">
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </SessionProvider>
  );
}

describe("头像取值", () => {
  it("解析五种形式，未知取值按未设置处理", () => {
    expect(parseAvatar("").source).toBe("none");
    expect(parseAvatar(undefined).source).toBe("none");
    expect(parseAvatar(presetAvatar("agent-03-glasses-sky"))).toEqual({
      source: "set",
      preset: "agent-03-glasses-sky",
    });
    expect(parseAvatar(iconAvatar("rocket"))).toEqual({ source: "icon", icon: "rocket" });
    expect(parseAvatar("emoji:🌱")).toEqual({ source: "emoji", emoji: "🌱" });
    expect(parseAvatar("upload:2F1D7C4E-1111-2222-3333-444455556666")).toEqual({
      source: "upload",
      fileId: "2f1d7c4e-1111-2222-3333-444455556666",
    });
    // Missing presets, unlisted icons, unknown schemes, and plain text all fall back to unset.
    expect(parseAvatar("set:agent:agent-99-missing").source).toBe("none");
    expect(parseAvatar(iconAvatar("not-an-icon")).source).toBe("none");
    expect(parseAvatar("agent-03-glasses-sky").source).toBe("none");
    expect(parseAvatar("emoji:hello").source).toBe("none");
  });

  it("素材对所有对象共用，已下线的应用素材不再解析", () => {
    const presets = avatarPresets();
    expect(presets).toHaveLength(96);
    expect(presets.some((preset) => preset.name.startsWith("agent-"))).toBe(true);
    expect(presets.some((preset) => preset.name.startsWith("group-"))).toBe(true);
    expect(presets.some((preset) => preset.name.startsWith("project-"))).toBe(true);
    expect(presets.some((preset) => preset.name.startsWith("app-"))).toBe(false);
    expect(parseAvatar("set:app:app-09-auth").source).toBe("none");
  });

  it("emoji 只接受单个字形", () => {
    expect(isValidEmoji("🌱")).toBe(true);
    expect(isValidEmoji("👨‍👩‍👧‍👦")).toBe(true);
    expect(isValidEmoji("hello")).toBe(false);
    expect(isValidEmoji("🌱 🌱")).toBe(false);
    expect(isValidEmoji("")).toBe(false);
    expect(emojiAvatar("🚀")).toBe("emoji:🚀");
  });
});

describe("头像展示", () => {
  it("内置素材渲染为随产物发布的静态资源", () => {
    const { container } = render(
      wrap(<EntityAvatar value={presetAvatar("group-02-trio-terra")} name="工作群" fallback={<GroupMark />} />),
    );
    const img = container.querySelector("img");
    expect(img?.getAttribute("src")).toBe("/avatars/group/group-02-trio-terra.svg");
    expect(container.querySelector("[data-avatar-source='set']")).not.toBeNull();
  });

  it("shadcn 图标按名称绘制，尺寸随容器缩放", () => {
    const { container } = render(
      wrap(<EntityAvatar value={iconAvatar("rocket")} name="项目" size={48} fallback={<ProjectMark id="p1" />} />),
    );
    const frame = container.querySelector("[data-avatar-source='icon']");
    expect(frame).not.toBeNull();
    expect(frame?.querySelector("svg")).not.toBeNull();
    expect(container.querySelector("img")).toBeNull();
  });

  it("未设置时回退默认标识，emoji 直接显示字形", () => {
    const { container: fallbackContainer } = render(
      wrap(<EntityAvatar value="" name="工作群" fallback={<GroupMark />} />),
    );
    expect(fallbackContainer.querySelector("[data-avatar-source='none']")).not.toBeNull();
    const { container: emojiContainer } = render(
      wrap(<EntityAvatar value={emojiAvatar("🐳")} name="工作群" fallback={<GroupMark />} />),
    );
    expect(emojiContainer.textContent).toContain("🐳");
  });
});

describe("头像选择器", () => {
  it("在浮层里选择素材后立即回写取值，浮层保持打开", () => {
    const onChange = vi.fn();
    render(wrap(<AvatarPicker value="" name="助手" fallback={<GroupMark />} onChange={onChange} />));
    fireEvent.click(screen.getByRole("button", { name: "添加头像" }));
    expect(screen.getByRole("dialog")).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "圆球天线 · 陶土橙" }));
    expect(onChange).toHaveBeenCalledWith("set:agent:agent-01-ball-terra");
    expect(screen.getByRole("dialog")).not.toBeNull();
  });

  it("素材池包含工作群与项目素材，不再包含应用素材", () => {
    render(wrap(<AvatarPicker value="" name="应用" fallback={<ProjectMark id="a1" />} onChange={() => {}} />));
    fireEvent.click(screen.getByRole("button", { name: "添加头像" }));
    expect(screen.getByRole("button", { name: "双人 · 陶土橙" })).not.toBeNull();
    expect(screen.getByRole("button", { name: "陶土橙" })).not.toBeNull();
    expect(screen.queryByRole("button", { name: "API 服务" })).toBeNull();
  });

  it("图标页可选择 shadcn 图标", () => {
    const onChange = vi.fn();
    render(wrap(<AvatarPicker value="" name="助手" fallback={<GroupMark />} onChange={onChange} />));
    fireEvent.click(screen.getByRole("button", { name: "添加头像" }));
    fireEvent.click(screen.getByRole("radio", { name: "图标" }));
    fireEvent.click(screen.getByRole("button", { name: "火箭" }));
    expect(onChange).toHaveBeenCalledWith("icon:rocket");
  });

  it("四类对象共用同一个入口文案", () => {
    const { unmount } = render(
      wrap(<AvatarPicker value="" name="项目" fallback={<ProjectMark id="p1" />} onChange={() => {}} />),
    );
    expect(screen.getByRole("button", { name: "添加头像" })).not.toBeNull();
    unmount();

    render(wrap(<AvatarPicker value="icon:crown" name="应用" fallback={<ProjectMark id="a1" />} onChange={() => {}} />));
    expect(screen.getByRole("button", { name: "更换头像" })).not.toBeNull();
  });

  it("浮层顶部预览当前头像，可一键恢复默认", () => {
    const onChange = vi.fn();
    render(wrap(<AvatarPicker value={iconAvatar("crown")} name="应用" fallback={<ProjectMark id="a1" />} onChange={onChange} />));
    fireEvent.click(screen.getByRole("button", { name: "更换头像" }));
    expect(screen.getByText("应用")).not.toBeNull();
    expect(screen.getByText("皇冠")).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "恢复默认" }));
    expect(onChange).toHaveBeenCalledWith("");
  });

  it("挑一个 emoji 后立即回写取值", () => {
    const onChange = vi.fn();
    render(wrap(<AvatarPicker value="" name="助手" fallback={<GroupMark />} onChange={onChange} />));
    fireEvent.click(screen.getByRole("button", { name: "添加头像" }));
    fireEvent.click(screen.getByRole("radio", { name: "Emoji" }));
    fireEvent.click(screen.getByRole("button", { name: "幼苗" }));
    expect(onChange).toHaveBeenCalledWith("emoji:🌱");
  });

  it("Emoji 页是完整集合，可搜索", () => {
    const onChange = vi.fn();
    render(wrap(<AvatarPicker value="" name="助手" fallback={<GroupMark />} onChange={onChange} />));
    fireEvent.click(screen.getByRole("button", { name: "添加头像" }));
    fireEvent.click(screen.getByRole("radio", { name: "Emoji" }));
    fireEvent.change(screen.getByPlaceholderText("搜索 emoji"), { target: { value: "猫" } });
    expect(screen.getByRole("button", { name: "猫脸" })).not.toBeNull();
    expect(screen.queryByRole("button", { name: "幼苗" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "猫脸" }));
    expect(onChange).toHaveBeenCalledWith("emoji:🐱");
  });

  it("非图片文件在上传前就被拒绝，不发起请求", () => {
    const onChange = vi.fn();
    render(wrap(<AvatarPicker value="" name="助手" fallback={<GroupMark />} onChange={onChange} />));
    fireEvent.click(screen.getByRole("button", { name: "添加头像" }));
    fireEvent.click(screen.getByRole("radio", { name: "上传" }));
    const input = document.querySelector("input[type='file']") as HTMLInputElement;
    const file = new File(["not an image"], "notes.txt", { type: "text/plain" });
    fireEvent.change(input, { target: { files: [file] } });
    expect(screen.getByText("请选择图片文件")).not.toBeNull();
    expect(onChange).not.toHaveBeenCalled();
  });
});

describe("账号头像", () => {
  it("未设置时回退到姓名首字母，形状仍是圆形", () => {
    const { container } = render(<UserAvatar name="陈鹏" />);
    expect(container.textContent).toBe("陈");
    expect((container.firstElementChild as HTMLElement).className).toContain("rounded-full");
  });

  it("默认底色是中性面，不再用品牌绿铺满首字母", () => {
    const { container } = render(<UserAvatar name="陈鹏" />);
    const plate = container.querySelector("[class*='bg-surface-3']") as HTMLElement;
    expect(plate).not.toBeNull();
    expect(plate.style.background).toBe("");
  });

  it("emoji 与 shadcn 图标画在中性底色上，账号色只用于首字母", () => {
    const { container: emoji } = render(<UserAvatar name="陈鹏" avatar={emojiAvatar("🐳")} color="#173f35" />);
    expect(emoji.textContent).toContain("🐳");
    expect((emoji.querySelector("[class*='bg-surface-3']") as HTMLElement).style.background).toBe("");
    const { container: icon } = render(<UserAvatar name="陈鹏" avatar={iconAvatar("rocket")} color="#173f35" />);
    expect(icon.querySelector("svg")).not.toBeNull();
    expect(icon.querySelector("img")).toBeNull();
    const { container: initial } = render(<UserAvatar name="陈鹏" color="#173f35" />);
    expect((initial.querySelector("[class*='text-white']") as HTMLElement).style.background).toBe("rgb(23, 63, 53)");
  });

  it("内置素材作为图片加载，加载完成前保留首字母", () => {
    const { container } = render(<UserAvatar name="陈鹏" avatar={presetAvatar("agent-03-glasses-sky")} />);
    // jsdom never finishes loading the image, so the avatar keeps the fallback letter instead of a blank hole.
    expect(container.textContent).toBe("陈");
  });

  it("无效取值与空间文件都不渲染，回退到首字母", () => {
    const { container } = render(<UserAvatar name="Chen" avatar="upload:2f1d7c4e-1111-2222-3333-444455556666" />);
    expect(container.textContent).toBe("C");
  });

  it("账号选择器只提供素材、图标与 emoji，没有上传", () => {
    render(
      wrap(
        <AvatarPicker
          value=""
          name="陈鹏"
          fallback={<span>陈</span>}
          onChange={() => {}}
          sources={["presets", "icons", "emoji"]}
          shape="circle"
        />,
      ),
    );
    fireEvent.click(screen.getByRole("button", { name: "添加头像" }));
    expect(screen.getByRole("radio", { name: "预设" })).not.toBeNull();
    expect(screen.getByRole("radio", { name: "Emoji" })).not.toBeNull();
    expect(screen.queryByRole("radio", { name: "上传" })).toBeNull();
  });
});
