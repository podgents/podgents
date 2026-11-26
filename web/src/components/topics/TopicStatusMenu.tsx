import type { ReactNode } from "react";

import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Menu, MenuItem } from "@/components/ui/menu";
import { useI18n } from "@/lib/i18n";
import type { TopicStatus } from "@/lib/conversation";

const TOPIC_STATUSES: TopicStatus[] = ["todo", "in_progress", "awaiting_feedback", "done", "cancelled"];

export interface TopicStatusMenuProps {
  status: TopicStatus;
  onSelect: (status: TopicStatus) => void;
  /** Renders the trigger; the caller owns its look, including open state styling. */
  trigger: (state: { open: boolean }) => ReactNode;
  align?: "start" | "center" | "end";
}

/**
 * Status picker shared by the topic header and the detail panel: the trigger keeps the
 * current status visible, and the menu lists every state with the active one marked.
 */
export function TopicStatusMenu({ status, onSelect, trigger, align = "start" }: TopicStatusMenuProps) {
  const { t } = useI18n();
  return (
    <Menu align={align} trigger={trigger}>
      {({ close }) => (
        <>
          {TOPIC_STATUSES.map((entry) => (
            <MenuItem
              key={entry}
              active={entry === status}
              icon={
                <span aria-hidden="true" className="inline-flex">
                  <TopicStatusIcon status={entry} />
                </span>
              }
              onSelect={() => {
                close();
                if (entry !== status) onSelect(entry);
              }}
            >
              {t(`topic.status.${entry}`)}
            </MenuItem>
          ))}
        </>
      )}
    </Menu>
  );
}
