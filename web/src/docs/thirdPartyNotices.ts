import notices from "../../../THIRD_PARTY_NOTICES.md?raw";

import type { DocPage } from "./types";

// The repository notice file is the single source; the page title and summary are localized,
// while the legal text stays in its original language.
const body = notices.replace(/^# .+\n+/, "");

export const THIRD_PARTY_NOTICES_DOC: DocPage = {
  slug: "third-party-notices",
  sectionId: "operations",
  repoPath: "THIRD_PARTY_NOTICES.md",
  title: { "zh-CN": "第三方组件声明", en: "Third-Party Notices" },
  summary: {
    "zh-CN": "随 PodGents 分发的运行时组件及其版权与许可声明。",
    en: "Copyright and license notices for the runtime components distributed with PodGents.",
  },
  body: { "zh-CN": body, en: body },
};
