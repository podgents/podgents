import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { ApiFailure } from "@/lib/errors";
import { I18nProvider } from "@/lib/i18n";

/**
 * A name already used by another record is an input problem: every resource says which one and
 * what to do, instead of leaving the bare conflict code.
 */
const CASES: [string, string][] = [
  ["app_name_exists", "已有同名应用，换个名称再保存。"],
  ["project_name_exists", "已有同名项目，换个名称再保存。"],
  ["work_group_name_exists", "已有同名工作群，换个名称再保存。"],
  ["workflow_name_exists", "已有同名自动化，换个名称再保存。"],
  ["skill_name_exists", "已有同名 Skill，换个名称再保存。"],
  ["connection_name_exists", "已有同名 MCP 连接，换个名称再保存。"],
];

function conflict(reason: string) {
  return new ApiFailure({
    code: "conflict",
    message_key: "error.conflict",
    retryable: false,
    schema_version: "v1",
    details: { reason },
  });
}

describe("同名冲突的说明", () => {
  it.each(CASES)("%s 说明是哪个对象重名", (reason, copy) => {
    render(
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ErrorNotice failure={conflict(reason)} />
      </I18nProvider>,
    );
    expect(screen.getByText(copy)).toBeInTheDocument();
  });
});
